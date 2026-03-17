package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"gssh/internal/session"
	"gssh/pkg/rpc"
)

const (
	defaultSocketPath = "/tmp/gssh.sock"
)

func main() {
	socketPath := flag.String("socket", defaultSocketPath, "Unix socket path")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.SetOutput(os.Stderr)

	log.Printf("Starting gssh daemon on %s", *socketPath)

	// Create session manager
	manager := session.NewManager()

	// Start RPC server
	go func() {
		if err := rpc.ServeUnixSocket(manager, *socketPath); err != nil {
			log.Printf("RPC server error: %v", err)
			os.Exit(1)
		}
	}()

	// Wait for interrupt signal
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down...")
	os.Remove(*socketPath)
}
