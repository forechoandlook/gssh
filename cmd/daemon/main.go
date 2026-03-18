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

var socketPath string

func main() {
	// Check for version flag before flag parsing
	if len(os.Args) > 1 && (os.Args[1] == "-v" || os.Args[1] == "--version") {
		fmt.Printf("gssh version %s\n", version)
		os.Exit(0)
	}

	flag.StringVar(&socketPath, "socket", "/tmp/gssh.sock", "Unix socket path")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.SetOutput(os.Stderr)

	log.Printf("Starting gssh daemon on %s", socketPath)

	// Create session manager
	manager := session.NewManager()

	// Start RPC server
	go func() {
		if err := rpc.ServeUnixSocket(manager, socketPath); err != nil {
			log.Printf("RPC server error: %v", err)
			os.Exit(1)
		}
	}()

	// Wait for interrupt signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down...")
	os.Remove(socketPath)
}
