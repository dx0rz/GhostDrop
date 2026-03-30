//go:build !wails

package gui

import (
	"errors"

	"github.com/abdalla/GhostDrop/internal/config"
)

func launchWails(_ []string, _ config.Options) error {
	return errors.New("GUI requires Wails build tag: go build -tags wails ./cmd/ghostdrop")
}
