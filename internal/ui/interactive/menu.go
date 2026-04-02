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

const (
	ansiReset = "\033[0m"
	ansiCyan  = "\033[36m"
	ansiBlue  = "\033[94m"
	ansiGray  = "\033[90m"
	ansiBold  = "\033[1m"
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
	fmt.Println("\n" + ansiCyan + "┌────────────────────────────────────────────────────────┐" + ansiReset)
	fmt.Println(ansiCyan + "│                  Runtime Configuration                 │" + ansiReset)
	fmt.Println(ansiCyan + "└────────────────────────────────────────────────────────┘" + ansiReset)
	fmt.Printf("%sHost%s            : %s\n", ansiGray, ansiReset, opts.Host)
	fmt.Printf("%sPort%s            : %d\n", ansiGray, ansiReset, opts.Port)
	fmt.Printf("%sUpload Dir%s      : %s\n", ansiGray, ansiReset, opts.SaveDir)
	fmt.Printf("%sTLS Enabled%s     : %v\n", ansiGray, ansiReset, opts.EnableTLS)
	if strings.TrimSpace(opts.AccessPIN) != "" {
		fmt.Printf("%sReceiver PIN%s    : enabled\n", ansiGray, ansiReset)
	} else {
		fmt.Printf("%sReceiver PIN%s    : disabled\n", ansiGray, ansiReset)
	}
	fmt.Printf("%smDNS Enabled%s    : %v\n", ansiGray, ansiReset, opts.EnableMDNS)
	fmt.Printf("%sP2P Enabled%s     : %v\n", ansiGray, ansiReset, opts.EnableP2P)
	fmt.Printf("%sZstd Enabled%s    : %v\n", ansiGray, ansiReset, opts.EnableZstd)
	fmt.Printf("%sRate Limit MB/s%s : %d\n", ansiGray, ansiReset, opts.RateLimitMB)
	fmt.Println("\n" + ansiBlue + "Tip:" + ansiReset + " ./ghostdrop --cli --host 0.0.0.0 --port 9000 --limit-mbps 50")
	waitEnter(reader)
}

func displayHelp(reader *bufio.Reader) {
	fmt.Println("\n" + ansiCyan + "┌────────────────────────────────────────────────────────┐" + ansiReset)
	fmt.Println(ansiCyan + "│                      GhostDrop Help                    │" + ansiReset)
	fmt.Println(ansiCyan + "└────────────────────────────────────────────────────────┘" + ansiReset)
	fmt.Println("  1  Start server on LAN")
	fmt.Println("  2  Start TUI mode with QR")
	fmt.Println("  3  Start server + Cloudflare tunnel")
	fmt.Println("  4  Start TUI + Cloudflare tunnel")
	fmt.Println("  5  Show current settings")
	fmt.Println("  6  Show this help")
	fmt.Println("  q  Exit")
	fmt.Println("\n" + ansiBlue + "Common flags:" + ansiReset)
	fmt.Println("  --host, --port, --tls, --pin, --limit-mbps, --cloudflare, --tui")
	waitEnter(reader)
}

func renderMenu() {
	fmt.Print("\033[2J\033[H")
	fmt.Println(ansiCyan + "┏━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━┓" + ansiReset)
	fmt.Println(ansiCyan + "┃                      GHOSTDROP                       ┃" + ansiReset)
	fmt.Println(ansiCyan + "┗━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━┛" + ansiReset)
	fmt.Println(ansiGray + "Fast transfer menu" + ansiReset)
	fmt.Println()
	fmt.Println(ansiBold + "  [1]" + ansiReset + " Server Mode")
	fmt.Println("      Run local transfer server")
	fmt.Println(ansiBold + "  [2]" + ansiReset + " TUI Mode")
	fmt.Println("      Run terminal dashboard with QR")
	fmt.Println(ansiBold + "  [3]" + ansiReset + " Server + Cloudflare")
	fmt.Println("      Run server and generate public link")
	fmt.Println(ansiBold + "  [4]" + ansiReset + " TUI + Cloudflare")
	fmt.Println("      Run dashboard and generate public link")
	fmt.Println(ansiBold + "  [5]" + ansiReset + " Configure Settings")
	fmt.Println("      Show current runtime settings")
	fmt.Println(ansiBold + "  [6]" + ansiReset + " Help")
	fmt.Println("      Show quick help")
	fmt.Println(ansiBold + "  [q]" + ansiReset + " Exit")
	fmt.Println()
}
func waitEnter(reader *bufio.Reader) {
	fmt.Print("\nPress Enter to return... ")
	_, _ = reader.ReadString('\n')
}
