package network

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// CloudflareTunnel manages Quick Tunnel connections
type CloudflareTunnel struct {
	cmd        *exec.Cmd
	publicURL  string
	localPort  int
	useTLS     bool
	cancelFunc context.CancelFunc
	readyC     chan string
	failC      chan error
	failOnce   sync.Once
	urlOnce    sync.Once
}

// StartQuickTunnel starts a Cloudflare Quick Tunnel to expose local port
func StartQuickTunnel(ctx context.Context, localPort int, useTLS bool) (*CloudflareTunnel, error) {
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		tunnel, err := startQuickTunnelOnce(ctx, localPort, useTLS)
		if err == nil {
			return tunnel, nil
		}
		lastErr = err
		if !strings.Contains(strings.ToLower(err.Error()), "rate-limited") || attempt == 3 {
			break
		}
		backoff := time.Duration(attempt*2) * time.Second
		fmt.Fprintf(os.Stderr, "[TUNNEL] rate limited, retrying in %s...\n", backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return nil, fmt.Errorf("context cancelled")
		}
	}
	return nil, lastErr
}

func startQuickTunnelOnce(parent context.Context, localPort int, useTLS bool) (*CloudflareTunnel, error) {
	bin, err := cloudflaredBinaryPath()
	if err != nil {
		return nil, fmt.Errorf("cloudflared not found: %w", err)
	}

	ctx, cancel := context.WithCancel(parent)

	tunnel := &CloudflareTunnel{
		localPort:  localPort,
		useTLS:     useTLS,
		cancelFunc: cancel,
		readyC:     make(chan string, 1),
		failC:      make(chan error, 1),
	}

	originScheme := "http"
	if useTLS {
		originScheme = "https"
	}

	args := []string{
		"tunnel",
		"--url", fmt.Sprintf("%s://127.0.0.1:%d", originScheme, localPort),
		"--protocol", "http2",
		"--no-autoupdate",
	}
	if useTLS {
		args = append(args, "--no-tls-verify")
	}

	tunnel.cmd = exec.CommandContext(ctx, bin, args...)

	stdout, err := tunnel.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	stderr, err := tunnel.cmd.StderrPipe()
	if err != nil {
		return nil, err
	}

	if err := tunnel.cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start cloudflared: %w", err)
	}

	go tunnel.parseOutput(stdout, stderr)

	select {
	case url := <-tunnel.readyC:
		tunnel.publicURL = url
		return tunnel, nil
	case err := <-tunnel.failC:
		tunnel.Stop()
		return nil, err
	case <-time.After(30 * time.Second):
		tunnel.Stop()
		return nil, fmt.Errorf("cloudflare tunnel startup timeout")
	case <-ctx.Done():
		tunnel.Stop()
		return nil, fmt.Errorf("context cancelled")
	}
}

// PublicURL returns the public URL of the tunnel
func (ct *CloudflareTunnel) PublicURL() string {
	return ct.publicURL
}

// Stop terminates the tunnel
func (ct *CloudflareTunnel) Stop() error {
	if ct.cmd != nil && ct.cmd.Process != nil {
		ct.cmd.Process.Kill()
		ct.cmd.Wait()
	}
	if ct.cancelFunc != nil {
		ct.cancelFunc()
	}
	return nil
}

func (ct *CloudflareTunnel) parseOutput(stdout, stderr io.ReadCloser) {
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		ct.scanStream(stdout)
	}()

	go func() {
		defer wg.Done()
		ct.scanStream(stderr)
	}()

	wg.Wait()
}

func (ct *CloudflareTunnel) scanStream(stream io.Reader) {
	urlPattern := regexp.MustCompile(`(https://[a-zA-Z0-9.-]+\.trycloudflare\.com)`)
	scanner := bufio.NewScanner(stream)

	for scanner.Scan() {
		line := scanner.Text()
		if matches := urlPattern.FindStringSubmatch(line); len(matches) > 0 {
			ct.urlOnce.Do(func() {
				fmt.Fprintf(os.Stderr, "[TUNNEL] Public URL: %s\n", matches[0])
				select {
				case ct.readyC <- matches[0]:
				default:
				}
			})
			continue
		}

		lower := strings.ToLower(line)
		if strings.Contains(lower, "429 too many requests") || strings.Contains(lower, "error code: 1015") {
			ct.signalFail(fmt.Errorf("cloudflare quick tunnel is rate-limited (429). please wait 1-2 minutes and retry"))
			continue
		}
		if strings.Contains(lower, "failed to unmarshal quick tunnel") {
			ct.signalFail(fmt.Errorf("cloudflare tunnel startup failed due to quick tunnel API response"))
			continue
		}
		if strings.Contains(lower, "receive buffer size") {
			continue
		}
		if strings.Contains(lower, "error") || strings.Contains(lower, "failed") {
			fmt.Fprintf(os.Stderr, "[TUNNEL] %s\n", line)
		}
	}
}

func (ct *CloudflareTunnel) signalFail(err error) {
	ct.failOnce.Do(func() {
		select {
		case ct.failC <- err:
		default:
		}
	})
}

func checkCloudflareInstalled() error {
	bin, err := cloudflaredBinaryPath()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "--version")
	return cmd.Run()
}

// IsCloudflareAvailable checks if cloudflared is installed
func IsCloudflareAvailable() bool {
	return checkCloudflareInstalled() == nil
}

// EnsureCloudflaredInstalled verifies cloudflared and installs it to ~/.local/bin if missing.
func EnsureCloudflaredInstalled() (bool, string) {
	if IsCloudflareAvailable() {
		return true, "cloudflared ready"
	}

	if runtime.GOOS != "linux" {
		return false, "cloudflared missing (auto-install currently supported on Linux only)"
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return false, "cloudflared missing and cannot resolve home directory"
	}

	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		return false, "failed creating ~/.local/bin for cloudflared"
	}

	target := filepath.Join(localBin, "cloudflared")
	binaryName, ok := cloudflaredLinuxBinaryName(runtime.GOARCH)
	if !ok {
		return false, fmt.Sprintf("cloudflared auto-install unsupported architecture: %s", runtime.GOARCH)
	}
	url := fmt.Sprintf("https://github.com/cloudflare/cloudflared/releases/latest/download/%s", binaryName)

	cmd := exec.Command("sh", "-c", fmt.Sprintf("curl -fsSL %q -o %q && chmod +x %q", url, target, target))
	if out, err := cmd.CombinedOutput(); err != nil {
		return false, fmt.Sprintf("cloudflared auto-install failed: %v (%s)", err, string(out))
	}

	if err := checkCloudflareInstalled(); err != nil {
		return false, "cloudflared download finished but binary is still unavailable"
	}

	return true, "installed cloudflared to ~/.local/bin"
}

func cloudflaredLinuxBinaryName(arch string) (string, bool) {
	switch arch {
	case "amd64":
		return "cloudflared-linux-amd64", true
	case "arm64":
		return "cloudflared-linux-arm64", true
	case "386":
		return "cloudflared-linux-386", true
	case "arm":
		return "cloudflared-linux-arm", true
	default:
		return "", false
	}
}

func cloudflaredBinaryPath() (string, error) {
	if p, err := exec.LookPath("cloudflared"); err == nil {
		return p, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	local := filepath.Join(home, ".local", "bin", "cloudflared")
	if st, err := os.Stat(local); err == nil && !st.IsDir() {
		return local, nil
	}

	return "", fmt.Errorf("cloudflared not found in PATH or ~/.local/bin")
}

// InstallCloudflarePrompt provides instruction for installing cloudflared
func InstallCloudflarePrompt() string {
	return `
Cloudflare Quick Tunnel not available. Install it:

macOS (Homebrew):
  brew install cloudflare/cloudflare/cloudflared

Linux (Debian/Ubuntu):
  wget -q https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-amd64.deb
  sudo dpkg -i cloudflared-linux-amd64.deb
	# arm64 devices: use cloudflared-linux-arm64.deb instead

Windows:
  Download: https://github.com/cloudflare/cloudflared/releases/latest

Or visit: https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/install-and-setup/tunnel-guide/
`
}
