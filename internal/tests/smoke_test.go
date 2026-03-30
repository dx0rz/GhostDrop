package tests

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/transfer"
)

func TestSmokeResumeWithSessionTokenAndStableSHA256(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	port := freePort(t)
	opts := config.DefaultOptions()
	opts.Host = "127.0.0.1"
	opts.Port = port
	opts.SaveDir = tmp
	opts.ShareDir = tmp
	opts.EnableTLS = false
	opts.EnableMDNS = false
	opts.EnableP2P = false
	opts.EnableZstd = true
	opts.RateLimitMB = 2

	srv := transfer.NewServer(opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = srv.Start(ctx)
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitForReady(t, base+"/api/ping")

	sessionLink, err := srv.CreateOneTimeLink(30 * time.Minute)
	if err != nil {
		t.Fatalf("CreateOneTimeLink: %v", err)
	}
	token := tokenFromLink(t, sessionLink)

	payload := make([]byte, 2*1024*1024)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	expectedSHA := sha256.Sum256(payload)

	uploadID := startUpload(t, base, token, "smoke.bin")

	firstHalf := payload[:len(payload)/2]
	secondHalf := payload[len(payload)/2:]

	chunkUpload(t, base, token, uploadID, 0, firstHalf, true)

	statusOffset := uploadStatusOffset(t, base, token, uploadID)
	if statusOffset <= 0 {
		t.Fatalf("expected positive offset after first chunk, got %d", statusOffset)
	}

	chunkUpload(t, base, token, uploadID, statusOffset, secondHalf, true)

	sha, path := finishUpload(t, base, token, uploadID)
	if sha != hex.EncodeToString(expectedSHA[:]) {
		t.Fatalf("sha mismatch, expected %s got %s", hex.EncodeToString(expectedSHA[:]), sha)
	}
	if !strings.HasPrefix(path, filepath.Clean(tmp)+string(filepath.Separator)) {
		t.Fatalf("unexpected output path: %s", path)
	}

	if err := revokeSession(t, base, token); err != nil {
		t.Fatalf("revoke session: %v", err)
	}

	resp, err := http.Get(base + "/api/upload/status?token=" + url.QueryEscape(token) + "&upload_id=revoked-check")
	if err != nil {
		t.Fatalf("post-revoke request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected forbidden after session revoke, got %d", resp.StatusCode)
	}
}

func startUpload(t *testing.T, base, token, filename string) string {
	t.Helper()
	resp, err := http.Post(base+"/api/upload/start?token="+url.QueryEscape(token)+"&filename="+url.QueryEscape(filename), "application/octet-stream", nil)
	if err != nil {
		t.Fatalf("start upload: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("start upload status %d body=%s", resp.StatusCode, string(b))
	}
	var out struct {
		UploadID string `json:"upload_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode start upload: %v", err)
	}
	if out.UploadID == "" {
		t.Fatal("empty upload id")
	}
	return out.UploadID
}

func chunkUpload(t *testing.T, base, token, uploadID string, offset int64, payload []byte, useCompression bool) {
	t.Helper()
	body := payload
	headers := map[string]string{}
	if useCompression {
		enc, err := zstdCompress(payload)
		if err != nil {
			t.Fatalf("zstd compress: %v", err)
		}
		body = enc
		headers["X-GhostDrop-Compression"] = "zstd"
	}
	headers["Content-Range"] = fmt.Sprintf("bytes %d-%d/*", offset, offset+int64(len(payload))-1)

	req, err := http.NewRequest(http.MethodPatch, base+"/api/upload/chunk?token="+url.QueryEscape(token)+"&upload_id="+url.QueryEscape(uploadID), bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new chunk request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do chunk request: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("chunk upload status %d body=%s", res.StatusCode, string(b))
	}
}

func uploadStatusOffset(t *testing.T, base, token, uploadID string) int64 {
	t.Helper()
	res, err := http.Get(base + "/api/upload/status?token=" + url.QueryEscape(token) + "&upload_id=" + url.QueryEscape(uploadID))
	if err != nil {
		t.Fatalf("upload status: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("upload status code %d body=%s", res.StatusCode, string(b))
	}
	var out struct {
		Offset int64 `json:"offset"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	return out.Offset
}

func finishUpload(t *testing.T, base, token, uploadID string) (sha string, path string) {
	t.Helper()
	res, err := http.Post(base+"/api/upload/finish?token="+url.QueryEscape(token)+"&upload_id="+url.QueryEscape(uploadID), "application/octet-stream", nil)
	if err != nil {
		t.Fatalf("finish upload: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("finish status %d body=%s", res.StatusCode, string(b))
	}
	var out struct {
		SHA256 string `json:"sha256"`
		Path   string `json:"path"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode finish: %v", err)
	}
	return out.SHA256, out.Path
}

func revokeSession(t *testing.T, base, token string) error {
	t.Helper()
	res, err := http.Post(base+"/api/session/complete?token="+url.QueryEscape(token), "application/json", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		return fmt.Errorf("status %d body=%s", res.StatusCode, string(b))
	}
	return nil
}

func waitForReady(t *testing.T, pingURL string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, err := http.Get(pingURL)
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become ready in time")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func tokenFromLink(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse token link: %v", err)
	}
	token := u.Query().Get("token")
	if token == "" {
		t.Fatal("empty token in link")
	}
	return token
}

func zstdCompress(payload []byte) ([]byte, error) {
	var out bytes.Buffer
	enc, err := zstd.NewWriter(&out)
	if err != nil {
		return nil, err
	}
	if _, err := enc.Write(payload); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen random port: %v", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}
