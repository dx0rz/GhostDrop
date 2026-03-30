# GhostDrop

GhostDrop is a high-performance LAN/P2P file transfer tool built with Go.
It supports CLI, TUI, and GUI workflows, resumable uploads, QR sharing, and optional public sharing with Cloudflare Tunnel.

## Why GhostDrop?

GhostDrop is designed to feel fast, secure, and practical for real daily use:

- Send large files over local network with resume support.
- Share quickly with QR code.
- Keep transfer experience smooth on desktop and mobile.
- Optionally expose your receiver link to the internet with Cloudflare Quick Tunnel.

## Core Features

- High-performance transfer server (Go).
- Resumable uploads with chunked transfer support.
- Session-based access tokens (with revoke/expiry flow).
- SHA-256 verification on receiver side.
- Optional zstd compression.
- Optional transfer speed limiter.
- mDNS LAN device discovery.
- WebRTC module support (P2P mode).
- Clipboard sync via WebSocket.
- Plain-text quick notes.
- Voice memo upload from web receiver.
- Dark, responsive receiver web UI.
- Cinematic TUI with QR code and live device map.
- Optional Cloudflare public tunnel for non-LAN sharing.

## What Was Added/Improved In This Version

- New interactive startup menu (single easy command).
- Professional terminal branding and menu-driven command selection.
- Improved mobile compatibility for receiver web page.
- Enhanced dark "Ghost" visual identity.
- Voice recording flow stabilization and better recorder state UX.
- Cloudflare Quick Tunnel integration for public links.
- Bootstrap step at startup to prepare runtime requirements.
- Better CLI output presentation for local/public endpoints.
- CI/release flow improvements and stronger smoke testing.

## Project Structure

```text
GhostDrop/
├─ cmd/ghostdrop/            # Main entrypoint
├─ internal/
│  ├─ app/                   # App mode launcher
│  ├─ bootstrap/             # Startup dependency preparation
│  ├─ config/                # Runtime options
│  ├─ network/               # mDNS + Cloudflare tunnel helpers
│  ├─ transfer/              # HTTP transfer server + web assets
│  ├─ ui/
│  │  ├─ cli/                # CLI commands and server mode
│  │  ├─ tui/                # Terminal UI mode
│  │  └─ gui/                # Wails GUI mode
│  └─ tests/                 # Smoke and integration tests
├─ frontend/                 # Frontend source (Vite/React)
└─ dist/                     # Built binaries
```

## Requirements

- Go 1.24+
- Node.js 20+ (for frontend build)
- npm 9+
- Optional: cloudflared (for public tunnel mode)

## Quick Start (Recommended)

```bash
go mod tidy
go build -o ghostdrop ./cmd/ghostdrop
./ghostdrop
```

This opens the interactive menu with all available modes.
You can select actions by number directly.

## Run Modes

### 1) Interactive Menu

```bash
./ghostdrop
```

### 2) CLI Server Mode

```bash
./ghostdrop --cli --tls=false --host 0.0.0.0 --port 8787
```

### 3) TUI Mode (QR + device map)

```bash
./ghostdrop --cli --tui --tls=false --host 0.0.0.0 --port 8787
```

### 4) Public Sharing (Cloudflare)

```bash
./ghostdrop --cli --cloudflare --tls=false --host 0.0.0.0 --port 8787
```

### 5) TUI + Public Sharing

```bash
./ghostdrop --cli --tui --cloudflare --tls=false --host 0.0.0.0 --port 8787
```

## Web Receiver

Open the receiver link shown in terminal output on another device.

Typical examples:

- `http://<your-lan-ip>:8787`
- `http://<your-lan-ip>:8787/?token=<session-token>`

Receiver supports:

- Drag & drop file uploads.
- Quick note save.
- Voice memo upload.
- Speed limiter control.
- Clipboard sync events.

## Build Frontend

```bash
cd frontend
npm ci
npm run build
```

## Build Production Binaries

```bash
# CLI
go build -o dist/GhostDrop-CLI-linux-amd64 ./cmd/ghostdrop

# GUI (requires Wails environment and frontend build)
go build -tags wails -o dist/GhostDrop-GUI-linux-amd64 ./cmd/ghostdrop
```

## Testing

```bash
go test ./...
```

## Security and Reliability Notes

- Session token lifecycle includes creation, validation, and explicit revoke.
- Upload integrity is validated with SHA-256.
- Resumable uploads reduce restart risk on unstable networks.
- Optional bandwidth limiting helps prevent network saturation.

## Roadmap Ideas

- Native installers for more operating systems.
- Richer transfer history UI.
- Encrypted note mode as optional toggle.
- More advanced authentication profiles.

## Contributing

Contributions, issues, and suggestions are welcome.
If you plan major changes, open an issue first to discuss scope and design.

## License

This project is licensed under the terms in the LICENSE file.

---

### AI Attribution

This project documentation and part of engineering workflow were prepared with AI assistance.

Signed:
GitHub Copilot (GPT-5.3-Codex)
