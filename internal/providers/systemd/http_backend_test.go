package systemd_test

import (
	"strings"
	"testing"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/providers/systemd"
	"github.com/weborpanel/webor/internal/sites"
)

func TestRenderHTTPBackendUnit(t *testing.T) {
	backend := config.SiteRoute{
		Name:      "api",
		Enabled:   true,
		Path:      "/api",
		WebSocket: true,
		Exec:      "./server",
		Port:      20017,
	}
	site := config.Site{
		Name:   "example.com",
		Type:   config.SiteTypeStatic,
		Limits: config.Limits{MemoryMax: "512M", CPUQuota: "200%"},
		Routes: []config.SiteRoute{backend},
	}
	name, body, err := systemd.RenderHTTPBackendUnit(site, backend)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "webor-backend-") || !strings.Contains(name, "-api.") || !strings.HasSuffix(name, ".service") {
		t.Fatalf("unit name %q", name)
	}
	apiRoot := sites.APIs("example.com", "api")
	for _, want := range []string{
		"Environment=PORT=20017",
		"Environment=WBR_PORT=20017",
		"Environment=HOST=127.0.0.1",
		"Environment=WEBOR_MANAGE_SOCKET=/run/webor/panel/site-manage.sock",
		"User=wbr_example_com",
		"WorkingDirectory=" + apiRoot,
		"RuntimeDirectory=webor/sites/example.com",
		"RuntimeDirectoryPreserve=yes",
		"ReadWritePaths=" + sites.Root("example.com") + " " + sites.SiteRuntime("example.com") + " /run/webor/panel",
		"ExecStart=" + apiRoot + "/server",
		"MemoryMax=512M",
		"CPUQuota=200%",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in\n%s", want, body)
		}
	}
}

func TestRenderHTTPBackendUnitNode(t *testing.T) {
	backend := config.SiteRoute{
		Name:    "api",
		Enabled: true,
		Handler: config.RouteHandlerApp,
		Path:    "/api",
		Exec:    "server.js",
		Port:    20018,
		Runtime: &config.SiteRuntime{
			Kind:    config.RuntimeKindNode,
			Command: "/usr/bin/node",
		},
	}
	site := config.Site{
		Name:   "example.com",
		Type:   config.SiteTypeStatic,
		Routes: []config.SiteRoute{backend},
	}
	_, body, err := systemd.RenderHTTPBackendUnit(site, backend)
	if err != nil {
		t.Fatal(err)
	}
	want := "ExecStart=/usr/bin/node " + sites.APIs("example.com", "api") + "/server.js"
	if !strings.Contains(body, want) {
		t.Fatalf("%s", body)
	}
	if !strings.Contains(body, "Environment=PATH=/usr/bin:") {
		t.Fatalf("%s", body)
	}
}

func TestRenderHTTPBackendUnitEnvFile(t *testing.T) {
	backend := config.SiteRoute{
		Name:    "api",
		Enabled: true,
		Path:    "/api",
		Exec:    "./server",
		Port:    20019,
	}
	site := config.Site{
		Name:    "example.com",
		Type:    config.SiteTypeStatic,
		EnvFile: "/var/lib/webor/secrets/example.com.env",
		Routes:  []config.SiteRoute{backend},
	}
	_, body, err := systemd.RenderHTTPBackendUnit(site, backend)
	if err != nil {
		t.Fatal(err)
	}
	want := "EnvironmentFile=-/var/lib/webor/secrets/example.com.env"
	if !strings.Contains(body, want) {
		t.Fatalf("missing %q in\n%s", want, body)
	}
}
