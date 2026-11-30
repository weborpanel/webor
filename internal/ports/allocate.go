// Package ports allocates loopback TCP ports for site app routes.
package ports

import (
	"fmt"
	"net"
	"strconv"

	"github.com/weborpanel/webor/internal/config"
)

// UsedPorts returns the set of app-route ports currently claimed in cfg.
// Values are "site/routeName" labels.
func UsedPorts(cfg *config.Config) map[int]string {
	out := map[int]string{}
	if cfg == nil {
		return out
	}
	for _, s := range cfg.Sites {
		for _, r := range s.AppRoutes() {
			if r.Port == 0 {
				continue
			}
			out[r.Port] = s.Name + "/" + r.Name
		}
	}
	return out
}

// IsFreeOnLoopback reports whether 127.0.0.1:port can be bound.
func IsFreeOnLoopback(port int) bool {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// Allocate picks the next free port in [BackendPortMin, BackendPortMax].
func Allocate(cfg *config.Config) (int, error) {
	used := UsedPorts(cfg)
	for p := config.BackendPortMin; p <= config.BackendPortMax; p++ {
		if _, taken := used[p]; taken {
			continue
		}
		if !IsFreeOnLoopback(p) {
			continue
		}
		return p, nil
	}
	return 0, fmt.Errorf("no free backend port in %d-%d", config.BackendPortMin, config.BackendPortMax)
}
