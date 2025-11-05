// File: main.go
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"
)

func main() {
	// Command line flags
	address := flag.String("addr", "127.0.0.1:9001", "Address for this peer (host:port)")
	superPeerAddress := flag.String("super", "", "Address of super peer to connect to (host:port)")
	shareDir := flag.String("share", "./shared", "Directory for shared files")
	downloadDir := flag.String("download", "./downloads", "Directory for downloaded files")
	isSuperPeer := flag.Bool("superpeer", false, "Run as super peer")
	webPort := flag.String("web", "8001", "Web interface port")
	flag.Parse()

	// Convert paths to absolute paths
	absShareDir, err := filepath.Abs(*shareDir)
	if err != nil {
		log.Fatalf("Failed to get absolute path for share directory: %v", err)
	}

	absDownloadDir, err := filepath.Abs(*downloadDir)
	if err != nil {
		log.Fatalf("Failed to get absolute path for download directory: %v", err)
	}

	// Create necessary directories
	if err := os.MkdirAll(absShareDir, 0755); err != nil {
		log.Fatalf("Failed to create share directory: %v", err)
	}
	if err := os.MkdirAll(absDownloadDir, 0755); err != nil {
		log.Fatalf("Failed to create download directory: %v", err)
	}

	var pm *PeerManager

	if *isSuperPeer {
		// Create super peer
		pm, err = createSuperPeer(*address, absShareDir, absDownloadDir)
		if err != nil {
			log.Fatalf("Failed to create super peer: %v", err)
		}
		log.Printf("Running as SUPER PEER on %s", *address)
	} else {
		// Create regular peer
		if *superPeerAddress == "" {
			log.Fatal("Must specify super peer address with -super flag")
		}

		_, err := createPeer(*address, *superPeerAddress, absShareDir, absDownloadDir)
		if err != nil {
			log.Fatalf("Failed to create peer: %v", err)
		}
		pm = NewPeerManager()
		log.Printf("Running as PEER on %s connected to super peer %s", *address, *superPeerAddress)
	}

	// Start web interface using PeerManager's StartHTTPServer
	log.Printf("Starting web interface on port %s", *webPort)
	pm.StartHTTPServer(*webPort)
}

// go run main.go services.go -superpeer -addr :9001 -share ./super_shared -download ./super_downloads -web 8001