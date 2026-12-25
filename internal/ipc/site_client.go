package ipc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
)

// SiteClient runs privileged site filesystem ops over the helper Unix socket.
type SiteClient struct {
	Socket string
}

func (c *SiteClient) socket() string {
	if c != nil && c.Socket != "" {
		return c.Socket
	}
	return DefaultSocketPath
}

func (c *SiteClient) call(op string, args any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	resp, err := Call(c.socket(), Request{ID: "panel", Operation: op, Args: raw})
	if err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("%s", resp.Error)
	}
	return nil
}

// CreateSiteUser creates the per-site Linux user via the helper.
func (c *SiteClient) CreateSiteUser(domain string) error {
	return c.call(OpCreateSiteUser, CreateSiteUserArgs{Domain: domain})
}

// EnsureProxyTenant creates Caddy log dirs for a proxy-only hostname (no Linux user).
func (c *SiteClient) EnsureProxyTenant(domain string) error {
	return c.call(OpEnsureProxyTenant, CreateSiteUserArgs{Domain: domain})
}

// WritePublicFile writes under public/ via the helper.
// Content is base64-encoded so binary uploads (zips, images) survive JSON IPC.
func (c *SiteClient) WritePublicFile(domain, relPath string, data []byte) error {
	return c.WriteTreeFile(domain, "", relPath, data)
}

// WriteTreeFile writes under an allowlisted site tree via the helper.
func (c *SiteClient) WriteTreeFile(domain, tree, relPath string, data []byte) error {
	return c.call(OpWritePublicFile, WritePublicFileArgs{
		Domain:        domain,
		Tree:          tree,
		Path:          relPath,
		ContentBase64: base64.StdEncoding.EncodeToString(data),
	})
}

// ReloadCaddy asks the helper to apply a Caddy JSON config.
func (c *SiteClient) ReloadCaddy(ctx context.Context, configPath string) error {
	_ = ctx
	return c.call(OpReloadCaddy, ReloadCaddyArgs{ConfigPath: configPath})
}
