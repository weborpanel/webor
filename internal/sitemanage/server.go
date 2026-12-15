package sitemanage

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CredChecker verifies the calling peer.
type CredChecker func(conn net.Conn) (PeerCred, error)

// SiteResolver maps a uid to a site domain + Linux username.
type SiteResolver func(uid uint32) (domain, username string, err error)

// OpHandler handles one allowlisted op for an authenticated site.
type OpHandler func(domain, username string, req Request) Response

// Server serves site-manage JSON over a Unix socket.
type Server struct {
	SocketPath string
	CheckCred  CredChecker
	Resolve    SiteResolver
	Handle     OpHandler

	mu     sync.Mutex
	ln     net.Listener
	closed bool
}

// ListenAndServe binds the socket and serves until Close.
// Socket mode is 0666 so site users can connect; auth is peercred.
func (s *Server) ListenAndServe() error {
	if s == nil {
		return fmt.Errorf("nil server")
	}
	path := strings.TrimSpace(s.SocketPath)
	if path == "" {
		path = DefaultSocketPath
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o775); err != nil {
		return fmt.Errorf("socket dir: %w", err)
	}
	// Helper may create /run/webor as 0750; panel (group webor) must create the sock,
	// and site users need other+x to traverse to it.
	_ = os.Chmod(dir, 0o775)
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o666); err != nil {
		_ = ln.Close()
		return err
	}
	s.mu.Lock()
	s.ln = ln
	s.closed = false
	s.mu.Unlock()

	log.Printf("site-manage listening on %s", path)
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			return err
		}
		go s.handleConn(conn)
	}
}

// Close stops the listener.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.ln == nil {
		return nil
	}
	err := s.ln.Close()
	s.ln = nil
	return err
}

func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()
	check := s.CheckCred
	if check == nil {
		check = PeerCredFromConn
	}
	cred, err := check(conn)
	if err != nil {
		writeResp(conn, errResult("peercred: "+err.Error()))
		return
	}
	if s.Resolve == nil {
		writeResp(conn, errResult("site resolver not configured"))
		return
	}
	domain, username, err := s.Resolve(cred.UID)
	if err != nil {
		writeResp(conn, errResult(err.Error()))
		return
	}
	dec := json.NewDecoder(conn)
	var req Request
	if err := dec.Decode(&req); err != nil {
		writeResp(conn, errResult("invalid request: "+err.Error()))
		return
	}
	if req.V != 0 && req.V != ProtocolVersion {
		writeResp(conn, errResult(fmt.Sprintf("unsupported protocol version %d", req.V)))
		return
	}
	if req.V == 0 {
		req.V = ProtocolVersion
	}
	if strings.TrimSpace(req.Op) == "" {
		writeResp(conn, errResult("op is required"))
		return
	}
	if s.Handle == nil {
		writeResp(conn, errResult("handler not configured"))
		return
	}
	writeResp(conn, s.Handle(domain, username, req))
}

func writeResp(conn net.Conn, resp Response) {
	_ = json.NewEncoder(conn).Encode(resp)
}
