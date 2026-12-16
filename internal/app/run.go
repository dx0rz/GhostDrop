package app

import (
	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/ui/cli"
	"github.com/abdalla/GhostDrop/internal/ui/gui"
	"github.com/abdalla/GhostDrop/internal/ui/interactive"
)

func Run(args []string) error {
	base := config.DefaultOptions()

	if len(args) == 0 {
		return interactive.Start(base)
	}

	if hasFlag(args, "--cli") {
		return cli.Execute(stripFlag(args, "--cli"), base)
	}

	if hasFlag(args, "--gui") {
		return gui.Launch(stripFlag(args, "--gui"), base)
	}

	return cli.Execute(args, base)
}

func hasFlag(args []string, flag string) bool {
	for _, arg := range args {
		if arg == flag {
			return true
		}
	}
	return false
}

func stripFlag(args []string, flag string) []string {
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == flag {
			continue
		}
		filtered = append(filtered, arg)
	}
	return filtered
}
