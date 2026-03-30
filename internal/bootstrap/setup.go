package bootstrap

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/network"
)

// Prepare ensures required runtime dependencies exist before app execution.
// It is safe to call on every startup.
func Prepare(opts config.Options) {
	ensureDir(opts.SaveDir)
	ensureDir(opts.ShareDir)

	if ok, msg := network.EnsureCloudflaredInstalled(); !ok {
		fmt.Fprintln(os.Stderr, "[bootstrap] " + msg)
	}
}

func ensureDir(dir string) {
	if dir == "" {
		return
	}
	_ = os.MkdirAll(filepath.Clean(dir), 0o755)
}
