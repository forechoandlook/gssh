package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gssh/internal/session"
	"gssh/internal/update"
	"gssh/pkg/rpc"
)

var (
	version = "dev"
	commit  = "unknown"
)

var listenAddr string

var updateInterval time.Duration

func main() {
	// Check for version flag before flag parsing
	if len(os.Args) > 1 && (os.Args[1] == "-v" || os.Args[1] == "--version") {
		fmt.Printf("gssh-daemon version %s+%s\n", version, commit)
		os.Exit(0)
	}

	flag.StringVar(&listenAddr, "addr", "127.0.0.1:7272", "TCP listen address")
	// Keep -socket as an alias for backward compatibility
	flag.StringVar(&listenAddr, "socket", "127.0.0.1:7272", "TCP listen address (alias for -addr)")
	flag.DurationVar(&updateInterval, "update-interval", 24*time.Hour, "how often to check GitHub Releases for updates (0 disables)")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.SetOutput(os.Stderr)

	log.Printf("Starting gssh daemon on %s", listenAddr)

	// Create session manager and RPC handler
	manager := session.NewManager()
	handler := rpc.NewHandler(manager)

	// Channels for RPC-triggered lifecycle events
	shutdownCh := make(chan struct{}, 1)
	restartCh := make(chan struct{}, 1)

	handler.SetShutdownFunc(func() {
		select {
		case shutdownCh <- struct{}{}:
		default:
		}
	})
	handler.SetRestartFunc(func() {
		select {
		case restartCh <- struct{}{}:
		default:
		}
	})

	// Start RPC server
	go func() {
		if err := rpc.ServeTCPHandler(handler, listenAddr); err != nil {
			log.Printf("RPC server error: %v", err)
			os.Exit(1)
		}
	}()
	if updateInterval > 0 {
		go runAutoUpdater(updateInterval)
	}

	// Wait for interrupt signal or RPC lifecycle event
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigCh:
		log.Println("Shutting down...")
	case <-shutdownCh:
		log.Println("Shutdown requested via RPC")
		os.Exit(0)
	case <-restartCh:
		log.Println("Restart requested via RPC")
		exe, err := os.Executable()
		if err != nil {
			log.Printf("Failed to get executable path: %v", err)
			os.Exit(1)
		}
		if err := syscall.Exec(exe, os.Args, os.Environ()); err != nil {
			log.Printf("Failed to restart: %v", err)
			os.Exit(1)
		}
	}
}

func runAutoUpdater(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		exe, err := os.Executable()
		if err != nil {
			log.Printf("Automatic update skipped: resolve executable: %v", err)
			continue
		}
		updated, latest, err := (update.Client{}).CheckAndUpdate(version, exe)
		if err != nil {
			log.Printf("Automatic update check failed: %v", err)
			continue
		}
		if !updated {
			log.Printf("gssh is up to date (%s)", latest)
			continue
		}
		log.Printf("Updated gssh to %s; restarting daemon", latest)
		if err := syscall.Exec(exe, os.Args, os.Environ()); err != nil {
			log.Printf("Restart after update failed: %v", err)
		}
	}
}
