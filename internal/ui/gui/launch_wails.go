//go:build wails

package gui

import (
	"context"
	"os"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/abdalla/GhostDrop/internal/config"
	"github.com/abdalla/GhostDrop/internal/network"
	"github.com/abdalla/GhostDrop/internal/transfer"
)

type DesktopAPI struct {
	ctx    context.Context
	server *transfer.Server
	opts   config.Options
}

func newDesktopAPI(opts config.Options) *DesktopAPI {
	return &DesktopAPI{opts: opts, server: transfer.NewServer(opts)}
}

func (d *DesktopAPI) startup(ctx context.Context) {
	d.ctx = ctx
	go func() {
		_ = d.server.Start(ctx)
	}()
	runtime.EventsEmit(ctx, "ghostdrop:ready")
}

func (d *DesktopAPI) ReceiverURLs() []string {
	urls := make([]string, 0, 4)
	scheme := "http"
	if d.opts.EnableTLS {
		scheme = "https"
	}
	for _, ip := range network.LocalIPv4() {
		urls = append(urls, scheme+"://"+ip+":"+itoa(d.opts.Port))
	}
	if len(urls) == 0 {
		urls = append(urls, scheme+"://localhost:"+itoa(d.opts.Port))
	}
	return urls
}

func (d *DesktopAPI) OneTimeLink() string {
	link, _ := d.server.CreateOneTimeLink(30 * time.Minute)
	return link
}

func (d *DesktopAPI) DiscoverDevices() []network.Device {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	devices, _ := network.Discover(ctx, 1500*time.Millisecond)
	return devices
}

func (d *DesktopAPI) Notify(title, message string) {
	runtime.EventsEmit(d.ctx, "ghostdrop:notify", map[string]string{"title": title, "message": message})
	runtime.MessageDialog(d.ctx, runtime.MessageDialogOptions{Type: runtime.InfoDialog, Title: title, Message: message})
}

func launchWails(_ []string, opts config.Options) error {
	api := newDesktopAPI(opts)
	return wails.Run(&options.App{
		Title:  "GhostDrop",
		Width:  1280,
		Height: 860,
		AssetServer: &assetserver.Options{
			Assets: os.DirFS("frontend/dist"),
		},
		OnStartup: api.startup,
		Bind: []interface{}{
			api,
		},
		Windows: &windows.Options{Theme: windows.Dark},
	})
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := false
	if v < 0 {
		neg = true
		v = -v
	}
	buf := [20]byte{}
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + (v % 10))
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
