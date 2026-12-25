package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/audit"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/dnscheck"
	"github.com/weborpanel/webor/internal/sitemanage"
)

// StartSiteManage starts the peercred site-manage Unix socket in the background.
// SocketPath empty uses sitemanage.DefaultSocketPath. Returns the server for Close.
func (s *Server) StartSiteManage(socketPath string) (*sitemanage.Server, error) {
	path := strings.TrimSpace(socketPath)
	if path == "" {
		path = sitemanage.DefaultSocketPath
	}
	srv := &sitemanage.Server{
		SocketPath: path,
		Resolve: func(uid uint32) (string, string, error) {
			sitesMu.Lock()
			cfg, err := s.loadOrEmptyConfig()
			sitesMu.Unlock()
			if err != nil {
				return "", "", err
			}
			return sitemanage.ResolveSite(cfg, uid)
		},
		Handle: s.handleSiteManage,
	}
	go func() {
		if err := srv.ListenAndServe(); err != nil {
			fmt.Fprintf(os.Stderr, "site-manage: %v\n", err)
		}
	}()
	// Brief wait so bind failures surface in tests when path is bad.
	time.Sleep(20 * time.Millisecond)
	return srv, nil
}

func (s *Server) handleSiteManage(domain, username string, req sitemanage.Request) sitemanage.Response {
	var resp sitemanage.Response
	switch req.Op {
	case sitemanage.OpStatus:
		resp = s.smStatus(domain, req.Args)
	case sitemanage.OpSetMaintenance:
		resp = s.smSetMaintenance(domain, username, req.Args)
	case sitemanage.OpSetEnabled:
		resp = s.smSetEnabled(domain, username, req.Args)
	case sitemanage.OpAddSubdomain:
		resp = s.smAddSubdomain(domain, username, req.Args)
	case sitemanage.OpRemoveSubdomain:
		resp = s.smRemoveSubdomain(domain, username, req.Args)
	case sitemanage.OpListSubdomains:
		resp = s.smListSubdomains(domain)
	case sitemanage.OpDNSCheck:
		resp = s.smDNSCheck(domain, req.Args)
	case sitemanage.OpSetHTTPS:
		resp = s.smSetHTTPS(domain, username, req.Args)
	default:
		resp = sitemanage.Response{OK: false, Error: "unknown op: " + req.Op}
	}
	return resp
}

func (s *Server) smAudit(actor, op string, args any, result string) {
	if s.Account == nil || s.Account.DB == nil {
		return
	}
	_ = (&audit.Logger{DB: s.Account.DB}).Append(actor, "site-manage."+op, args, result)
}

func smSiteArg(raw json.RawMessage) string {
	var a struct {
		Site string `json:"site"`
	}
	_ = json.Unmarshal(raw, &a)
	return strings.ToLower(strings.TrimSpace(a.Site))
}

func smTarget(caller string, raw json.RawMessage) string {
	if t := smSiteArg(raw); t != "" {
		return t
	}
	return strings.ToLower(strings.TrimSpace(caller))
}

func (s *Server) smStatus(caller string, raw json.RawMessage) sitemanage.Response {
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	target := smTarget(caller, raw)
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	site, _, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	routes := make([]map[string]any, 0, len(site.Routes))
	for _, r := range site.Routes {
		routes = append(routes, map[string]any{
			"name":    r.Name,
			"enabled": r.Enabled,
			"handler": r.Handler,
			"path":    r.Path,
		})
	}
	out := map[string]any{
		"name":                site.Name,
		"parent":              site.Parent,
		"type":                site.Type,
		"https":               site.HTTPS,
		"maintenance":         site.Maintenance,
		"maintenance_message": site.MaintenanceMessage,
		"disabled":            site.Disabled,
		"enabled":             !site.Disabled,
		"zone":                site.Zone,
		"managed_by":          site.ManagedBy,
		"routes":              routes,
	}
	if config.IsProxyOnly(site) {
		out["serve"] = "proxy"
		apps := site.AppRoutes()
		if len(apps) > 0 {
			out["upstream_port"] = apps[0].Port
		}
	}
	res, err := s.ops().SiteResources(target, &site)
	if err == nil && res != nil {
		out["memory_bytes"] = res.MemoryCurrentBytes
		out["disk_bytes"] = res.DiskUsedBytes
		out["app_active"] = res.AppActive
	}
	return sitemanage.Response{OK: true, Result: out}
}

func (s *Server) smSetMaintenance(caller, username string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Site    string `json:"site"`
		Enabled bool   `json:"enabled"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &args)
	target := smTarget(caller, raw)

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	_, idx, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	cfg.Sites[idx].Maintenance = args.Enabled
	if args.Enabled {
		cfg.Sites[idx].MaintenanceMessage = strings.TrimSpace(args.Message)
	} else {
		cfg.Sites[idx].MaintenanceMessage = ""
	}
	if err := config.Save(s.configPath(), cfg); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	out := map[string]any{
		"site":                target,
		"maintenance":         cfg.Sites[idx].Maintenance,
		"maintenance_message": cfg.Sites[idx].MaintenanceMessage,
	}
	if err := s.applyCaddy(cfg); err != nil {
		out["warning"] = "caddy reload: " + err.Error()
		s.smAudit(username, sitemanage.OpSetMaintenance, args, "caddy:"+err.Error())
	} else {
		s.smAudit(username, sitemanage.OpSetMaintenance, args, "ok")
	}
	return sitemanage.Response{OK: true, Result: out}
}

func (s *Server) smSetEnabled(caller, username string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Site    string `json:"site"`
		Enabled bool   `json:"enabled"`
		Route   string `json:"route"`
	}
	_ = json.Unmarshal(raw, &args)
	if strings.TrimSpace(args.Route) != "" {
		return sitemanage.Response{OK: false, Error: "change a route from the panel"}
	}
	target := smTarget(caller, raw)

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	site, idx, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	cfg.Sites[idx].Disabled = !args.Enabled
	if err := config.Save(s.configPath(), cfg); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	out := map[string]any{
		"site":     target,
		"enabled":  args.Enabled,
		"disabled": cfg.Sites[idx].Disabled,
	}
	if err := s.applyCaddy(cfg); err != nil {
		out["warning"] = "caddy reload: " + err.Error()
		s.smAudit(username, sitemanage.OpSetEnabled, args, "caddy:"+err.Error())
	} else {
		s.smAudit(username, sitemanage.OpSetEnabled, args, "ok")
	}

	if !args.Enabled {
		for _, job := range site.Jobs {
			_ = s.stopJob(target, job.Name)
		}
	}
	return sitemanage.Response{OK: true, Result: out}
}

const (
	smAddLimitWindow = time.Minute
	smAddLimitMax    = 30
)

func (s *Server) allowAddSubdomain(caller string) error {
	s.smAddMu.Lock()
	defer s.smAddMu.Unlock()
	if s.smAddHits == nil {
		s.smAddHits = map[string][]time.Time{}
	}
	now := time.Now()
	cut := now.Add(-smAddLimitWindow)
	prev := s.smAddHits[caller]
	kept := prev[:0]
	for _, t := range prev {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= smAddLimitMax {
		s.smAddHits[caller] = kept
		return fmt.Errorf("AddSubdomain rate limit exceeded; try again shortly")
	}
	s.smAddHits[caller] = append(kept, now)
	return nil
}

func (s *Server) smAddSubdomain(caller, username string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Name         string `json:"name"`
		Serve        string `json:"serve"` // static (default) | proxy
		UpstreamSite string `json:"upstream_site"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return sitemanage.Response{OK: false, Error: "invalid args"}
	}
	if err := s.allowAddSubdomain(caller); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	labelOrHost := strings.ToLower(strings.TrimSpace(args.Name))
	if labelOrHost == "" {
		return sitemanage.Response{OK: false, Error: "name is required"}
	}
	serve := strings.ToLower(strings.TrimSpace(args.Serve))
	if serve == "" {
		serve = "static"
	}
	if serve != "static" && serve != "proxy" {
		return sitemanage.Response{OK: false, Error: `serve must be "static" or "proxy"`}
	}
	upstreamSite := strings.ToLower(strings.TrimSpace(args.UpstreamSite))
	if upstreamSite != "" && serve != "proxy" {
		return sitemanage.Response{OK: false, Error: "upstream_site requires serve=proxy"}
	}

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if _, _, ok := cfg.FindSite(caller); !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	zoneRoot, err := sitemanage.ZoneRootOf(cfg, caller)
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}

	childName := labelOrHost
	if !strings.Contains(childName, ".") {
		childName = labelOrHost + "." + zoneRoot
	}
	if !strings.HasSuffix(childName, "."+zoneRoot) || childName == zoneRoot {
		return sitemanage.Response{OK: false, Error: "hostname must be a subdomain of " + zoneRoot}
	}
	label := strings.TrimSuffix(childName, "."+zoneRoot)
	if err := config.ValidateDomainLabel(label); err != nil {
		return sitemanage.Response{OK: false, Error: "use a single DNS label under " + zoneRoot}
	}
	if cfg.ReservedLabel(zoneRoot, caller, label) {
		return sitemanage.Response{OK: false, Error: "hostname label is reserved"}
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Panel.Domain), childName) {
		return sitemanage.Response{OK: false, Error: "hostname is reserved for the panel"}
	}
	if _, _, exists := cfg.FindSite(childName); exists {
		return sitemanage.Response{OK: false, Error: "site already exists"}
	}

	child := config.Site{
		Name:      childName,
		Parent:    zoneRoot,
		ManagedBy: caller,
		Type:      config.SiteTypeStatic,
		HTTPS:     false,
	}
	targetName := caller
	switch serve {
	case "static":
		child.Root = "public"
		child.Limits = config.Limits{DiskQuota: config.DefaultDiskQuota}
	case "proxy":
		if upstreamSite != "" {
			targetName = upstreamSite
		}
		if !cfg.AllowsProxyTarget(caller, targetName) {
			return sitemanage.Response{OK: false, Error: "upstream_site is not allowed"}
		}
		target, _, ok := cfg.FindSite(targetName)
		if !ok {
			return sitemanage.Response{OK: false, Error: "upstream_site not found"}
		}
		callerZR, err := sitemanage.ZoneRootOf(cfg, caller)
		if err != nil {
			return sitemanage.Response{OK: false, Error: err.Error()}
		}
		targetZR, err := sitemanage.ZoneRootOf(cfg, targetName)
		if err != nil {
			return sitemanage.Response{OK: false, Error: err.Error()}
		}
		if !strings.EqualFold(callerZR, targetZR) {
			return sitemanage.Response{OK: false, Error: "upstream_site must be in the same zone"}
		}
		port, ws, err := managerUpstream(target)
		if err != nil {
			return sitemanage.Response{OK: false, Error: err.Error()}
		}
		child.Routes = []config.SiteRoute{{
			Name:      "upstream",
			Path:      "/",
			Handler:   config.RouteHandlerApp,
			Enabled:   true,
			Exec:      config.RouteExecUpstream,
			Port:      port,
			WebSocket: ws,
		}}
	}
	cfg.Sites = append(cfg.Sites, child)
	if err := cfg.Validate(); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := config.Save(s.configPath(), cfg); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	warnings := []string{}
	if serve == "proxy" {
		if err := s.siteFS().EnsureProxyTenant(child.Name); err != nil {
			warnings = append(warnings, "EnsureProxyTenant: "+err.Error())
		}
	} else if err := s.siteFS().CreateSiteUser(child.Name); err != nil {
		warnings = append(warnings, "CreateSiteUser: "+err.Error())
	}
	if err := s.applyCaddy(cfg); err != nil {
		warnings = append(warnings, "caddy reload: "+err.Error())
	}
	out := map[string]any{
		"name":       child.Name,
		"parent":     zoneRoot,
		"managed_by": caller,
		"serve":      serve,
		"https":      child.HTTPS,
	}
	if serve == "static" {
		out["root"] = "public"
	}
	if serve == "proxy" && len(child.Routes) > 0 {
		out["upstream_port"] = child.Routes[0].Port
		out["upstream_site"] = targetName
	}
	if len(warnings) > 0 {
		out["warning"] = strings.Join(warnings, "; ")
	}
	s.smAudit(username, sitemanage.OpAddSubdomain, map[string]any{"name": child.Name, "serve": serve, "upstream_site": targetName}, "ok")
	return sitemanage.Response{OK: true, Result: out}
}

func (s *Server) smRemoveSubdomain(caller, username string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Name string `json:"name"`
		Site string `json:"site"`
	}
	if err := json.Unmarshal(raw, &args); err != nil && len(raw) > 0 {
		return sitemanage.Response{OK: false, Error: "invalid args"}
	}
	target := strings.ToLower(strings.TrimSpace(args.Site))
	if target == "" {
		target = strings.ToLower(strings.TrimSpace(args.Name))
	}
	if target == "" {
		return sitemanage.Response{OK: false, Error: "name is required"}
	}

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	zoneRoot, err := sitemanage.ZoneRootOf(cfg, caller)
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if !strings.Contains(target, ".") {
		target = target + "." + zoneRoot
	}
	if strings.EqualFold(target, caller) {
		return sitemanage.Response{OK: false, Error: "cannot remove the calling site"}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	site, idx, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	if strings.TrimSpace(site.ManagedBy) == "" {
		return sitemanage.Response{OK: false, Error: "not allowed to manage this site"}
	}
	proxyOnly := config.IsProxyOnly(site)
	cfg.Sites = append(cfg.Sites[:idx], cfg.Sites[idx+1:]...)
	if err := config.Save(s.configPath(), cfg); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	warnings := []string{}
	if !proxyOnly {
		if err := s.deleteSiteUser(target, false, ""); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	if err := s.applyCaddy(cfg); err != nil {
		warnings = append(warnings, "caddy reload: "+err.Error())
	}
	out := map[string]any{"name": target, "removed": true}
	if len(warnings) > 0 {
		out["warning"] = strings.Join(warnings, "; ")
	}
	s.smAudit(username, sitemanage.OpRemoveSubdomain, map[string]any{"name": target}, "ok")
	return sitemanage.Response{OK: true, Result: out}
}

// managerUpstream picks the site's first app route with a bound port (prefer /api).
func managerUpstream(caller config.Site) (port int, websocket bool, err error) {
	config.NormalizeSiteRoutes(&caller)
	var fallback *config.SiteRoute
	for i := range caller.Routes {
		r := caller.Routes[i]
		if !r.Enabled || r.Handler != config.RouteHandlerApp || config.IsUpstreamRoute(r) {
			continue
		}
		if r.Port < config.RoutePortMin || r.Port > config.RoutePortMax {
			continue
		}
		cp := r
		if r.Path == "/api" || strings.HasPrefix(r.Path, "/api/") {
			return r.Port, r.WebSocket, nil
		}
		if fallback == nil {
			fallback = &cp
		}
	}
	if fallback != nil {
		return fallback.Port, fallback.WebSocket, nil
	}
	return 0, false, fmt.Errorf("serve=proxy requires the manager site to have an app route with a port")
}

func (s *Server) smListSubdomains(caller string) sitemanage.Response {
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	zoneRoot, err := sitemanage.ZoneRootOf(cfg, caller)
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	callerSite, _, _ := cfg.FindSite(caller)
	children := cfg.ChildrenOf(zoneRoot)
	names := make([]string, 0, len(children))
	for _, c := range children {
		// Apex or zone listing itself: all direct children.
		// Manager (non-zone child): only tenants it created.
		if callerSite.Zone || strings.TrimSpace(callerSite.Parent) == "" || strings.EqualFold(caller, zoneRoot) {
			names = append(names, c.Name)
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.ManagedBy), caller) {
			names = append(names, c.Name)
		}
	}
	return sitemanage.Response{OK: true, Result: map[string]any{
		"zone_root":  zoneRoot,
		"subdomains": names,
	}}
}

func (s *Server) smDNSCheck(caller string, raw json.RawMessage) sitemanage.Response {
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	target := smTarget(caller, raw)
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	site, _, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	hosts := append([]string{site.Name}, site.Aliases...)
	reports := make([]any, 0, len(hosts))
	allOK := true
	for _, host := range hosts {
		rep, err := dnscheck.CheckAuthoritative(ctx, s.resolver(), dnscheck.Expect{
			Host:       host,
			A:          s.ExpectedA,
			AAAA:       s.ExpectedAAAA,
			RequireCAA: true,
		})
		if err != nil {
			return sitemanage.Response{OK: false, Error: err.Error()}
		}
		if !rep.OK {
			allOK = false
		}
		reports = append(reports, rep)
	}
	return sitemanage.Response{OK: true, Result: map[string]any{
		"ok":      allOK,
		"reports": reports,
	}}
}

func (s *Server) smSetHTTPS(caller, username string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Site    string `json:"site"`
		Enabled bool   `json:"enabled"`
	}
	_ = json.Unmarshal(raw, &args)
	if !args.Enabled {
		return sitemanage.Response{OK: false, Error: "disable HTTPS from the panel"}
	}
	target := smTarget(caller, raw)
	if s.DisableHTTPS && args.Enabled {
		return sitemanage.Response{OK: false, Error: "panel started with HTTPS disabled (lab mode)"}
	}

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	_, idx, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	if args.Enabled {
		if len(s.ExpectedA) == 0 {
			return sitemanage.Response{OK: false, Error: "set panel ExpectedA before enabling HTTPS"}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		rep, err := dnscheck.CheckAuthoritative(ctx, s.resolver(), dnscheck.Expect{
			Host:       cfg.Sites[idx].Name,
			A:          s.ExpectedA,
			AAAA:       s.ExpectedAAAA,
			RequireCAA: true,
		})
		if err != nil {
			return sitemanage.Response{OK: false, Error: err.Error()}
		}
		if !rep.OK || !dnscheck.CanIssueCertificate(rep) {
			return sitemanage.Response{OK: false, Error: "DNS not ready for certificate issuance", Result: map[string]any{"report": rep}}
		}
	}
	cfg.Sites[idx].HTTPS = args.Enabled
	if err := config.Save(s.configPath(), cfg); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := s.applyCaddy(cfg); err != nil {
		return sitemanage.Response{OK: false, Error: "caddy reload: " + err.Error()}
	}
	s.smAudit(username, sitemanage.OpSetHTTPS, args, "ok")
	return sitemanage.Response{OK: true, Result: map[string]any{"https": args.Enabled}}
}
