package transfer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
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
	devicesMu sync.RWMutex
	devices   []network.Device
	p2p       *p2p.Manager
	rateLimit atomic.Int64
}

type UploadedFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Duration string `json:"duration"`
}

type chunkState struct {
	UploadID   string    `json:"upload_id"`
	FileName   string    `json:"file_name"`
	TargetPath string    `json:"target_path"`
	TempPath   string    `json:"temp_path"`
	Offset     int64     `json:"offset"`
	SHA256     string    `json:"sha256"`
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

	return fmt.Sprintf("%s://%s:%d/?token=%s", scheme, hostForURL(s.opts.Host), s.opts.Port, token), nil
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
	mux.Handle("/share/", s.shareHandler())

	s.httpSrv = &http.Server{
		Addr:              fmt.Sprintf("%s:%d", s.opts.Host, s.opts.Port),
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
	target := filepath.Join(s.opts.SaveDir, time.Now().Format("20060102_150405")+"_"+name)
	absTarget, err := filepath.Abs(target)
	if err != nil {
		http.Error(w, "invalid target path", http.StatusBadRequest)
		return
	}
	tmp := absTarget + ".part"

	state := &chunkState{UploadID: uploadID, FileName: name, TargetPath: absTarget, TempPath: tmp, Offset: 0, UpdatedAt: time.Now()}
	if st, err := os.Stat(tmp); err == nil {
		state.Offset = st.Size()
	}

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
		var parsed int64
		_, _ = fmt.Sscan(v, &parsed)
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
	bytesWritten, sha, err := appendToChunk(state.TempPath, r.Body, compression, int(s.rateLimit.Load()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	state.Offset += bytesWritten
	if sha != "" {
		state.SHA256 = sha
	}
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
	_ = json.NewEncoder(w).Encode(state)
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
	if err := os.Rename(state.TempPath, state.TargetPath); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	hash, err := fileSHA256(state.TargetPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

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
	upgrader := websocket.Upgrader{CheckOrigin: func(_ *http.Request) bool { return true }}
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
	token := tokenFromRequest(r)

	if s.opts.AccessToken != "" {
		return token == s.opts.AccessToken
	}

	if token == "" {
		return true
	}

	return s.sessions.ValidateSessionToken(token)
}

func (s *Server) streamPartToDisk(part interface {
	Read([]byte) (int, error)
	FileName() string
}, compression string) (UploadedFile, error) {
	name := filepath.Base(strings.TrimSpace(part.FileName()))
	if name == "." || name == "/" || name == "" {
		return UploadedFile{}, errors.New("invalid filename")
	}

	name = strings.ReplaceAll(name, string(filepath.Separator), "_")
	target := filepath.Join(s.opts.SaveDir, time.Now().Format("20060102_150405")+"_"+name)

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
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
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
	var start int64
	if _, err := fmt.Sscan(startPart, &start); err != nil || start < 0 {
		return 0, false
	}
	return start, true
}

func (s *Server) getChunkState(uploadID string) *chunkState {
	s.chunksMu.Lock()
	defer s.chunksMu.Unlock()
	return s.chunks[uploadID]
}

func appendToChunk(path string, body io.Reader, compression string, rateLimitMB int) (int64, string, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()

	r, err := wrapCompressionReader(body, compression)
	if err != nil {
		return 0, "", err
	}
	defer r.Close()
	rReader := newRateLimitedReader(r, rateLimitMB)

	n, err := io.CopyBuffer(f, rReader, make([]byte, 1024*1024))
	if err != nil {
		return 0, "", err
	}
	sha, err := fileSHA256(path)
	if err != nil {
		return n, "", err
	}
	return n, sha, nil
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
	if name == "" || name == "." || name == "/" {
		return ""
	}
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	return name
}

func (s *Server) shareHandler() http.Handler {
	fs := http.FileServer(http.Dir(s.opts.ShareDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthorized(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.StripPrefix("/share/", fs).ServeHTTP(w, r)
	})
}

type wrapMultipartFile struct {
	Reader io.Reader
	Name   string
}

func (w wrapMultipartFile) Read(p []byte) (int, error) { return w.Reader.Read(p) }
func (w wrapMultipartFile) FileName() string           { return w.Name }
