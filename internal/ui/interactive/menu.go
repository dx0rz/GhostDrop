package interactive

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/ui/cli"
	"github.com/abdalla/GhostDrop/internal/ui/tui"
)

// Start launches a simple interactive menu and executes the selected option.
func Start(opts config.Options) error {
	reader := bufio.NewReader(os.Stdin)

	for {
		renderMenu()
		fmt.Print("Choose option [1-6] or q: ")

		input, err := reader.ReadString('\n')
		if err != nil {
			return err
		}

		choice := strings.TrimSpace(strings.ToLower(input))
		switch choice {
		case "1":
			if err := runServerMode(opts); err != nil {
				fmt.Printf("\nError: %v\n", err)
				waitEnter(reader)
			}
		case "2":
			if err := runTUIMode(opts); err != nil {
				fmt.Printf("\nError: %v\n", err)
				waitEnter(reader)
			}
		case "3":
			if err := runServerWithCloudflare(opts); err != nil {
				fmt.Printf("\nCloudflare error: %v\n", err)
				waitEnter(reader)
			}
		case "4":
			if err := runTUIWithCloudflare(opts); err != nil {
				fmt.Printf("\nCloudflare error: %v\n", err)
				waitEnter(reader)
			}
		case "5":
			runConfiguration(opts, reader)
		case "6":
			displayHelp(reader)
		case "q", "quit", "exit", "0":
			return nil
		default:
			fmt.Println("\nInvalid option. Please choose 1-6 or q.")
			waitEnter(reader)
		}
	}
}

// Action handlers
func runServerMode(opts config.Options) error {
	return cli.ExecuteServer(opts)
}

func runTUIMode(opts config.Options) error {
	return tui.Run(opts)
}

func runServerWithCloudflare(opts config.Options) error {
	opts.EnableCloudflare = true
	return cli.ExecuteServer(opts)
}

func runTUIWithCloudflare(opts config.Options) error {
	opts.EnableCloudflare = true
	return tui.Run(opts)
}

func runConfiguration(opts config.Options, reader *bufio.Reader) {
	fmt.Println("\n" + strings.Repeat("=", 58))
	fmt.Println("GhostDrop Configuration")
	fmt.Println(strings.Repeat("=", 58))
	fmt.Printf("Host            : %s\n", opts.Host)
	fmt.Printf("Port            : %d\n", opts.Port)
	fmt.Printf("Upload Dir      : %s\n", opts.SaveDir)
	fmt.Printf("TLS Enabled     : %v\n", opts.EnableTLS)
	fmt.Printf("mDNS Enabled    : %v\n", opts.EnableMDNS)
	fmt.Printf("P2P Enabled     : %v\n", opts.EnableP2P)
	fmt.Printf("Zstd Enabled    : %v\n", opts.EnableZstd)
	fmt.Printf("Rate Limit MB/s : %d\n", opts.RateLimitMB)
	fmt.Println("\nTip: use flags to change values, e.g.")
	fmt.Println("./ghostdrop --cli --host 0.0.0.0 --port 9000 --limit-mbps 50")
	waitEnter(reader)
}

func displayHelp(reader *bufio.Reader) {
	fmt.Println("\n" + strings.Repeat("=", 70))
	fmt.Println("GhostDrop Help")
	fmt.Println(strings.Repeat("=", 70))
	fmt.Println("1 -> Start server on LAN")
	fmt.Println("2 -> Start TUI mode with QR")
	fmt.Println("3 -> Start server + Cloudflare tunnel")
	fmt.Println("4 -> Start TUI + Cloudflare tunnel")
	fmt.Println("5 -> Show current settings")
	fmt.Println("6 -> Show this help")
	fmt.Println("q -> Exit")
	fmt.Println("\nCommon flags:")
	fmt.Println("--host, --port, --tls, --limit-mbps, --cloudflare, --tui")
	waitEnter(reader)
}

func renderMenu() {
	cyan := "\033[36m"
	gray := "\033[90m"
	reset := "\033[0m"

	fmt.Println(cyan + "╔══════════════════════════════════════════════════════╗" + reset)
	fmt.Println(cyan + "║                      GHOSTDROP                       ║" + reset)
	fmt.Println(cyan + "╚══════════════════════════════════════════════════════╝" + reset)
	fmt.Println(gray + "Simple File Transfer Menu" + reset)
	fmt.Println()
	fmt.Println("[1] Server Mode")
	fmt.Println("    Run local transfer server")
	fmt.Println("[2] TUI Mode")
	fmt.Println("    Run terminal UI with QR code")
	fmt.Println("[3] Server + Cloudflare")
	fmt.Println("    Run server and generate public link")
	fmt.Println("[4] TUI + Cloudflare")
	fmt.Println("    Run TUI and generate public link")
	fmt.Println("[5] Configure Settings")
	fmt.Println("    Show current runtime settings")
	fmt.Println("[6] Help")
	fmt.Println("    Show quick help")
	fmt.Println("[q] Exit")
	fmt.Println()
}
func waitEnter(reader *bufio.Reader) {
	fmt.Print("\nPress Enter to return... ")
	_, _ = reader.ReadString('\n')
}
