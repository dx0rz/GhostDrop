package tui

import (
	"context"
	"fmt"
	"net/url"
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
		if len(strings.TrimSpace(opts.AccessToken)) < 24 {
			return fmt.Errorf("public tunnel requires a random --token of at least 24 characters; use --cli --tui --cloudflare --token")
		}
		if !network.IsCloudflareAvailable() {
			return fmt.Errorf("cloudflare mode requested but cloudflared is unavailable\n%s", network.InstallCloudflarePrompt())
		} else {
			if tunnel, err := network.StartQuickTunnel(ctx, opts.Port, opts.EnableTLS); err == nil {
				m.tunnel = tunnel
				m.tunnelURL = tunnel.PublicURL()
				fmt.Fprintf(os.Stderr, "✓ Cloudflare tunnel started: %s\n", m.tunnelURL)
				m.qrURL = m.tunnelURL + "/?token=" + url.QueryEscape(opts.AccessToken)
				m.urls = []string{m.qrURL}
				m.oneTime = ""
			} else {
				return fmt.Errorf("cloudflare tunnel failed: %w", err)
			}
		}
	}

	m.qrASCII = renderQRCodeASCII(m.qrURL, 80, 28)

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
		m.qrASCII = renderQRCodeASCII(m.qrURL, v.Width, v.Height)
	case devicesMsg:
		m.devices = v.devices
	}
	return m, nil
}

func (m model) View() string {
	fg := lipgloss.Color("255")
	muted := lipgloss.Color("245")
	accent := lipgloss.Color("39")
	accentSoft := lipgloss.Color("111")
	errColor := lipgloss.Color("203")

	viewWidth := m.width
	if viewWidth <= 0 {
		viewWidth = 100
	}
	if viewWidth < 48 {
		viewWidth = 48
	}

	primaryURL := m.qrURL
	if primaryURL == "" && len(m.urls) > 0 {
		primaryURL = m.urls[0]
	}
	mode := "LAN"
	if m.tunnelURL != "" {
		mode = "Cloudflare"
	}

	header := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("GHOSTDROP RECEIVER")
	headerSub := lipgloss.NewStyle().Foreground(muted).Render("Live transfer dashboard | press q to quit")

	modeBadgeColor := accent
	if mode == "Cloudflare" {
		modeBadgeColor = lipgloss.Color("214")
	}
	modeBadge := lipgloss.NewStyle().
		Foreground(modeBadgeColor).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(modeBadgeColor).
		Padding(0, 1).
		Render("MODE " + strings.ToUpper(mode))

	statusLine := lipgloss.JoinHorizontal(
		lipgloss.Left,
		modeBadge,
		"  ",
		lipgloss.NewStyle().Foreground(muted).Render("Uptime "+time.Since(m.startedAt).Round(time.Second).String()),
	)

	meta := strings.Builder{}
	meta.WriteString(lipgloss.NewStyle().Foreground(accentSoft).Render("Primary Endpoint") + "\n")
	meta.WriteString(lipgloss.NewStyle().Foreground(fg).Bold(true).Render(primaryURL) + "\n")
	meta.WriteString("\n")
	meta.WriteString(lipgloss.NewStyle().Foreground(muted).Render(fmt.Sprintf("Port: %d", m.extractPort())))

	infoPanel := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(accentSoft).
		Padding(1, 2).
		Render(meta.String())

	qrBudgetHeight := m.height - 16
	if qrBudgetHeight < 18 {
		qrBudgetHeight = 18
	}
	compact := m.height > 0 && m.height < 34
	if compact {
		qrBudgetHeight = 14
	}
	qrText := renderQRCodeASCII(primaryURL, viewWidth-12, qrBudgetHeight)
	qrPanel := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(accent).
		Padding(0, 1).
		Render(
			lipgloss.NewStyle().Foreground(accent).Bold(true).Render("SCAN QR TO OPEN") + "\n" +
				lipgloss.NewStyle().Foreground(fg).Render(qrText),
		)

	devices := strings.Builder{}
	devices.WriteString(lipgloss.NewStyle().Foreground(accent).Bold(true).Render("ACTIVE DEVICES") + "\n")
	if len(m.devices) == 0 {
		devices.WriteString(lipgloss.NewStyle().Foreground(muted).Render("Scanning local network..."))
	} else {
		maxDevices := len(m.devices)
		if compact && maxDevices > 4 {
			maxDevices = 4
		}
		if !compact && maxDevices > 8 {
			maxDevices = 8
		}
		for i := 0; i < maxDevices; i++ {
			d := m.devices[i]
			devices.WriteString(lipgloss.NewStyle().Foreground(fg).Render(fmt.Sprintf("• %-18s %s:%d", d.Name, d.Addr, d.Port)) + "\n")
		}
		if len(m.devices) > maxDevices {
			devices.WriteString(lipgloss.NewStyle().Foreground(muted).Render(fmt.Sprintf("+ %d more", len(m.devices)-maxDevices)))
		}
	}
	devicesPanel := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(accentSoft).
		Padding(1, 2).
		Render(strings.TrimRight(devices.String(), "\n"))

	out := ""
	if compact {
		out = lipgloss.JoinVertical(lipgloss.Left, header, headerSub, statusLine, "", infoPanel, "", qrPanel)
	} else {
		if viewWidth >= 112 {
			left := lipgloss.JoinVertical(lipgloss.Left, infoPanel, "", devicesPanel)
			right := qrPanel
			row := lipgloss.JoinHorizontal(lipgloss.Top, left, "  ", right)
			out = lipgloss.JoinVertical(lipgloss.Left, header, headerSub, statusLine, "", row)
		} else {
			out = lipgloss.JoinVertical(lipgloss.Left, header, headerSub, statusLine, "", infoPanel, "", qrPanel, "", devicesPanel)
		}
	}
	if m.err != nil {
		out += "\n\n" + lipgloss.NewStyle().Foreground(errColor).Bold(true).Render("Error: "+m.err.Error())
	}
	return out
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

func renderQRCodeASCII(content string, terminalWidth, terminalHeight int) string {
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
		maxCols = terminalWidth - 6
		if maxCols < 20 {
			maxCols = 20
		}
	}

	maxRows := 80
	if terminalHeight > 0 {
		maxRows = terminalHeight - 6
		if maxRows < 20 {
			maxRows = 20
		}
	}

	step := 1
	for (len(bm)*2)/step > maxCols || len(bm)/step > maxRows {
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
