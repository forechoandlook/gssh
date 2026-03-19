package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"gssh/internal/session"
	"gssh/pkg/rpc"
)

var version = "dev"

var listenAddr string

func main() {
	// Check for version flag before flag parsing
	if len(os.Args) > 1 && (os.Args[1] == "-v" || os.Args[1] == "--version") {
		fmt.Printf("gssh version %s\n", version)
		os.Exit(0)
	}

	flag.StringVar(&listenAddr, "addr", "127.0.0.1:7272", "TCP listen address")
	// Keep -socket as an alias for backward compatibility
	flag.StringVar(&listenAddr, "socket", "127.0.0.1:7272", "TCP listen address (alias for -addr)")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.SetOutput(os.Stderr)

	log.Printf("Starting gssh daemon on %s", listenAddr)

	// Create session manager
	manager := session.NewManager()

	// Start RPC server
	go func() {
		if err := rpc.ServeTCP(manager, listenAddr); err != nil {
			log.Printf("RPC server error: %v", err)
			os.Exit(1)
		}
	}()

	// Wait for interrupt signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down...")
}
