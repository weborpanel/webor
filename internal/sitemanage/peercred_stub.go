//go:build !linux

package sitemanage

import (
	"fmt"
	"net"
)

// PeerCred is the connecting process identity from SO_PEERCRED.
type PeerCred struct {
	PID int32
	UID uint32
	GID uint32
}

// PeerCredFromConn is only available on Linux.
func PeerCredFromConn(conn net.Conn) (PeerCred, error) {
	return PeerCred{}, fmt.Errorf("SO_PEERCRED is only available on Linux")
}
