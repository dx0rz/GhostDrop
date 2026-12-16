package transfer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/network"
	"github.com/abdalla/GhostDrop/internal/p2p"
	"github.com/abdalla/GhostDrop/internal/security"
	"github.com/gorilla/websocket"
)

//go:embed web/*
var webFS embed.FS

type Server struct {
	opts      config.Options
	sessions  *SessionStore
	httpSrv   *http.Server
	clipboard *clipboardHub
	chunksMu  sync.Mutex
	chunks    map[string]*chunkState
	historyMu sync.RWMutex
	history   []transferHistoryEntry
	sharesMu  sync.RWMutex
	shares    []shareEntry
	devicesMu sync.RWMutex
	devices   []network.Device
	p2p       *p2p.Manager
	rateLimit atomic.Int64
}

type transferHistoryEntry struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	Duration  string `json:"duration"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

type UploadedFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Duration string `json:"duration"`
}

type shareEntry struct {
	Token     string `json:"token"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
	Revoked   bool   `json:"revoked"`
}

type chunkState struct {
	mu         sync.Mutex
	finished   bool
	UploadID   string    `json:"upload_id"`
	FileName   string    `json:"file_name"`
	TargetPath string    `json:"target_path"`
	TempPath   string    `json:"temp_path"`
	Offset     int64     `json:"offset"`
	SHA256     string    `json:"sha256"`
	StartedAt  time.Time `json:"started_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type startChunkResponse struct {
	UploadID string `json:"upload_id"`
	Offset   int64  `json:"offset"`
}

func NewServer(opts config.Options) *Server {
	s := &Server{
		opts:      opts,
		sessions:  NewSessionStore(),
		clipboard: newClipboardHub(),
		chunks:    map[string]*chunkState{},
		p2p:       p2p.NewManager(),
	}
	s.rateLimit.Store(int64(opts.RateLimitMB))
	return s
}

func (s *Server) CreateOneTimeLink(ttl time.Duration) (string, error) {
	token, err := s.sessions.CreateSessionToken(ttl)
	if err != nil {
		return "", err
	}

	scheme := "http"
	if s.opts.EnableTLS {
		scheme = "https"
	}

	return fmt.Sprintf("%s://%s/?token=%s", scheme, net.JoinHostPort(hostForURL(s.opts.Host), strconv.Itoa(s.opts.Port)), url.QueryEscape(token)), nil
}

func (s *Server) Start(ctx context.Context) error {
	if err := os.MkdirAll(s.opts.SaveDir, 0755); err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/upload", s.handleUpload)
	mux.HandleFunc("/api/upload/start", s.handleUploadStart)
	mux.HandleFunc("/api/upload/chunk", s.handleUploadChunk)
	mux.HandleFunc("/api/upload/status", s.handleUploadStatus)
	mux.HandleFunc("/api/upload/finish", s.handleUploadFinish)
	mux.HandleFunc("/api/session/complete", s.handleSessionComplete)
	mux.HandleFunc("/api/voice", s.handleVoiceMemo)
	mux.HandleFunc("/api/note", s.handleSecureNote)
	mux.HandleFunc("/api/clipboard", s.handleClipboardPost)
	mux.HandleFunc("/ws/clipboard", s.handleClipboardWS)
	mux.HandleFunc("/api/devices", s.handleDevices)
	mux.HandleFunc("/api/limit", s.handleLimit)
	mux.HandleFunc("/api/p2p/offer", s.handleP2POffer)
	mux.HandleFunc("/api/ping", s.handlePing)
	mux.HandleFunc("/api/history", s.handleHistory)
	mux.HandleFunc("/api/share", s.handleShare)
	mux.HandleFunc("/s/", s.handleShareToken)
	mux.Handle("/share/", s.shareHandler())

	_ = s.loadHistory()
	_ = s.loadShares()

	s.httpSrv = &http.Server{
		Addr:              net.JoinHostPort(s.opts.Host, strconv.Itoa(s.opts.Port)),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.httpSrv.Shutdown(shutdownCtx)
	}()

	if s.opts.EnableMDNS {
		go s.publishAndDiscover(ctx)
	}

	go s.clipboard.run(ctx)
	if s.opts.EnableP2P {
		go func() {
			<-ctx.Done()
			s.p2p.Close(context.Background())
		}()
	}

	if s.opts.EnableTLS {
		cert, err := security.GenerateSelfSignedCert(s.opts.Host)
		if err != nil {
			return err
		}

		s.httpSrv.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS13,
			Certificates: []tls.Certificate{
				cert,
			},
		}

		return s.httpSrv.ListenAndServeTLS("", "")
	}

	return s.httpSrv.ListenAndServe()
}

func (s *Server) handlePing(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleIndex(w http.ResponseWriter, _ *http.Request) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "receiver page not found", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = w.Write(page)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "invalid multipart body", http.StatusBadRequest)
		return
	}

	compression := strings.ToLower(r.Header.Get("X-GhostDrop-Compression"))
	if !s.opts.EnableZstd {
		compression = ""
	}
	results := make([]UploadedFile, 0, 2)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			http.Error(w, "failed to read multipart body", http.StatusBadRequest)
			return
		}
		if part.FileName() == "" {
			_ = part.Close()
			continue
		}

		res, err := s.streamPartToDisk(part, compression)
		_ = part.Close()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		results = append(results, res)
		s.recordUploadedHistory(res, "completed")
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"uploaded": results})
}

func (s *Server) handleUploadStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	name := sanitizeFilename(r.URL.Query().Get("filename"))
	if name == "" {
		http.Error(w, "filename required", http.StatusBadRequest)
		return
	}

	uploadID, err := security.NewToken(16)
	if err != nil {
		http.Error(w, "failed to create upload id", http.StatusInternalServerError)
		return
	}
	target := filepath.Join(s.opts.SaveDir, time.Now().Format("20060102_150405")+"_"+uploadID[:8]+"_"+name)
	absTarget, err := filepath.Abs(target)
	if err != nil {
		http.Error(w, "invalid target path", http.StatusBadRequest)
		return
	}
	tmp := absTarget + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		http.Error(w, "could not create upload", http.StatusInternalServerError)
		return
	}
	_ = f.Close()
	now := time.Now()
	state := &chunkState{UploadID: uploadID, FileName: name, TargetPath: absTarget, TempPath: tmp, StartedAt: now, UpdatedAt: now}

	s.chunksMu.Lock()
	s.chunks[uploadID] = state
	s.chunksMu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(startChunkResponse{UploadID: uploadID, Offset: state.Offset})
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch && r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	uploadID := r.URL.Query().Get("upload_id")
	state := s.getChunkState(uploadID)
	if state == nil {
		http.Error(w, "unknown upload id", http.StatusNotFound)
		return
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.finished {
		http.Error(w, "upload already finished", http.StatusConflict)
		return
	}

	wantOffset := state.Offset
	if contentRange := r.Header.Get("Content-Range"); contentRange != "" {
		start, ok := parseContentRangeStart(contentRange)
		if !ok {
			http.Error(w, "invalid Content-Range", http.StatusBadRequest)
			return
		}
		wantOffset = start
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil || parsed < 0 {
			http.Error(w, "invalid offset", http.StatusBadRequest)
			return
		}
		wantOffset = parsed
	}
	if wantOffset != state.Offset {
		http.Error(w, fmt.Sprintf("offset mismatch current=%d", state.Offset), http.StatusConflict)
		return
	}

	compression := strings.ToLower(r.Header.Get("X-GhostDrop-Compression"))
	if !s.opts.EnableZstd {
		compression = ""
	}
	bytesWritten, err := appendToChunk(state.TempPath, state.Offset, r.Body, compression, int(s.rateLimit.Load()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if bytesWritten == 0 {
		http.Error(w, "empty chunk received; upload did not progress", http.StatusBadRequest)
		return
	}

	state.Offset += bytesWritten
	state.UpdatedAt = time.Now()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"upload_id": uploadID, "offset": state.Offset})
}

func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	state := s.getChunkState(r.URL.Query().Get("upload_id"))
	if state == nil {
		http.Error(w, "unknown upload id", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	state.mu.Lock()
	defer state.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"upload_id": state.UploadID, "offset": state.Offset, "file_name": state.FileName})
}

func (s *Server) handleUploadFinish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	uploadID := r.URL.Query().Get("upload_id")
	state := s.getChunkState(uploadID)
	if state == nil {
		http.Error(w, "unknown upload id", http.StatusNotFound)
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.finished {
		http.Error(w, "upload already finished", http.StatusConflict)
		return
	}
	if err := os.Rename(state.TempPath, state.TargetPath); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	state.finished = true
	hash, err := fileSHA256(state.TargetPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	fileInfo, statErr := os.Stat(state.TargetPath)
	fileSize := int64(0)
	if statErr == nil {
		fileSize = fileInfo.Size()
	}
	s.recordHistory(transferHistoryEntry{
		Name:      state.FileName,
		Size:      fileSize,
		Path:      state.TargetPath,
		SHA256:    hash,
		Duration:  time.Since(state.StartedAt).Round(time.Millisecond).String(),
		Status:    "completed",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})

	s.chunksMu.Lock()
	delete(s.chunks, uploadID)
	s.chunksMu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"upload_id": uploadID, "path": state.TargetPath, "sha256": hash})
}

func (s *Server) handleSessionComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	token := tokenFromRequest(r)
	if token == "" {
		http.Error(w, "token required", http.StatusBadRequest)
		return
	}
	if !s.sessions.RevokeSessionToken(token) {
		http.Error(w, "session token not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "session revoked"})
}

func (s *Server) handleVoiceMemo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		http.Error(w, "invalid multipart form", http.StatusBadRequest)
		return
	}
	file, hdr, err := r.FormFile("voice")
	if err != nil {
		http.Error(w, "voice file required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	compression := strings.ToLower(r.Header.Get("X-GhostDrop-Compression"))
	if !s.opts.EnableZstd {
		compression = ""
	}
	res, err := s.streamPartToDisk(wrapMultipartFile{Reader: file, Name: hdr.Filename}, compression)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.recordUploadedHistory(res, "completed")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

func (s *Server) handleSecureNote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var body struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(body.Note) == "" {
		http.Error(w, "note is empty", http.StatusBadRequest)
		return
	}
	plain := strings.TrimSpace(body.Note) + "\n"
	name := "note_" + time.Now().Format("20060102_150405") + ".txt"
	path := filepath.Join(s.opts.SaveDir, name)
	if err := os.WriteFile(path, []byte(plain), 0600); err != nil {
		http.Error(w, "failed to persist note", http.StatusInternalServerError)
		return
	}

	hash := sha256.Sum256([]byte(plain))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"path": path, "sha256": hex.EncodeToString(hash[:])})
}

func (s *Server) handleClipboardWS(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	upgrader := websocket.Upgrader{}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.clipboard.register(conn)
}

func (s *Server) handleClipboardPost(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var msg clipboardMessage
	if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(msg.Text) == "" {
		http.Error(w, "empty clipboard text", http.StatusBadRequest)
		return
	}
	if msg.Source == "" {
		msg.Source = "api"
	}
	msg.Timestamp = time.Now().UTC().Format(time.RFC3339)
	s.clipboard.broadcast <- msg
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleDevices(w http.ResponseWriter, _ *http.Request) {
	s.devicesMu.RLock()
	defer s.devicesMu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"devices": s.devices})
}

func (s *Server) handleLimit(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{"mbps": s.rateLimit.Load()})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		MBPS int64 `json:"mbps"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.MBPS < 0 {
		body.MBPS = 0
	}
	s.rateLimit.Store(body.MBPS)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int64{"mbps": s.rateLimit.Load()})
}

func (s *Server) handleP2POffer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.opts.EnableP2P {
		http.Error(w, "p2p disabled", http.StatusNotImplemented)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var in struct {
		SessionID string `json:"session_id"`
		OfferSDP  string `json:"offer_sdp"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if in.SessionID == "" || in.OfferSDP == "" {
		http.Error(w, "session_id and offer_sdp required", http.StatusBadRequest)
		return
	}
	answer, err := s.p2p.CreateAnswer(in.SessionID, in.OfferSDP)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodDelete {
		s.clearHistory()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "cleared"})
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 0
	if q := strings.TrimSpace(r.URL.Query().Get("limit")); q != "" {
		_, _ = fmt.Sscan(q, &limit)
		if limit < 0 {
			limit = 0
		}
	}
	s.historyMu.RLock()
	history := make([]transferHistoryEntry, len(s.history))
	copy(history, s.history)
	s.historyMu.RUnlock()
	if limit > 0 && limit < len(history) {
		history = history[:limit]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"history": history})
}

func (s *Server) handleShare(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	s.cleanupExpiredShares()

	if r.Method == http.MethodGet {
		s.sharesMu.RLock()
		shares := make([]shareEntry, 0, len(s.shares))
		for _, sh := range s.shares {
			if !sh.Revoked {
				shares = append(shares, sh)
			}
		}
		s.sharesMu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"shares": shares})
		return
	}

	if r.Method == http.MethodDelete {
		token := strings.TrimSpace(r.URL.Query().Get("share_token"))
		if token == "" {
			token = strings.TrimSpace(r.URL.Query().Get("token"))
		}
		if token == "" {
			http.Error(w, "token required", http.StatusBadRequest)
			return
		}
		if !s.revokeShare(token) {
			http.Error(w, "share token not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "revoked"})
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var body struct {
		Path       string `json:"path"`
		TTLMinutes int    `json:"ttl_minutes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	absPath, ok := s.isPathShareAllowed(body.Path)
	if !ok {
		http.Error(w, "path is outside allowed directories", http.StatusBadRequest)
		return
	}
	if body.TTLMinutes <= 0 {
		body.TTLMinutes = 60
	}
	if body.TTLMinutes > 24*7 {
		body.TTLMinutes = 24 * 7
	}

	st, err := os.Stat(absPath)
	if err != nil || st.IsDir() {
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	token, err := security.NewToken(18)
	if err != nil {
		http.Error(w, "failed to create share token", http.StatusInternalServerError)
		return
	}
	now := time.Now().UTC()
	expires := now.Add(time.Duration(body.TTLMinutes) * time.Minute)
	entry := shareEntry{
		Token:     token,
		Name:      filepath.Base(absPath),
		Path:      absPath,
		Size:      st.Size(),
		CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: expires.Format(time.RFC3339),
		Revoked:   false,
	}
	s.sharesMu.Lock()
	s.shares = append([]shareEntry{entry}, s.shares...)
	if len(s.shares) > 300 {
		s.shares = s.shares[:300]
	}
	s.sharesMu.Unlock()
	s.saveShares()

	scheme := "http"
	if s.opts.EnableTLS {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s:%d/s/%s", scheme, hostForURL(s.opts.Host), s.opts.Port, token)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"share": entry, "url": url})
}

func (s *Server) handleShareToken(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.URL.Path, "/s/")
	token = strings.TrimSpace(strings.Split(token, "/")[0])
	if token == "" {
		http.NotFound(w, r)
		return
	}
	entry, ok := s.findValidShare(token)
	if !ok {
		http.Error(w, "link invalid or expired", http.StatusGone)
		return
	}
	path, allowed := s.isPathShareAllowed(entry.Path)
	if !allowed {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", entry.Name))
	http.ServeFile(w, r, path)
}

func (s *Server) publishAndDiscover(ctx context.Context) {
	name := "GhostDrop-" + hostForURL(s.opts.Host)
	txt := []string{"v=1", fmt.Sprintf("port=%d", s.opts.Port)}
	srv, err := network.Publish(ctx, name, s.opts.Port, txt)
	if err == nil {
		defer srv.Shutdown()
	} else {
		log.Printf("mdns publish failed: %v", err)
	}

	ticker := time.NewTicker(6 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			devices, err := network.Discover(ctx, 2*time.Second)
			if err != nil {
				continue
			}
			s.devicesMu.Lock()
			s.devices = devices
			s.devicesMu.Unlock()
		}
	}
}

func (s *Server) isAuthorized(r *http.Request) bool {
	if strings.TrimSpace(s.opts.AccessPIN) != "" {
		if pinFromRequest(r) != s.opts.AccessPIN {
			return false
		}
	}

	token := tokenFromRequest(r)

	if token == "" {
		return s.opts.AccessToken == ""
	}
	if s.opts.AccessToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.opts.AccessToken)) == 1 {
		return true
	}
	return s.sessions.ValidateSessionToken(token)
}

func pinFromRequest(r *http.Request) string {
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		pin = r.Header.Get("X-GhostDrop-PIN")
	}
	return strings.TrimSpace(pin)
}

func (s *Server) streamPartToDisk(part interface {
	Read([]byte) (int, error)
	FileName() string
}, compression string) (UploadedFile, error) {
	name := sanitizeFilename(part.FileName())
	if name == "" {
		return UploadedFile{}, errors.New("invalid filename")
	}
	id, err := security.NewToken(8)
	if err != nil {
		return UploadedFile{}, err
	}
	target := filepath.Join(s.opts.SaveDir, time.Now().Format("20060102_150405")+"_"+id+"_"+name)

	absRoot, err := filepath.Abs(s.opts.SaveDir)
	if err != nil {
		return UploadedFile{}, err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return UploadedFile{}, err
	}
	if !strings.HasPrefix(absTarget, absRoot+string(filepath.Separator)) && absTarget != absRoot {
		return UploadedFile{}, errors.New("sandbox violation")
	}

	tmp := absTarget + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return UploadedFile{}, err
	}
	defer f.Close()

	hasher := sha256.New()
	bw := bufio.NewWriterSize(io.MultiWriter(f, hasher), 1024*1024)
	stream, err := wrapCompressionReader(part, compression)
	if err != nil {
		_ = os.Remove(tmp)
		return UploadedFile{}, err
	}
	defer stream.Close()
	streamReader := newRateLimitedReader(stream, int(s.rateLimit.Load()))
	start := time.Now()
	n, err := io.CopyBuffer(bw, streamReader, make([]byte, 1024*1024))
	if err != nil {
		_ = os.Remove(tmp)
		return UploadedFile{}, err
	}
	if err := bw.Flush(); err != nil {
		_ = os.Remove(tmp)
		return UploadedFile{}, err
	}
	if err := os.Rename(tmp, absTarget); err != nil {
		_ = os.Remove(tmp)
		return UploadedFile{}, err
	}

	return UploadedFile{
		Name:     name,
		Size:     n,
		Path:     absTarget,
		SHA256:   hex.EncodeToString(hasher.Sum(nil)),
		Duration: time.Since(start).String(),
	}, nil
}

func hostForURL(host string) string {
	if host == "" || host == "0.0.0.0" {
		return "localhost"
	}
	return host
}

func tokenFromRequest(r *http.Request) string {
	token := r.URL.Query().Get("token")
	if token == "" {
		token = r.Header.Get("X-GhostDrop-Token")
	}
	return token
}

func parseContentRangeStart(contentRange string) (int64, bool) {
	trimmed := strings.TrimSpace(contentRange)
	if !strings.HasPrefix(trimmed, "bytes ") {
		return 0, false
	}
	span := strings.TrimPrefix(trimmed, "bytes ")
	dash := strings.Index(span, "-")
	if dash < 1 {
		return 0, false
	}
	startPart := span[:dash]
	start, err := strconv.ParseInt(startPart, 10, 64)
	if err != nil || start < 0 {
		return 0, false
	}
	return start, true
}

func (s *Server) getChunkState(uploadID string) *chunkState {
	s.chunksMu.Lock()
	defer s.chunksMu.Unlock()
	return s.chunks[uploadID]
}

func (s *Server) historyFilePath() string {
	return filepath.Join(s.opts.SaveDir, ".ghostdrop_history.json")
}

func (s *Server) loadHistory() error {
	data, err := os.ReadFile(s.historyFilePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var history []transferHistoryEntry
	if err := json.Unmarshal(data, &history); err != nil {
		return err
	}
	s.historyMu.Lock()
	s.history = history
	s.historyMu.Unlock()
	return nil
}

func (s *Server) saveHistory() {
	s.historyMu.RLock()
	data, err := json.Marshal(s.history)
	s.historyMu.RUnlock()
	if err != nil {
		return
	}
	_ = os.WriteFile(s.historyFilePath(), data, 0600)
}

func (s *Server) recordHistory(entry transferHistoryEntry) {
	s.historyMu.Lock()
	s.history = append([]transferHistoryEntry{entry}, s.history...)
	if len(s.history) > 200 {
		s.history = s.history[:200]
	}
	s.historyMu.Unlock()
	s.saveHistory()
}

func (s *Server) clearHistory() {
	s.historyMu.Lock()
	s.history = nil
	s.historyMu.Unlock()
	s.saveHistory()
}

func (s *Server) recordUploadedHistory(res UploadedFile, status string) {
	s.recordHistory(transferHistoryEntry{
		Name:      res.Name,
		Size:      res.Size,
		Path:      res.Path,
		SHA256:    res.SHA256,
		Duration:  res.Duration,
		Status:    status,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) sharesFilePath() string {
	return filepath.Join(s.opts.SaveDir, ".ghostdrop_shares.json")
}

func (s *Server) loadShares() error {
	data, err := os.ReadFile(s.sharesFilePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var shares []shareEntry
	if err := json.Unmarshal(data, &shares); err != nil {
		return err
	}
	s.sharesMu.Lock()
	s.shares = shares
	s.sharesMu.Unlock()
	return nil
}

func (s *Server) saveShares() {
	s.sharesMu.RLock()
	data, err := json.Marshal(s.shares)
	s.sharesMu.RUnlock()
	if err != nil {
		return
	}
	_ = os.WriteFile(s.sharesFilePath(), data, 0600)
}

func (s *Server) revokeShare(token string) bool {
	s.sharesMu.Lock()
	defer s.sharesMu.Unlock()
	for i := range s.shares {
		if s.shares[i].Token == token && !s.shares[i].Revoked {
			s.shares[i].Revoked = true
			go s.saveShares()
			return true
		}
	}
	return false
}

func (s *Server) cleanupExpiredShares() {
	now := time.Now().UTC()
	changed := false
	s.sharesMu.Lock()
	for i := range s.shares {
		if s.shares[i].Revoked {
			continue
		}
		exp, err := time.Parse(time.RFC3339, s.shares[i].ExpiresAt)
		if err != nil || now.After(exp) {
			s.shares[i].Revoked = true
			changed = true
		}
	}
	s.sharesMu.Unlock()
	if changed {
		s.saveShares()
	}
}

func (s *Server) findValidShare(token string) (shareEntry, bool) {
	s.cleanupExpiredShares()
	now := time.Now().UTC()
	s.sharesMu.RLock()
	defer s.sharesMu.RUnlock()
	for _, sh := range s.shares {
		if sh.Token != token || sh.Revoked {
			continue
		}
		exp, err := time.Parse(time.RFC3339, sh.ExpiresAt)
		if err != nil || now.After(exp) {
			return shareEntry{}, false
		}
		if _, err := os.Stat(sh.Path); err != nil {
			return shareEntry{}, false
		}
		return sh, true
	}
	return shareEntry{}, false
}

func (s *Server) isPathShareAllowed(path string) (string, bool) {
	abs, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil || abs == "" {
		return "", false
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	allowedRoots := []string{s.opts.SaveDir, s.opts.ShareDir}
	for _, root := range allowedRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		absRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		absRoot, err = filepath.EvalSymlinks(absRoot)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(absRoot, abs)
		if err == nil && rel != "." && filepath.IsLocal(rel) {
			return abs, true
		}
	}
	return "", false
}

func appendToChunk(path string, offset int64, body io.Reader, compression string, rateLimitMB int) (int64, error) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	r, err := wrapCompressionReader(body, compression)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	n, err := io.CopyBuffer(f, newRateLimitedReader(r, rateLimitMB), make([]byte, 1024*1024))
	if err != nil {
		return 0, errors.Join(err, f.Truncate(offset))
	}
	return n, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, 1024*1024)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitizeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." || name == "/" {
		return ""
	}
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	return name
}

func (s *Server) shareHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthorized(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		rel := filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/share/"))
		if !filepath.IsLocal(rel) {
			http.NotFound(w, r)
			return
		}
		root, rootErr := filepath.EvalSymlinks(s.opts.ShareDir)
		path, pathErr := filepath.EvalSymlinks(filepath.Join(s.opts.ShareDir, rel))
		inside, relErr := filepath.Rel(root, path)
		if rootErr != nil || pathErr != nil || relErr != nil || !filepath.IsLocal(inside) {
			http.NotFound(w, r)
			return
		}
		for _, part := range strings.Split(inside, string(filepath.Separator)) {
			if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".part") {
				http.NotFound(w, r)
				return
			}
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(path)))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, path)
	})
}

type wrapMultipartFile struct {
	Reader io.Reader
	Name   string
}

func (w wrapMultipartFile) Read(p []byte) (int, error) { return w.Reader.Read(p) }
func (w wrapMultipartFile) FileName() string           { return w.Name }
