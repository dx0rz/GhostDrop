package tui

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/network"
	"github.com/abdalla/GhostDrop/internal/transfer"
)

type tickMsg time.Time
type errMsg struct{ err error }
type devicesMsg struct{ devices []network.Device }

type model struct {
	startedAt time.Time
	urls      []string
	oneTime   string
	qrURL     string
	qrASCII   string
	devices   []network.Device
	width     int
	height    int
	err       error
	ctx       context.Context
	cancel    context.CancelFunc
	server    *transfer.Server
	tunnel    *network.CloudflareTunnel
	tunnelURL string
}

func Run(opts config.Options) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ctx, cancel := context.WithCancel(ctx)
	srv := transfer.NewServer(opts)
	one, _ := srv.CreateOneTimeLink(30 * time.Minute)

	scheme := "http"
	if opts.EnableTLS {
		scheme = "https"
	}

	ips := network.LocalIPv4()
	urls := make([]string, 0, len(ips))
	for _, ip := range ips {
		urls = append(urls, fmt.Sprintf("%s://%s:%d", scheme, ip, opts.Port))
	}
	if len(urls) == 0 {
		urls = []string{fmt.Sprintf("%s://localhost:%d", scheme, opts.Port)}
	}

	m := model{
		startedAt: time.Now(),
		urls:      urls,
		oneTime:   one,
		qrURL:     firstURL(urls),
		ctx:       ctx,
		cancel:    cancel,
		server:    srv,
	}

	// Start Cloudflare tunnel if enabled
	if opts.EnableCloudflare {
		if !network.IsCloudflareAvailable() {
			return fmt.Errorf("cloudflare mode requested but cloudflared is unavailable\n%s", network.InstallCloudflarePrompt())
		} else {
			if tunnel, err := network.StartQuickTunnel(ctx, opts.Port); err == nil {
				m.tunnel = tunnel
				m.tunnelURL = tunnel.PublicURL()
				fmt.Fprintf(os.Stderr, "✓ Cloudflare tunnel started: %s\n", m.tunnelURL)
				m.urls = []string{m.tunnelURL}
				m.qrURL = m.tunnelURL
				m.oneTime = ""
			} else {
				return fmt.Errorf("cloudflare tunnel failed: %w", err)
			}
		}
	}

	m.qrASCII = renderQRCodeASCII(m.qrURL, 80)

	p := tea.NewProgram(m, tea.WithAltScreen())
	return p.Start()
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.startServerCmd(), tickCmd(), discoverDevicesCmd())
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.KeyMsg:
		s := v.String()
		if s == "ctrl+c" || s == "q" {
			m.cancel()
			// Stop tunnel if running
			if m.tunnel != nil {
				m.tunnel.Stop()
			}
			return m, tea.Quit
		}
	case errMsg:
		m.err = v.err
		if m.tunnel != nil {
			m.tunnel.Stop()
		}
		return m, tea.Quit
	case tickMsg:
		return m, tea.Batch(tickCmd(), discoverDevicesCmd())
	case tea.WindowSizeMsg:
		m.width = v.Width
		m.height = v.Height
		m.qrASCII = renderQRCodeASCII(m.qrURL, v.Width)
	case devicesMsg:
		m.devices = v.devices
	}
	return m, nil
}

func (m model) View() string {
	// Ghost-themed colors
	ghostBlack := lipgloss.Color("16")     // Deep black
	ghostCyan := lipgloss.Color("51")      // Bright cyan #00ffff
	ghostWhite := lipgloss.Color("231")    // Bright white
	ghostGray := lipgloss.Color("238")     // Dark gray
	ghostRed := lipgloss.Color("196")      // Error red
	ghostPurple := lipgloss.Color("135")   // Purple accent

	// Compact header to avoid clipping in narrow terminals
	headerText := "GHOSTDROP TERMINAL"
	if m.tunnelURL != "" {
		headerText = "GHOSTDROP TERMINAL | CLOUDFLARE MODE"
	}
	header := lipgloss.NewStyle().
		Bold(true).
		Foreground(ghostCyan).
		Render(headerText)

	// Status panel
	statusStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ghostCyan).
		Padding(1, 2).
		Background(ghostBlack)

	status := "🟢 ONLINE"
	uptime := fmt.Sprintf("├─ Uptime: %s", time.Since(m.startedAt).Round(time.Second))
	portLine := fmt.Sprintf("├─ Port: %d", m.extractPort())
	exitCmd := "└─ Press [q] to quit"

	statusContent := lipgloss.NewStyle().Foreground(ghostCyan).Render(status) + "\n" +
		lipgloss.NewStyle().Foreground(ghostGray).Render(uptime) + "\n" +
		lipgloss.NewStyle().Foreground(ghostGray).Render(portLine) + "\n" +
		lipgloss.NewStyle().Foreground(ghostPurple).Render(exitCmd)

	statusPanel := statusStyle.Render(statusContent)

	// Receiver URLs panel
	urlsStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ghostCyan).
		Padding(1, 2).
		Background(ghostBlack)

	urlsContent := strings.Builder{}
	urlsContent.WriteString(lipgloss.NewStyle().Foreground(ghostCyan).Bold(true).Render("📡 Receiver Links") + "\n\n")

	if m.tunnelURL != "" {
		urlsContent.WriteString(lipgloss.NewStyle().Foreground(ghostCyan).Italic(true).Render("Public (Cloudflare):") + "\n")
		urlsContent.WriteString(lipgloss.NewStyle().Foreground(ghostCyan).Bold(true).Render("  🌍 " + m.tunnelURL) + "\n")
	} else {
		urlsContent.WriteString(lipgloss.NewStyle().Foreground(ghostGray).Italic(true).Render("Local Network:") + "\n")
		for i, u := range m.urls {
			displayURL := fmt.Sprintf("  [%d] %s", i+1, u)
			urlsContent.WriteString(lipgloss.NewStyle().Foreground(ghostWhite).Render(displayURL) + "\n")
		}

		if m.oneTime != "" {
			urlsContent.WriteString("\n" + lipgloss.NewStyle().Foreground(ghostPurple).Render("🔐 One-time Link (30m)") + "\n")
			urlsContent.WriteString(lipgloss.NewStyle().Foreground(ghostWhite).Render("  "+m.oneTime) + "\n")
		}
	}

	urlsPanel := urlsStyle.Render(urlsContent.String())

	// QR Code panel
	qrStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ghostCyan).
		Padding(0, 1).
		Background(ghostBlack)

	qrCode := strings.Builder{}
	qrCode.WriteString(lipgloss.NewStyle().Foreground(ghostCyan).Bold(true).Render("📱 Scan QR Code") + "\n\n")
	qrCode.WriteString(lipgloss.NewStyle().Foreground(ghostWhite).Render(m.qrASCII))
	qrPanel := qrStyle.Render(qrCode.String())

	// Device map panel
	deviceStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ghostCyan).
		Padding(1, 2).
		Background(ghostBlack)

	devicesContent := strings.Builder{}
	devicesContent.WriteString(lipgloss.NewStyle().Foreground(ghostCyan).Bold(true).Render("🔗 Connected Devices") + "\n\n")
	if len(m.devices) == 0 {
		devicesContent.WriteString(lipgloss.NewStyle().Foreground(ghostGray).Italic(true).Render("  Scanning for peers on LAN..."))
	} else {
		for i, d := range m.devices {
			marker := "├─ "
			if i == len(m.devices)-1 {
				marker = "└─ "
			}
			devLine := fmt.Sprintf("%s%s [%s:%d]", marker, d.Name, d.Addr, d.Port)
			devicesContent.WriteString(lipgloss.NewStyle().Foreground(ghostWhite).Render(devLine) + "\n")
		}
	}
	devicesPanel := deviceStyle.Render(devicesContent.String())

	// Error handling
	errLine := ""
	if m.err != nil {
		errLine = lipgloss.NewStyle().Foreground(ghostRed).Bold(true).Render("⚠️  Error: " + m.err.Error()) + "\n"
	}

	// Layout assembly
	mainBody := lipgloss.JoinVertical(lipgloss.Left,
		statusPanel,
		"",
		urlsPanel,
		"",
		qrPanel,
		"",
		devicesPanel,
		"",
		lipgloss.NewStyle().Foreground(ghostGray).Italic(true).Render("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"),
	)

	return header + "\n\n" + mainBody + "\n" + errLine
}

func (m model) extractPort() int {
	if len(m.urls) > 0 && len(m.urls[0]) > 0 {
		// Parse port from URL like "http://192.168.1.1:8787"
		parts := strings.Split(m.urls[0], ":")
		if len(parts) >= 3 {
			portStr := parts[len(parts)-1]
			if port, _ := strconv.Atoi(portStr); port > 0 {
				return port
			}
		}
	}
	return 8787
}

func (m model) startServerCmd() tea.Cmd {
	return func() tea.Msg {
		err := m.server.Start(m.ctx)
		if err != nil && err.Error() != "http: Server closed" {
			return errMsg{err: err}
		}
		_ = os.Stdout.Sync()
		return nil
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func discoverDevicesCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		devices, _ := network.Discover(ctx, 1200*time.Millisecond)
		return devicesMsg{devices: devices}
	}
}

func firstURL(urls []string) string {
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}

func renderQRCodeASCII(content string, terminalWidth int) string {
	if strings.TrimSpace(content) == "" {
		return "QR unavailable"
	}
	q, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return "QR generation failed"
	}
	bm := q.Bitmap()
	if len(bm) == 0 {
		return "QR bitmap empty"
	}

	maxCols := 80
	if terminalWidth > 0 {
		maxCols = terminalWidth - 8
		if maxCols < 20 {
			maxCols = 20
		}
	}

	step := 1
	for len(bm)/step > maxCols {
		step++
	}

	var b strings.Builder
	for y := 0; y < len(bm); y += step {
		for x := 0; x < len(bm[y]); x += step {
			if bm[y][x] {
				b.WriteString("██")
			} else {
				b.WriteString("  ")
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
