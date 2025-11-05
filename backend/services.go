// File: services.go 
package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	BUFFER_SIZE           = 4096
	WEBSOCKET_BUFFER_SIZE = 1024
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  WEBSOCKET_BUFFER_SIZE,
	WriteBufferSize: WEBSOCKET_BUFFER_SIZE,
}

type Peer struct {
	Address        string
	Peers          []string
	SharedFiles    map[string]string
	Listener       net.Listener
	mu             sync.Mutex
	DownloadDir    string
	WebSocketConns map[string]*websocket.Conn
}

type PeerManager struct {
	peers map[string]*Peer
	mu    sync.RWMutex
}

type FileInfo struct {
	Name string `json:"name"`
	Peer string `json:"peer"`
	Size int64  `json:"size,omitempty"`
}

// NewPeerManager creates a new PeerManager instance
func NewPeerManager() *PeerManager {
	return &PeerManager{
		peers: make(map[string]*Peer),
	}
}

// StartHTTPServer starts the HTTP server for web interface
func (pm *PeerManager) StartHTTPServer(port string) {


	http.Handle("/", http.FileServer(http.Dir("../frontend/public")))

	http.HandleFunc("/api/create-peer", pm.handleCreatePeer)
	http.HandleFunc("/api/peer/", pm.peerHandler)

	log.Printf("Starting HTTP server on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}

func (pm *PeerManager) peerHandler(w http.ResponseWriter, r *http.Request) {
	peerID := strings.TrimPrefix(r.URL.Path, "/api/peer/")
	parts := strings.Split(peerID, "/")
	if len(parts) < 2 {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	peerID = parts[0]
	endpoint := parts[1]

	pm.mu.RLock()
	peer, exists := pm.peers[peerID]
	pm.mu.RUnlock()

	if !exists {
		http.Error(w, "Peer not found", http.StatusNotFound)
		return
	}

	switch endpoint {
	case "connect":
		pm.handleConnect(peer, w, r)
	case "list":
		pm.handleList(peer, w)
	case "files":
		pm.handleFiles(peer, w)
	case "share":
		pm.handleShare(peer, w, r)
	case "request":
		pm.handleRequest(peer, w, r)
	default:
		http.Error(w, "Invalid endpoint", http.StatusNotFound)
	}
}

func (pm *PeerManager) handleCreatePeer(w http.ResponseWriter, r *http.Request) {
    var params struct {
        Address       string `json:"address"`
        SuperPeerAddr string `json:"superPeerAddr"`
        ShareDir      string `json:"shareDir"`
        DownloadDir   string `json:"downloadDir"`
    }

    if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
        http.Error(w, "Invalid request body", http.StatusBadRequest)
        return
    }

    peer, err := createPeer(params.Address, params.SuperPeerAddr, params.ShareDir, params.DownloadDir)
    if err != nil {
        if strings.Contains(err.Error(), "bind: address already in use") {
            http.Error(w, "Address already in use. Please enter a different address.", http.StatusConflict)
        } else {
            http.Error(w, fmt.Sprintf("Failed to create peer: %v", err), http.StatusInternalServerError)
        }
        return
    }

    peerID := generatePeerID()
    pm.mu.Lock()
    pm.peers[peerID] = peer
    pm.mu.Unlock()

    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(map[string]string{
        "peerId":  peerID,
        "address": peer.Address,
    })
}
func (pm *PeerManager) handleConnect(peer *Peer, w http.ResponseWriter, r *http.Request) {
	peerAddress := r.URL.Query().Get("address")
	if peerAddress == "" {
		http.Error(w, "Missing 'address' parameter", http.StatusBadRequest)
		return
	}

	err := peer.ConnectToPeer(peerAddress)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to connect to peer: %v", err), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "Connected to peer: %s", peerAddress)
}

func (pm *PeerManager) handleList(peer *Peer, w http.ResponseWriter) {
	peer.mu.Lock()
	peers := peer.Peers
	peer.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(peers)
}

func (pm *PeerManager) handleFiles(peer *Peer, w http.ResponseWriter) {
	files, err := peer.DiscoverFiles()
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to discover files: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(files)
}

func (pm *PeerManager) handleShare(peer *Peer, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "Failed to get file from request", http.StatusBadRequest)
		return
	}
	defer file.Close()

	destPath := filepath.Join(peer.DownloadDir, header.Filename)
	outFile, err := os.Create(destPath)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to create file: %v", err), http.StatusInternalServerError)
		return
	}
	defer outFile.Close()

	_, err = io.Copy(outFile, file)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to save file: %v", err), http.StatusInternalServerError)
		return
	}

	peer.mu.Lock()
	peer.SharedFiles[header.Filename] = destPath
	peer.mu.Unlock()

	pm.notifyFileUpdate(peer, header.Filename)

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "File shared successfully: %s", header.Filename)
}

func (pm *PeerManager) handleRequest(peer *Peer, w http.ResponseWriter, r *http.Request) {
	peerAddr := r.URL.Query().Get("peer")
	fileName := r.URL.Query().Get("file")

	if peerAddr == "" || fileName == "" {
		http.Error(w, "Missing peer or file parameter", http.StatusBadRequest)
		return
	}

	if peerAddr == peer.Address {
		filePath, exists := peer.SharedFiles[fileName]
		if !exists {
			http.Error(w, "File not found", http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, filePath)
		return
	}

	err := peer.RequestFile(peerAddr, fileName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	downloadedPath := filepath.Join(peer.DownloadDir, fileName)
	http.ServeFile(w, r, downloadedPath)
}

func (pm *PeerManager) notifyFileUpdate(peer *Peer, fileName string) {
	peer.mu.Lock()
	defer peer.mu.Unlock()

	fileInfo := FileInfo{
		Name: fileName,
		Peer: peer.Address,
	}

	for _, conn := range peer.WebSocketConns {
		msg := map[string]interface{}{
			"type": "file-update",
			"file": fileInfo,
		}
		if err := conn.WriteJSON(msg); err != nil {
			log.Printf("Error notifying peer about file update: %v", err)
		}
	}
}

func generatePeerID() string {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	if err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func createSuperPeer(address, shareDir, downloadDir string) (*PeerManager, error) {
	absShareDir, err := filepath.Abs(shareDir)
	if err != nil {
		return nil, fmt.Errorf("failed to get absolute path for share directory: %v", err)
	}

	absDownloadDir, err := filepath.Abs(downloadDir)
	if err != nil {
		return nil, fmt.Errorf("failed to get absolute path for download directory: %v", err)
	}

	if err := os.MkdirAll(absShareDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create share directory: %v", err)
	}
	if err := os.MkdirAll(absDownloadDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create download directory: %v", err)
	}

	peer := &Peer{
		Address:        address,
		Peers:          []string{},
		SharedFiles:    make(map[string]string),
		DownloadDir:    absDownloadDir,
		WebSocketConns: make(map[string]*websocket.Conn),
	}

	if err := peer.loadSharedFiles(absShareDir); err != nil {
		log.Printf("Error loading shared files: %v", err)
	}

	go peer.StartServer()

	return NewPeerManager(), nil
}

func createPeer(address, superPeerAddr, shareDir, downloadDir string) (*Peer, error) {
    var absShareDir, absDownloadDir string
    var err error

    if shareDir != "" {
        absShareDir, err = filepath.Abs(shareDir)
        if err != nil {
            return nil, fmt.Errorf("failed to get absolute path for share directory: %v", err)
        }
        if err := os.MkdirAll(absShareDir, 0755); err != nil {
            return nil, fmt.Errorf("failed to create share directory: %v", err)
        }
    }

    if downloadDir != "" {
        absDownloadDir, err = filepath.Abs(downloadDir)
        if err != nil {
            return nil, fmt.Errorf("failed to get absolute path for download directory: %v", err)
        }
        if err := os.MkdirAll(absDownloadDir, 0755); err != nil {
            return nil, fmt.Errorf("failed to create download directory: %v", err)
        }
    }

    peer := &Peer{
        Address:        address,
        Peers:          []string{superPeerAddr},
        SharedFiles:    make(map[string]string),
        DownloadDir:    absDownloadDir,
        WebSocketConns: make(map[string]*websocket.Conn),
    }

    if absShareDir != "" {
        if _, err := os.Stat(absShareDir); err == nil {
            if err := peer.loadSharedFiles(absShareDir); err != nil {
                log.Printf("Error loading shared files: %v", err)
            }
        }
    }

    // Start the peer's server and handle the error
    if err := peer.StartServer(); err != nil {
        return nil, err
    }

    if err := peer.ConnectToPeer(superPeerAddr); err != nil {
        return nil, fmt.Errorf("failed to connect to super peer: %v", err)
    }

    return peer, nil
}

func (p *Peer) StartServer() error {
    listener, err := net.Listen("tcp", p.Address)
    if err != nil {
        // Return the error instead of terminating the program
        return fmt.Errorf("failed to start server on %s: %v", p.Address, err)
    }
    p.Listener = listener

    if strings.HasSuffix(p.Address, ":0") {
        p.Address = listener.Addr().String()
    }

    log.Printf("P2P server started on %s", p.Address)

    go func() {
        for {
            conn, err := p.Listener.Accept()
            if err != nil {
                log.Printf("Connection error: %v", err)
                continue
            }

            go p.handleConnection(conn)
        }
    }()

    return nil
}

func (p *Peer) handleConnection(conn net.Conn) {
	defer conn.Close()

	remoteAddr := conn.RemoteAddr().String()
	log.Printf("New connection from %s", remoteAddr)

	p.mu.Lock()
	if !contains(p.Peers, remoteAddr) && remoteAddr != p.Address {
		p.Peers = append(p.Peers, remoteAddr)
	}
	p.mu.Unlock()

	reader := bufio.NewReader(conn)
	for {
		message, err := reader.ReadString('\n')
		if err != nil {
			log.Printf("Connection closed by %s", remoteAddr)
			return
		}

		message = strings.TrimSpace(message)
		parts := strings.SplitN(message, " ", 2)
		command := parts[0]

		switch command {
		case "LIST_FILES":
			p.mu.Lock()
			var fileList []string
			for name := range p.SharedFiles {
				fileList = append(fileList, name)
			}
			p.mu.Unlock()

			response := strings.Join(fileList, ",")
			fmt.Fprintf(conn, "%s\n", response)

		case "REQUEST_FILE":
			if len(parts) < 2 {
				fmt.Fprintf(conn, "ERROR Missing filename\n")
				continue
			}

			p.mu.Lock()
			filePath, exists := p.SharedFiles[parts[1]]
			p.mu.Unlock()

			if !exists {
				fmt.Fprintf(conn, "ERROR File not found\n")
				continue
			}

			fileInfo, err := os.Stat(filePath)
			if err != nil {
				fmt.Fprintf(conn, "ERROR %s\n", err)
				continue
			}

			fmt.Fprintf(conn, "SIZE %d\n", fileInfo.Size())

			response, err := reader.ReadString('\n')
			if err != nil || strings.TrimSpace(response) != "READY" {
				fmt.Fprintf(conn, "ERROR Transfer aborted\n")
				continue
			}

			if err := p.sendFile(conn, filePath); err != nil {
				log.Printf("Error sending file: %v", err)
			}

		default:
			fmt.Fprintf(conn, "ERROR Unknown command\n")
		}
	}
}

func (p *Peer) ConnectToPeer(address string) error {
	if address == p.Address {
		return fmt.Errorf("cannot connect to self")
	}

	conn, err := net.Dial("tcp", address)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %v", address, err)
	}
	defer conn.Close()

	p.mu.Lock()
	if !contains(p.Peers, address) {
		p.Peers = append(p.Peers, address)
	}
	p.mu.Unlock()

	log.Printf("Successfully connected to %s", address)
	return nil
}

func (p *Peer) loadSharedFiles(shareDir string) error {
	return filepath.Walk(shareDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if !info.IsDir() {
			_, err := filepath.Rel(shareDir, path)
			if err != nil {
				return err
			}
			p.SharedFiles[info.Name()] = path
			log.Printf("Loaded file: %s -> %s", info.Name(), path)
		}
		return nil
	})
}

func (p *Peer) shareFile(filePath string) error {
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return err
	}

	fileInfo, err := os.Stat(absPath)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if fileInfo.IsDir() {
		return filepath.Walk(absPath, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if !info.IsDir() {
				_, err := filepath.Rel(absPath, path)
				if err != nil {
					return err
				}
				p.SharedFiles[info.Name()] = path
				log.Printf("Shared file: %s -> %s", info.Name(), path)
			}
			return nil
		})
	} else {
		fileName := fileInfo.Name()
		p.SharedFiles[fileName] = absPath
		log.Printf("Shared file: %s -> %s", fileName, absPath)
		return nil
	}
}

func (p *Peer) DiscoverFiles() ([]FileInfo, error) {
	p.mu.Lock()
	peers := make([]string, len(p.Peers))
	copy(peers, p.Peers)
	p.mu.Unlock()

	var files []FileInfo
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, peer := range peers {
		wg.Add(1)
		go func(peerAddr string) {
			defer wg.Done()

			conn, err := net.Dial("tcp", peerAddr)
			if err != nil {
				log.Printf("Connection error to %s: %v", peerAddr, err)
				return
			}
			defer conn.Close()

			fmt.Fprintf(conn, "LIST_FILES\n")

			reader := bufio.NewReader(conn)
			response, err := reader.ReadString('\n')
			if err != nil {
				log.Printf("Read error from %s: %v", peerAddr, err)
				return
			}

			response = strings.TrimSpace(response)
			if strings.HasPrefix(response, "ERROR") {
				log.Printf("Error from %s: %s", peerAddr, response)
				return
			}

			fileNames := strings.Split(response, ",")
			mu.Lock()
			for _, name := range fileNames {
				if name != "" {
					files = append(files, FileInfo{
						Name: name,
						Peer: peerAddr,
					})
				}
			}
			mu.Unlock()
		}(peer)
	}

	wg.Wait()
	return files, nil
}

func (p *Peer) RequestFile(peerAddr, fileName string) error {
	conn, err := net.Dial("tcp", peerAddr)
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %v", peerAddr, err)
	}
	defer conn.Close()

	fmt.Fprintf(conn, "REQUEST_FILE %s\n", fileName)

	reader := bufio.NewReader(conn)
	response, err := reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("read error: %v", err)
	}

	response = strings.TrimSpace(response)
	if strings.HasPrefix(response, "ERROR") {
		return fmt.Errorf("%s", response)
	}

	if !strings.HasPrefix(response, "SIZE") {
		return fmt.Errorf("unexpected response: %s", response)
	}

	sizeParts := strings.Split(response, " ")
	if len(sizeParts) != 2 {
		return fmt.Errorf("invalid size format: %s", response)
	}

	fileSize, err := strconv.ParseInt(sizeParts[1], 10, 64)
	if err != nil {
		return fmt.Errorf("invalid file size: %v", err)
	}

	fmt.Fprintf(conn, "READY\n")

	destPath := filepath.Join(p.DownloadDir, fileName)
	file, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("failed to create file: %v", err)
	}
	defer file.Close()

	hash := sha256.New()
	startTime := time.Now()

	multiWriter := io.MultiWriter(file, hash)
	bytesReceived, err := io.CopyN(multiWriter, conn, fileSize)
	if err != nil {
		os.Remove(destPath)
		return fmt.Errorf("receive error: %v", err)
	}

	checksum := hex.EncodeToString(hash.Sum(nil))
	elapsed := time.Since(startTime)
	transferRate := float64(bytesReceived) / elapsed.Seconds() / 1024

	log.Printf("Download completed: %s", fileName)
	log.Printf("Size: %d bytes", bytesReceived)
	log.Printf("Duration: %v", elapsed)
	log.Printf("Transfer rate: %.2f KB/s", transferRate)
	log.Printf("SHA-256 checksum: %s", checksum)

	return nil
}

func (p *Peer) sendFile(conn net.Conn, filePath string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	buffer := make([]byte, BUFFER_SIZE)
	_, err = io.CopyBuffer(conn, file, buffer)
	return err
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
