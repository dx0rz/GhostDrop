package network

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
)

const (
	GhostDropService = "_ghostdrop._tcp"
	GhostDropDomain  = "local."
)

type Device struct {
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
	Addr string `json:"addr"`
}

func Publish(ctx context.Context, name string, port int, txt []string) (*zeroconf.Server, error) {
	if strings.TrimSpace(name) == "" {
		name = "GhostDrop"
	}
	return zeroconf.Register(name, GhostDropService, GhostDropDomain, port, txt, nil)
}

func Discover(ctx context.Context, timeout time.Duration) ([]Device, error) {
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, err
	}

	entries := make(chan *zeroconf.ServiceEntry)
	devMap := map[string]Device{}

	var mu sync.Mutex
	collectCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	go func() {
		for e := range entries {
			addr := ""
			if len(e.AddrIPv4) > 0 {
				addr = e.AddrIPv4[0].String()
			} else if len(e.AddrIPv6) > 0 {
				addr = e.AddrIPv6[0].String()
			}
			if addr == "" {
				continue
			}
			key := fmt.Sprintf("%s:%d", addr, e.Port)
			mu.Lock()
			devMap[key] = Device{Name: e.Instance, Host: e.HostName, Port: e.Port, Addr: addr}
			mu.Unlock()
		}
	}()

	if err := resolver.Browse(collectCtx, GhostDropService, GhostDropDomain, entries); err != nil {
		return nil, err
	}
	<-collectCtx.Done()

	mu.Lock()
	out := make([]Device, 0, len(devMap))
	for _, d := range devMap {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Addr < out[j].Addr
		}
		return out[i].Name < out[j].Name
	})

	mu.Unlock()
	return out, nil
}
