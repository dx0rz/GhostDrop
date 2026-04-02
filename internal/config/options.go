package config

import (
	"os"
	"path/filepath"
)

type Options struct {
	Host              string
	Port              int
	SaveDir           string
	ShareDir          string
	AccessToken       string
	AccessPIN         string
	EnableTLS         bool
	EnableMDNS        bool
	EnableP2P         bool
	EnableZstd        bool
	RateLimitMB       int
	EnableCloudflare  bool
}

func DefaultOptions() Options {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}

	return Options{
		Host:        "0.0.0.0",
		Port:        8787,
		SaveDir:     filepath.Join(home, "GhostDropUploads"),
		ShareDir:    filepath.Join(home, "GhostDropUploads"),
		EnableTLS:   true,
		EnableMDNS:  true,
		EnableP2P:   true,
		EnableZstd:  true,
		RateLimitMB: 0,
	}
}
