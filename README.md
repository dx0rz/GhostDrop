# GhostDrop

GhostDrop is a Go file receiver for two devices on the same network. Start it on the device that should receive the file. Open its receiver link on the other device, choose or drop files, and watch the transfer progress. The files are written directly to the receiving device. There is no account or cloud storage in the normal LAN workflow.

## Run it

```sh
go build -o ghostdrop ./cmd/ghostdrop
./ghostdrop --cli --dir ./GhostDropUploads --share-dir ./GhostDropUploads --pin 7391
```

Use your own PIN. By default the receiver listens on all IPv4 interfaces at port 8787. Put both devices on a trusted LAN and use the printed LAN address on the sending device. Use `--host 127.0.0.1` for a test on one machine, or bind to a specific LAN address instead of every interface. A host firewall or router isolation can stop peer devices from connecting. Stop the receiver when you're done.

HTTPS uses a generated self-signed certificate: browsers warn that they cannot verify the receiver's identity. Confirm the address belongs to your receiving machine before proceeding. For a local test, you can use `--tls=false`; this sends file contents and any PIN in clear text. Do not use it on an untrusted network.

## What the receiver can do

- Upload multiple files in chunks, with a queue, progress, pause and retry. Retry from the open page can reuse the existing upload and pick up at the last confirmed chunk. Resume state is in memory and does not survive a receiver restart or a page reload.
- Save a zero-byte file, keep same-named uploads distinct, and calculate SHA-256 on the receiver for independent comparison with the sender's hash.
- Show recent transfers and allow expiring share links. Treat all share links as bearer credentials. Without a PIN or static token, the ordinary LAN link is open to devices that can reach it. A temporary link expires after 30 minutes, but does not close an otherwise unprotected receiver.
- Start a terminal dashboard with `--cli --tui`. The app also has optional zstd, rate limits, mDNS discovery, and web utilities such as quick notes, clipboard, and voice memo. Recording and clipboard features depend on browser support and a secure origin.

## Optional and experimental modes

- Cloudflare Quick Tunnel is separate from LAN mode, must be explicitly requested, and requires cloudflared to be installed by you. GhostDrop never downloads it automatically. Before using a public tunnel, use a freshly generated random token (at least 24 characters, never an account password), a dedicated empty upload/share directory, and no sensitive files. Tunnel mode was not part of the LAN verification.
- The Wails desktop dashboard is a prototype. The terminal and browser receiver are the usable path; the desktop panels are not proof of live transfer. The WebRTC module was not tested as an end-to-end sender/receiver path.

Build from source with Go 1.22 or newer. The browser receiver is embedded; Node is only needed for the experimental desktop frontend (`npm ci && npm run build` in `frontend`).

```sh
go test ./...
go vet ./...
```

MIT license. Built with AI assistance.
