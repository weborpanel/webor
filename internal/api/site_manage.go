package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/audit"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/dnscheck"
	"github.com/weborpanel/webor/internal/logging"
	"github.com/weborpanel/webor/internal/sitemanage"
	"github.com/weborpanel/webor/internal/sites"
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
	case sitemanage.OpListSubdomains:
		resp = s.smListSubdomains(domain)
	case sitemanage.OpDNSCheck:
		resp = s.smDNSCheck(domain, req.Args)
	case sitemanage.OpSetHTTPS:
		resp = s.smSetHTTPS(domain, username, req.Args)
	case sitemanage.OpCronEnable:
		resp = s.smCronToggle(domain, username, req.Args, true)
	case sitemanage.OpCronDisable:
		resp = s.smCronToggle(domain, username, req.Args, false)
	case sitemanage.OpCronStatus:
		resp = s.smCronStatus(domain, req.Args)
	case sitemanage.OpProcessStart:
		resp = s.smProcessAction(domain, username, req.Args, "start")
	case sitemanage.OpProcessStop:
		resp = s.smProcessAction(domain, username, req.Args, "stop")
	case sitemanage.OpProcessRestart:
		resp = s.smProcessAction(domain, username, req.Args, "restart")
	case sitemanage.OpProcessStatus:
		resp = s.smProcessAction(domain, username, req.Args, "status")
	case sitemanage.OpSetSecret:
		resp = s.smSetSecret(domain, username, req.Args)
	case sitemanage.OpTailLogs:
		resp = s.smTailLogs(domain, req.Args)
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
	target := smTarget(caller, raw)
	routeName := strings.ToLower(strings.TrimSpace(args.Route))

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

	if routeName != "" {
		found := false
		for i := range cfg.Sites[idx].Routes {
			if strings.EqualFold(cfg.Sites[idx].Routes[i].Name, routeName) {
				cfg.Sites[idx].Routes[i].Enabled = args.Enabled
				found = true
				break
			}
		}
		if !found {
			return sitemanage.Response{OK: false, Error: "route not found"}
		}
	} else {
		cfg.Sites[idx].Disabled = !args.Enabled
	}
	if err := config.Save(s.configPath(), cfg); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	out := map[string]any{
		"site":     target,
		"enabled":  args.Enabled,
		"route":    routeName,
		"disabled": cfg.Sites[idx].Disabled,
	}
	if err := s.applyCaddy(cfg); err != nil {
		out["warning"] = "caddy reload: " + err.Error()
		s.smAudit(username, sitemanage.OpSetEnabled, args, "caddy:"+err.Error())
	} else {
		s.smAudit(username, sitemanage.OpSetEnabled, args, "ok")
	}

	if routeName == "" && !args.Enabled {
		for _, job := range site.Jobs {
			_ = s.stopJob(target, job.Name)
		}
	}
	return sitemanage.Response{OK: true, Result: out}
}

func (s *Server) smAddSubdomain(caller, username string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Name  string `json:"name"`
		Serve string `json:"serve"` // static (default) | proxy
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return sitemanage.Response{OK: false, Error: "invalid args"}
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

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	callerSite, _, ok := cfg.FindSite(caller)
	if !ok {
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
	if label == "" || strings.Contains(label, ".") {
		return sitemanage.Response{OK: false, Error: "use a single DNS label under " + zoneRoot}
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
		HTTPS:     callerSite.HTTPS,
		Limits:    config.Limits{DiskQuota: config.DefaultDiskQuota},
	}
	switch serve {
	case "static":
		child.Root = "public"
	case "proxy":
		port, ws, err := managerUpstream(callerSite)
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
	if err := s.siteFS().CreateSiteUser(child.Name); err != nil {
		warnings = append(warnings, "CreateSiteUser: "+err.Error())
	} else if err := s.applyCaddy(cfg); err != nil {
		warnings = append(warnings, "caddy reload: "+err.Error())
	}
	out := map[string]any{
		"name":       child.Name,
		"parent":     zoneRoot,
		"managed_by": caller,
		"serve":      serve,
	}
	if serve == "static" {
		out["root"] = "public"
	}
	if serve == "proxy" && len(child.Routes) > 0 {
		out["upstream_port"] = child.Routes[0].Port
	}
	if len(warnings) > 0 {
		out["warning"] = strings.Join(warnings, "; ")
	}
	s.smAudit(username, sitemanage.OpAddSubdomain, map[string]any{"name": child.Name, "serve": serve}, "ok")
	return sitemanage.Response{OK: true, Result: out}
}

// managerUpstream picks the caller's first app route with a bound port (prefer /api).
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

func (s *Server) smCronToggle(caller, username string, raw json.RawMessage, enable bool) sitemanage.Response {
	var args struct {
		Site string `json:"site"`
		Job  string `json:"job"`
	}
	_ = json.Unmarshal(raw, &args)
	target := smTarget(caller, raw)
	jobName := strings.TrimSpace(args.Job)
	if jobName == "" {
		return sitemanage.Response{OK: false, Error: "job is required"}
	}
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	site, _, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	job, _, ok := site.FindCron(jobName)
	if !ok {
		return sitemanage.Response{OK: false, Error: "cron job not found"}
	}
	op := sitemanage.OpCronDisable
	if enable {
		op = sitemanage.OpCronEnable
		if strings.TrimSpace(job.Schedule) == "" {
			return sitemanage.Response{OK: false, Error: "set a schedule before enabling the timer"}
		}
		if err := s.enableCronTimer(site, job); err != nil {
			return sitemanage.Response{OK: false, Error: err.Error()}
		}
	} else {
		if err := s.disableCronTimer(target, job.Name); err != nil {
			return sitemanage.Response{OK: false, Error: err.Error()}
		}
	}
	st, _ := s.cronStatus(target, job.Name)
	s.smAudit(username, op, args, "ok")
	out := map[string]any{"site": target, "job": job.Name}
	if st != nil {
		out["timer_active"] = st.TimerActive
		out["failed"] = st.Failed
		out["last_result"] = st.LastResult
	}
	return sitemanage.Response{OK: true, Result: out}
}

func (s *Server) smCronStatus(caller string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Site string `json:"site"`
		Job  string `json:"job"`
	}
	_ = json.Unmarshal(raw, &args)
	target := smTarget(caller, raw)
	jobName := strings.TrimSpace(args.Job)
	if jobName == "" {
		return sitemanage.Response{OK: false, Error: "job is required"}
	}
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	st, err := s.cronStatus(target, jobName)
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	out := map[string]any{"site": target, "job": jobName}
	if st != nil {
		out["timer_active"] = st.TimerActive
		out["failed"] = st.Failed
		out["last_result"] = st.LastResult
	}
	return sitemanage.Response{OK: true, Result: out}
}

func (s *Server) smProcessAction(caller, username string, raw json.RawMessage, action string) sitemanage.Response {
	var args struct {
		Site string `json:"site"`
		Job  string `json:"job"`
	}
	_ = json.Unmarshal(raw, &args)
	target := smTarget(caller, raw)
	jobName := strings.TrimSpace(args.Job)
	if jobName == "" {
		return sitemanage.Response{OK: false, Error: "job is required"}
	}
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	site, _, ok := cfg.FindSite(target)
	if !ok {
		return sitemanage.Response{OK: false, Error: "site not found"}
	}
	if _, _, ok := site.FindJob(jobName); !ok {
		return sitemanage.Response{OK: false, Error: "process not found"}
	}
	var opErr error
	op := sitemanage.OpProcessStatus
	switch action {
	case "start":
		op = sitemanage.OpProcessStart
		opErr = s.startJob(target, jobName)
	case "stop":
		op = sitemanage.OpProcessStop
		opErr = s.stopJob(target, jobName)
	case "restart":
		op = sitemanage.OpProcessRestart
		opErr = s.restartJob(target, jobName)
	}
	if opErr != nil {
		return sitemanage.Response{OK: false, Error: opErr.Error()}
	}
	st, err := s.jobStatus(target, jobName)
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if action != "status" {
		s.smAudit(username, op, args, "ok")
	}
	out := map[string]any{"site": target, "job": jobName}
	if st != nil {
		out["active"] = st.Active
		out["failed"] = st.Failed
	}
	return sitemanage.Response{OK: true, Result: out}
}

func (s *Server) smSetSecret(caller, username string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Site  string `json:"site"`
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.Key) == "" || args.Value == "" {
		return sitemanage.Response{OK: false, Error: "key and value are required"}
	}
	target := smTarget(caller, raw)
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	path := s.secretPath(target)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	existing, _ := s.secretNames(target)
	for _, k := range existing {
		if k == args.Key {
			s.smAudit(username, sitemanage.OpSetSecret, map[string]any{"site": target, "key": args.Key}, "exists")
			return sitemanage.Response{OK: true, Result: map[string]any{"updated": true}}
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "%s=%s\n", args.Key, args.Value); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	s.smAudit(username, sitemanage.OpSetSecret, map[string]any{"site": target, "key": args.Key}, "ok")
	return sitemanage.Response{OK: true, Result: map[string]any{"ok": true}}
}

func (s *Server) smTailLogs(caller string, raw json.RawMessage) sitemanage.Response {
	var args struct {
		Site  string `json:"site"`
		File  string `json:"file"`
		Bytes int    `json:"bytes"`
	}
	_ = json.Unmarshal(raw, &args)
	target := smTarget(caller, raw)
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	if err := sitemanage.CanManage(cfg, caller, target); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	file := filepath.Base(strings.TrimSpace(args.File))
	if file == "" || file == "." {
		file = logging.CurrentBasename(logging.StreamApp)
	}
	if _, _, _, _, err := logging.ParseLogBasename(file); err != nil {
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	max := args.Bytes
	if max <= 0 {
		max = 65536
	}
	if max > 1048576 {
		max = 1048576
	}
	path := filepath.Join(sites.Logs(target), file)
	data, err := readTailBytes(path, max)
	if err != nil {
		if os.IsNotExist(err) {
			return sitemanage.Response{OK: true, Result: map[string]any{"site": target, "file": file, "text": ""}}
		}
		return sitemanage.Response{OK: false, Error: err.Error()}
	}
	return sitemanage.Response{OK: true, Result: map[string]any{"site": target, "file": file, "text": string(data)}}
}

func readTailBytes(path string, max int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	start := int64(0)
	if size > int64(max) {
		start = size - int64(max)
	}
	if _, err := f.Seek(start, 0); err != nil {
		return nil, err
	}
	buf := make([]byte, size-start)
	n, err := f.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}
