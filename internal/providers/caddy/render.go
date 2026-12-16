package caddy

import (
	"encoding/json"
	"fmt"
	"html"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/logging"
	"github.com/weborpanel/webor/internal/sites"
)

// RenderOptions controls how config.yaml is turned into Caddy JSON.
type RenderOptions struct {
	// HTTPListen is the bind address for the shared HTTP server (lab default ":8080").
	HTTPListen string
	// AdminListen defaults to 127.0.0.1:2019.
	AdminListen string
	// DisableHTTPS turns off automatic HTTPS (lab / no DNS).
	DisableHTTPS bool
	// PanelUpstream is the dial address for panel.domain (e.g. 127.0.0.1:21215).
	// When empty, PanelDial(cfg.Panel.Port) is used if panel.domain is set.
	PanelUpstream string
}

// PanelDial builds a loopback dial target for the panel reverse proxy.
func PanelDial(panelListen string, port int) (string, error) {
	listen := strings.TrimSpace(panelListen)
	if listen != "" {
		if _, p, err := net.SplitHostPort(listen); err == nil && p != "" {
			return net.JoinHostPort("127.0.0.1", p), nil
		}
		if strings.HasPrefix(listen, ":") {
			return "127.0.0.1" + listen, nil
		}
	}
	if port > 0 && port <= 65535 {
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil
	}
	return "", fmt.Errorf("panel upstream port unknown")
}

// Render builds a Caddy JSON config for static and app sites in cfg.
// Container sites are skipped until a later milestone.
// When panel.domain is set, a reverse_proxy route for the panel is prepended.
func Render(cfg *config.Config, opt RenderOptions) ([]byte, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	listen := opt.HTTPListen
	if listen == "" {
		listen = ":8080"
	}
	admin := opt.AdminListen
	if admin == "" {
		admin = "127.0.0.1:2019"
	}

	var routes []map[string]any
	var errorRoutes []map[string]any
	loggerNames := map[string]string{}
	accessLoggers := map[string]any{}

	if domain := strings.TrimSpace(cfg.Panel.Domain); domain != "" {
		upstream := strings.TrimSpace(opt.PanelUpstream)
		if upstream == "" {
			var err error
			upstream, err = PanelDial("", cfg.Panel.Port)
			if err != nil {
				return nil, fmt.Errorf("panel.domain set but %w", err)
			}
		}
		routes = append(routes, map[string]any{
			"match":  []map[string]any{{"host": []string{domain}}},
			"handle": []map[string]any{reverseProxyHandler(upstream, true)},
		})
	}
	for _, site := range cfg.Sites {
		hosts := append([]string{site.Name}, site.Aliases...)
		hasStatic := false
		hasProxy := false
		if site.Type == config.SiteTypeStatic || site.Type == config.SiteTypeApp {
			loggerID := accessLoggerID(site.Name)
			accessPath := logging.SiteCurrentPath(site.Name, logging.StreamAccess)
			accessLoggers[loggerID] = map[string]any{
				"writer": map[string]any{
					"output":   "file",
					"filename": accessPath,
					// Webor rotates via wbr logs rotate (copytruncate); Caddy's
					// own rolling would fight that and hold FDs across renames.
					"roll": false,
				},
				"encoder": map[string]any{"format": "json"},
				"include": []string{"http.log.access." + loggerID},
			}
			for _, h := range hosts {
				loggerNames[h] = loggerID
			}
		}
		if site.Maintenance || site.Disabled {
			routes = append(routes, maintenanceRoute(hosts, site))
			continue
		}
		switch site.Type {
		case config.SiteTypeStatic:
			config.NormalizeSiteRoutes(&site)
			// Specificity: longer prefixes before "/". App routes with ports first, then static.
			type routeSpec struct {
				r     config.SiteRoute
				prefs []string
				whole bool
			}
			var specs []routeSpec
			appOwnsHost := false
			for i := range site.Routes {
				r := site.Routes[i]
				if !r.Enabled {
					continue
				}
				config.NormalizeRoute(&r)
				prefs := r.RoutePathPrefixes()
				whole := false
				for _, p := range prefs {
					if p == "/" {
						whole = true
						break
					}
				}
				if r.Handler == config.RouteHandlerApp && whole {
					appOwnsHost = true
				}
				specs = append(specs, routeSpec{r: r, prefs: prefs, whole: whole})
			}
			sort.SliceStable(specs, func(i, j int) bool {
				li, lj := longestPrefixLen(specs[i].prefs), longestPrefixLen(specs[j].prefs)
				if li != lj {
					return li > lj
				}
				// Apps before static at same specificity so /api wins ordering clarity.
				if specs[i].r.Handler != specs[j].r.Handler {
					return specs[i].r.Handler == config.RouteHandlerApp
				}
				return false
			})
			for _, sp := range specs {
				r := sp.r
				match := map[string]any{"host": hosts}
				if !sp.whole {
					match["path"] = config.CaddyPathMatchers(sp.prefs)
				}
				var handle []map[string]any
				switch r.Handler {
				case config.RouteHandlerApp:
					if r.Port <= 0 {
						continue
					}
					hasProxy = true
					proxy := reverseProxyHandler(fmt.Sprintf("127.0.0.1:%d", r.Port), r.WebSocket)
					if r.StripPrefix && !sp.whole {
						handle = append(handle, map[string]any{
							"handler": "subroute",
							"routes": []map[string]any{{
								"handle": []map[string]any{
									{"handler": "rewrite", "strip_path_prefix": r.Path},
									proxy,
								},
							}},
						})
					} else {
						handle = append(handle, proxy)
					}
				case config.RouteHandlerStatic:
					if appOwnsHost && sp.whole {
						continue
					}
					hasStatic = true
					dir := strings.TrimSpace(r.Dir)
					if dir == "" {
						dir = "public"
					}
					fsRoot := filepath.Join(sites.Root(site.Name), dir)
					if r.SpaFallback {
						// Caddyfile "try_files {path} /index.html" adapts to a file
						// matcher + rewrite, not an http.handlers.try_files module.
						handle = append(handle, map[string]any{
							"handler": "subroute",
							"routes": []map[string]any{
								{
									"match": []map[string]any{{
										"file": map[string]any{
											"root":      fsRoot,
											"try_files": []string{"{http.request.uri.path}", "/index.html"},
										},
									}},
									"handle": []map[string]any{
										{"handler": "rewrite", "uri": "{http.matchers.file.relative}"},
									},
								},
								{
									"handle": []map[string]any{
										{"handler": "file_server", "root": fsRoot},
									},
								},
							},
						})
					} else {
						handle = append(handle, map[string]any{
							"handler": "file_server",
							"root":    fsRoot,
						})
					}
				default:
					continue
				}
				routes = append(routes, map[string]any{
					"match":  []map[string]any{match},
					"handle": handle,
				})
			}
		case config.SiteTypeApp:
			hasProxy = true
			dial := "unix/" + sites.AppSocket(site.Name)
			routes = append(routes, map[string]any{
				"match": []map[string]any{{"host": hosts}},
				"handle": []map[string]any{
					{
						"handler": "reverse_proxy",
						"upstreams": []map[string]any{
							{"dial": dial},
						},
					},
				},
			})
		default:
			// container / unknown: skip
		}
		errorRoutes = append(errorRoutes, siteErrorRoutes(hosts, sites.Errors(site.Name), hasStatic, hasProxy)...)
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("no panel domain or static/app sites to render")
	}

	server := map[string]any{
		"listen": []string{listen},
		"routes": routes,
	}
	if len(errorRoutes) > 0 {
		server["errors"] = map[string]any{"routes": errorRoutes}
	}
	if opt.DisableHTTPS {
		server["automatic_https"] = map[string]any{"disable": true}
	}
	if len(loggerNames) > 0 {
		server["logs"] = map[string]any{
			"default_logger_name": "discard_access",
			"logger_names":        loggerNames,
		}
		accessLoggers["discard_access"] = map[string]any{
			"writer":  map[string]any{"output": "discard"},
			"include": []string{"http.log.access.discard_access"},
		}
	}

	doc := map[string]any{
		"admin": map[string]any{"listen": admin},
		"apps": map[string]any{
			"http": map[string]any{
				"servers": map[string]any{
					"srv0": server,
				},
			},
		},
	}
	if len(accessLoggers) > 0 {
		doc["logging"] = map[string]any{
			"logs": accessLoggers,
		}
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func accessLoggerID(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	d = strings.ReplaceAll(d, ".", "_")
	d = strings.ReplaceAll(d, "-", "_")
	var b strings.Builder
	for _, r := range d {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "site"
	}
	return "site_" + out
}

// unavailableHTML is the built-in 503 page. Maintenance and disable use different copy.
func unavailableHTML(title, message string) string {
	return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + html.EscapeString(title) + `</title>
<style>
  body {
    margin: 0;
    min-height: 100vh;
    display: grid;
    place-items: center;
    background: #0f1419;
    color: #e7eef3;
    font-family: system-ui, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
  }
  main { max-width: 28rem; padding: 2rem; }
  h1 { margin: 0 0 0.5rem; font-size: 1.25rem; font-weight: 600; }
  p { margin: 0; line-height: 1.5; color: #b7c4ce; white-space: pre-wrap; }
</style>
</head>
<body>
<main>
  <h1>` + html.EscapeString(title) + `</h1>
  <p>` + html.EscapeString(message) + `</p>
</main>
</body>
</html>
`
}

// maintenanceRoute returns an early host match that always responds 503.
// Maintenance shows maintenance_message (or errors/maintenance.html when that file exists).
// Disable-only shows a separate "site disabled" page and does not use that message.
func maintenanceRoute(hosts []string, site config.Site) map[string]any {
	title := "Site disabled"
	message := "This site is turned off."
	var body string
	if site.Maintenance {
		title = "Under maintenance"
		message = strings.TrimSpace(site.MaintenanceMessage)
		if message == "" {
			message = "This site is temporarily unavailable. Please try again later."
		}
		path := filepath.Join(sites.Errors(site.Name), "maintenance.html")
		if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
			body = string(raw)
		}
	}
	if body == "" {
		body = unavailableHTML(title, message)
	}
	retry := "3600"
	if site.Disabled && !site.Maintenance {
		retry = "86400"
	}
	return map[string]any{
		"match": []map[string]any{{"host": append([]string(nil), hosts...)}},
		"handle": []map[string]any{{
			"handler":     "static_response",
			"status_code": 503,
			"headers": map[string][]string{
				"Content-Type": {"text/html; charset=utf-8"},
				"Retry-After":  {retry},
			},
			"body": body,
		}},
	}
}

// proxyErrorHTML is the built-in page when a proxied site has no errors/50x.html.
// Self-contained: no external fonts or images, since it is shown while the app is down.
const proxyErrorHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Site unavailable</title>
<style>
  body {
    margin: 0;
    min-height: 100vh;
    display: grid;
    place-items: center;
    background: #0f1419;
    color: #e7eef3;
    font-family: system-ui, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
  }
  main { max-width: 28rem; padding: 2rem; }
  h1 { margin: 0 0 0.5rem; font-size: 1.25rem; font-weight: 600; }
  p { margin: 0; line-height: 1.5; color: #b7c4ce; }
</style>
</head>
<body>
<main>
  <h1>Site unavailable</h1>
  <p>The site is not responding. Try again in a moment.</p>
</main>
</body>
</html>
`

// siteErrorRoutes builds server-level error routes for one site.
// 404 is emitted only when a static file route is actually served.
// 502/503/504 are emitted only when the site has a reverse proxy.
// The file matcher is evaluated per request, so adding the HTML needs no reload.
func siteErrorRoutes(hosts []string, root string, static, proxy bool) []map[string]any {
	if !static && !proxy {
		return nil
	}
	h := append([]string(nil), hosts...)
	var out []map[string]any
	if static {
		out = append(out, errorFileRoute(h, "{http.error.status_code} == 404", "/404.html", root))
	}
	if proxy {
		out = append(out, errorFileRoute(h, "{http.error.status_code} in [502, 503, 504]", "/50x.html", root))
		for _, status := range []int{502, 503, 504} {
			out = append(out, proxyErrorFallback(h, status))
		}
	}
	return out
}

func errorFileRoute(hosts []string, expression, uri, root string) map[string]any {
	return map[string]any{
		"match": []map[string]any{{
			"host":       hosts,
			"expression": expression,
			"file": map[string]any{
				"root":      root,
				"try_files": []string{uri},
			},
		}},
		"handle": []map[string]any{
			{"handler": "rewrite", "uri": uri},
			{"handler": "file_server", "root": root},
		},
	}
}

func proxyErrorFallback(hosts []string, status int) map[string]any {
	return map[string]any{
		"match": []map[string]any{{
			"host":       hosts,
			"expression": fmt.Sprintf("{http.error.status_code} == %d", status),
		}},
		"handle": []map[string]any{{
			"handler":     "static_response",
			"status_code": status,
			"headers": map[string][]string{
				"Content-Type": {"text/html; charset=utf-8"},
			},
			"body": proxyErrorHTML,
		}},
	}
}

func reverseProxyHandler(dial string, websocket bool) map[string]any {
	h := map[string]any{
		"handler": "reverse_proxy",
		"upstreams": []map[string]any{
			{"dial": dial},
		},
	}
	if websocket {
		// Disable response buffering so WebSocket / SSE streams flush promptly.
		h["flush_interval"] = -1
	}
	return h
}

// RenderStatic builds a Caddy JSON config for static sites only.
// Prefer Render when mixing static and app sites.
func RenderStatic(cfg *config.Config, opt RenderOptions) ([]byte, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}
	staticOnly := &config.Config{
		Version: cfg.Version,
		Panel:   cfg.Panel,
	}
	for _, s := range cfg.Sites {
		if s.Type == config.SiteTypeStatic {
			staticOnly.Sites = append(staticOnly.Sites, s)
		}
	}
	return Render(staticOnly, opt)
}

// StaticSiteNames returns static site domain names from cfg.
func StaticSiteNames(cfg *config.Config) []string {
	var names []string
	for _, s := range cfg.Sites {
		if s.Type == config.SiteTypeStatic {
			names = append(names, strings.ToLower(s.Name))
		}
	}
	return names
}

// AppSiteNames returns app site domain names from cfg.
func AppSiteNames(cfg *config.Config) []string {
	var names []string
	for _, s := range cfg.Sites {
		if s.Type == config.SiteTypeApp {
			names = append(names, strings.ToLower(s.Name))
		}
	}
	return names
}

func longestPrefixLen(prefs []string) int {
	max := 0
	for _, p := range prefs {
		if n := len(p); n > max {
			max = n
		}
	}
	return max
}
