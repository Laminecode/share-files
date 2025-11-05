const API_BASE_URL = "http://localhost:8001/api";
let currentPeerId = null;
let currentPeerAddress = null;

// Initialize peer interface if coming from new tab
if (window.location.pathname.includes('peer.html')) {
    initPeerInterface();
}

function initPeerInterface() {
    const urlParams = new URLSearchParams(window.location.search);
    currentPeerId = urlParams.get('peerId');
    currentPeerAddress = urlParams.get('address');
    
    if (currentPeerId && currentPeerAddress) {
        updateConnectionStatus(true, currentPeerAddress);
        setupPeerSpecificUI();
        listPeers();
        discoverFiles();
    } else {
        window.close();
    }
}

function setupPeerSpecificUI() {
    document.getElementById('peer-management').style.display = 'none';
    document.getElementById('peer-info').textContent = 
        `Peer ID: ${currentPeerId} | Address: ${currentPeerAddress}`;
}

async function createPeer() {
    const peerAddress = document.getElementById("peer-address").value;
    const shareDir = document.getElementById("shareDir").value;
    const downloadDir = document.getElementById("downloadDir").value;

    const payload = {
        address: peerAddress,
        superPeerAddr: "localhost:9001", 
        shareDir: shareDir || "",
        downloadDir: downloadDir || "",
    };

    // Open a placeholder window immediately to avoid popup blocking
    const newWindow = window.open("", "_blank", "width=800,height=600");
    if (!newWindow) {
        alert("Popup blocked! Please allow popups for this site.");
        return;
    }

    try {
        const response = await fetch("/api/create-peer", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload),
        });

        if (response.ok) {
            const { peerId, address } = await response.json();
            newWindow.location.href = `peer.html?peerId=${peerId}&address=${address}`;
        } else {
            const error = await response.text();
            alert(`Failed to create peer: ${error}`);
            newWindow.close(); // Close the placeholder window if the request fails
        }
    } catch (error) {
        console.error("Error creating peer:", error);
        alert("An error occurred while creating the peer.");
        newWindow.close(); // Close the placeholder window if an error occurs
    }
}

async function connectToPeer() {
    const peerAddress = document.getElementById("connect-to").value;
    if (!currentPeerId || !peerAddress) return;

    try {
        const response = await fetch(
            `${API_BASE_URL}/peer/${currentPeerId}/connect?address=${peerAddress}`,
            { method: "GET" }
        );

        if (response.ok) {
            alert(`Connected to peer: ${peerAddress}`);
            listPeers();
        } else {
            const error = await response.text();
            alert(`Failed to connect: ${error}`);
        }
    } catch (error) {
        console.error("Connection error:", error);
        alert("Connection failed");
    }
}

async function listPeers() {
    if (!currentPeerId) return;

    try {
        const response = await fetch(
            `${API_BASE_URL}/peer/${currentPeerId}/list`,
            { method: "GET" }
        );

        if (response.ok) {
            const peers = await response.json();
            displayPeers(peers);
        }
    } catch (error) {
        console.error("Error listing peers:", error);
    }
}

async function discoverFiles() {
    if (!currentPeerId) return;

    try {
        const response = await fetch(
            `${API_BASE_URL}/peer/${currentPeerId}/files`,
            { method: "GET" }
        );

        if (response.ok) {
            const files = await response.json();
            displayFiles(files);
        }
    } catch (error) {
        console.error("Discovery error:", error);
    }
}

async function shareFile(fileInput) {
    if (!currentPeerId || !fileInput.files.length) return;

    const formData = new FormData();
    formData.append("file", fileInput.files[0]);

    try {
        const response = await fetch(
            `${API_BASE_URL}/peer/${currentPeerId}/share`,
            { method: "POST", body: formData }
        );

        if (response.ok) {
            const result = await response.text();
            alert(result);
            updateLocalFiles();
        }
    } catch (error) {
        console.error("Sharing error:", error);
    }
}

async function requestFile(peerAddress, fileName) {
    if (!currentPeerId) return;

    try {
        const response = await fetch(
            `${API_BASE_URL}/peer/${currentPeerId}/request?peer=${peerAddress}&file=${fileName}`,
            { method: "GET" }
        );

        if (response.ok) {
            const blob = await response.blob();
            downloadFile(blob, fileName);
            alert(`Downloaded: ${fileName}`);
        }
    } catch (error) {
        console.error("Download error:", error);
        alert("Download failed");
    }
}

function downloadFile(blob, fileName) {
    const url = window.URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = fileName;
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.URL.revokeObjectURL(url);
}

function updateLocalFiles() {
    if (!currentPeerId) return;

    fetch(`${API_BASE_URL}/peer/${currentPeerId}/files`)
        .then(res => res.json())
        .then(files => {
            const localFiles = files.filter(f => f.peer === currentPeerAddress);
            displayLocalFiles(localFiles);
        });
}

function displayLocalFiles(files) {
    const list = document.getElementById("local-files");
    list.innerHTML = files.map(f => `
        <div class="file-item">
            ${f.name} 
            <button onclick="requestFile('${currentPeerAddress}', '${f.name}')">
                Download
            </button>
        </div>
    `).join("");
}

function displayPeers(peers) {
    const list = document.getElementById("peer-list");
    list.innerHTML = peers.map(peer => `
        <div class="peer-card">
            <h4>${peer}</h4>
            <button onclick="discoverFiles('${peer}')">
                Discover Files
            </button>
        </div>
    `).join("");
}

function displayFiles(files) {
    const list = document.getElementById("files-list");
    list.innerHTML = files.map(file => `
        <div class="file-result">
            <div>${file.name}</div>
            <div class="file-source">From: ${file.peer}</div>
            <button onclick="requestFile('${file.peer}', '${file.name}')">
                Download
            </button>
        </div>
    `).join("");
}

function updateConnectionStatus(isConnected, address = null) {
    const statusText = document.getElementById("status-text");
    const currentAddress = document.getElementById("current-address");

    statusText.textContent = isConnected ? "Connected" : "Disconnected";
    statusText.style.color = isConnected ? "green" : "red";
    currentAddress.textContent = address || "Not connected";
}

// Initialize main interface if not in peer tab
if (!window.location.pathname.includes('peer.html')) {
    document.getElementById('peer-management').style.display = 'block';
}