// Package sitemanage serves the site-local manage Unix socket (SO_PEERCRED auth).
package sitemanage

import "encoding/json"

// ProtocolVersion is the request "v" field.
const ProtocolVersion = 1

// DefaultSocketPath is the on-host site-manage socket.
// DefaultSocketPath is under the panel RuntimeDirectory (webor/panel), not the
// helper's /run/webor root — the panel user must own the listen path.
const DefaultSocketPath = "/run/webor/panel/site-manage.sock"

// EnvSocket is injected into site units for discoverability.
const EnvSocket = "WEBOR_MANAGE_SOCKET"

// Operations (allowlist).
const (
	OpStatus          = "Status"
	OpSetMaintenance  = "SetMaintenance"
	OpSetEnabled      = "SetEnabled"
	OpAddSubdomain    = "AddSubdomain"
	OpListSubdomains  = "ListSubdomains"
	OpDNSCheck        = "DNSCheck"
	OpSetHTTPS        = "SetHTTPS"
	OpCronEnable      = "CronEnable"
	OpCronDisable     = "CronDisable"
	OpCronStatus      = "CronStatus"
	OpProcessStart    = "ProcessStart"
	OpProcessStop     = "ProcessStop"
	OpProcessRestart  = "ProcessRestart"
	OpProcessStatus   = "ProcessStatus"
	OpSetSecret       = "SetSecret"
	OpTailLogs        = "TailLogs"
)

// Request is one JSON line/object from a site app.
type Request struct {
	V    int             `json:"v"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Response is the reply written back on the same connection.
type Response struct {
	OK     bool           `json:"ok"`
	Error  string         `json:"error,omitempty"`
	Result map[string]any `json:"result,omitempty"`
}

func errResult(msg string) Response {
	return Response{OK: false, Error: msg}
}
