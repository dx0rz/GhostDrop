package gui

import "github.com/abdalla/GhostDrop/internal/config"

func Launch(args []string, opts config.Options) error {
	return launchWails(args, opts)
}
