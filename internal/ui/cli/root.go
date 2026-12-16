package cli

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/network"
	"github.com/abdalla/GhostDrop/internal/transfer"
	"github.com/abdalla/GhostDrop/internal/ui/tui"
)

func Execute(args []string, base config.Options) error {
	opts := base
	var asTUI bool

	root := &cobra.Command{
		Use:   "ghostdrop",
		Short: "GhostDrop high-performance LAN file transfer",
		RunE: func(_ *cobra.Command, _ []string) error {
			if asTUI {
				return runTUI(opts)
			}
			return runServer(opts)
		},
	}

	root.Flags().StringVar(&opts.Host, "host", opts.Host, "bind host")
	root.Flags().IntVar(&opts.Port, "port", opts.Port, "bind port")
	root.Flags().StringVar(&opts.SaveDir, "dir", opts.SaveDir, "upload directory")
	root.Flags().StringVar(&opts.ShareDir, "share-dir", opts.ShareDir, "shared folder path for virtual drive")
	root.Flags().StringVar(&opts.AccessToken, "token", "", "static access token")
	root.Flags().StringVar(&opts.AccessPIN, "pin", "", "optional receiver PIN required for API access")
	root.Flags().BoolVar(&opts.EnableTLS, "tls", true, "enable HTTPS with self-signed cert")
	root.Flags().BoolVar(&opts.EnableMDNS, "mdns", true, "enable mDNS discovery")
	root.Flags().BoolVar(&opts.EnableP2P, "p2p", true, "enable WebRTC P2P module")
	root.Flags().BoolVar(&opts.EnableZstd, "zstd", true, "allow zstd compressed transfers")
	root.Flags().IntVar(&opts.RateLimitMB, "limit-mbps", 0, "transfer speed cap in MB/s, 0 means unlimited")
	root.Flags().BoolVar(&opts.EnableCloudflare, "cloudflare", false, "use Cloudflare Quick Tunnel to expose link publicly")
	root.Flags().BoolVar(&asTUI, "tui", false, "run cinematic TUI mode")

	root.SetArgs(args)
	return root.Execute()
}

func runServer(opts config.Options) error {
	srv := transfer.NewServer(opts)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	oneTime, _ := srv.CreateOneTimeLink(30 * time.Minute)

	// Start Cloudflare tunnel if enabled
	var tunnel *network.CloudflareTunnel
	if opts.EnableCloudflare {
		if len(strings.TrimSpace(opts.AccessToken)) < 24 {
			return fmt.Errorf("public tunnel requires a random --token of at least 24 characters; do not reuse a password")
		}
		if !network.IsCloudflareAvailable() {
			return fmt.Errorf("cloudflare mode requested but cloudflared is not available\n%s", network.InstallCloudflarePrompt())
		} else {
			if t, err := network.StartQuickTunnel(ctx, opts.Port, opts.EnableTLS); err == nil {
				tunnel = t
				fmt.Printf("✓ Cloudflare tunnel started: %s\n\n", tunnel.PublicURL())
				defer tunnel.Stop()
			} else {
				return fmt.Errorf("cloudflare tunnel failed: %w", err)
			}
		}
	}

	printEndpoints(opts, oneTime, tunnel)

	err := srv.Start(ctx)
	if err == nil || err.Error() == "http: Server closed" {
		return nil
	}
	return err
}

func runTUI(opts config.Options) error {
	return tui.Run(opts)
}

// ExecuteServer runs the file transfer server directly
// Used by interactive menu
func ExecuteServer(opts config.Options) error {
	return runServer(opts)
}

func printEndpoints(opts config.Options, oneTime string, tunnel *network.CloudflareTunnel) {
	scheme := "http"
	if opts.EnableTLS {
		scheme = "https"
	}

	fmt.Println("\n" + strings.Repeat("═", 68))
	fmt.Println("  GHOSTDROP :: RECEIVER ONLINE")
	fmt.Println(strings.Repeat("═", 68))

	if tunnel != nil && tunnel.PublicURL() != "" {
		fmt.Println("\n  Public URL (Cloudflare Tunnel)")
		fmt.Printf("    - %s/?token=%s\n", tunnel.PublicURL(), url.QueryEscape(opts.AccessToken))
	} else {
		fmt.Println("\n  Local Network URLs")
		ips := []string{opts.Host}
		if opts.Host == "" || opts.Host == "0.0.0.0" || opts.Host == "::" {
			ips = network.LocalIPv4()
		}
		if len(ips) == 0 {
			fmt.Printf("    - %s://localhost:%d\n", scheme, opts.Port)
		} else {
			for _, ip := range ips {
				line := fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(ip, strconv.Itoa(opts.Port)))
				if opts.AccessToken != "" {
					line += "/?token=" + url.QueryEscape(opts.AccessToken)
				}
				fmt.Printf("    - %s\n", line)
			}
		}
	}

	if oneTime != "" && (tunnel == nil || tunnel.PublicURL() == "") {
		fmt.Println("\n  Temporary link (30 minutes; can be revoked)")
		if endpoint, err := url.Parse(oneTime); err == nil && (opts.Host == "0.0.0.0" || opts.Host == "") {
			if ips := network.LocalIPv4(); len(ips) > 0 {
				endpoint.Host = net.JoinHostPort(ips[0], strconv.Itoa(opts.Port))
				oneTime = endpoint.String()
			}
		}
		fmt.Printf("    - %s\n", oneTime)
	}

	if strings.TrimSpace(opts.AccessPIN) != "" {
		fmt.Println("\n  Security")
		fmt.Println("    - PIN gate enabled")
	}

	fmt.Println("\n" + strings.Repeat("═", 68))
	fmt.Println("  Press Ctrl+C to stop")
}
