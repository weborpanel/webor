package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/ipc"
	"github.com/weborpanel/webor/internal/manifest"
	"github.com/weborpanel/webor/internal/ports"
	"github.com/weborpanel/webor/internal/providers/dbengine"
	"github.com/weborpanel/webor/internal/sites"
)

const applyTTL = 15 * time.Minute

type applyRequest struct {
	Manifest   string `json:"manifest"`
	DryRun     bool   `json:"dry_run"`
	Prune      bool   `json:"prune"`
	Hash       string `json:"hash"`
	ApprovalID string `json:"approval_id"`
}

type applyAuthKind int

const (
	applyNone applyAuthKind = iota
	applyAdmin
	applyToken
)

func (s *Server) mountApplyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sites/{name}/apply", s.handleApplyManifest)
	mux.HandleFunc("POST /api/sites/{name}/secrets", s.handleSetSecret)
}

func (s *Server) handleApplyManifest(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	kind := s.applyAuth(r, name)
	if kind == applyNone {
		s.writeJSON(w, 401, map[string]any{"ok": false, "code": 3, "error": "not logged in"})
		return
	}
	var body applyRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeJSON(w, 400, map[string]any{"ok": false, "code": 2, "error": "invalid json"})
		return
	}
	file, err := manifest.Parse([]byte(body.Manifest))
	if err != nil {
		s.writeJSON(w, 400, map[string]any{"ok": false, "code": 2, "error": err.Error()})
		return
	}
	if file.Site != name {
		s.writeJSON(w, 400, map[string]any{"ok": false, "code": 2, "error": "manifest site does not match the URL"})
		return
	}

	sitesMu.Lock()
	defer sitesMu.Unlock()
	cfg, err := s.loadOrEmptyConfig()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	st := manifestState(cfg, name)
	secrets, _ := s.secretNames(name)
	plan, err := manifest.Build(file, st, secrets, body.Prune)
	if err != nil {
		s.writeJSON(w, 400, map[string]any{"ok": false, "code": 2, "error": err.Error()})
		return
	}
	if body.Hash != "" && body.Hash != plan.Hash {
		s.writeJSON(w, 409, map[string]any{"ok": false, "code": 12, "error": "plan changed", "hash": plan.Hash})
		return
	}
	if body.DryRun {
		s.writeJSON(w, 200, map[string]any{
			"ok": true, "dry_run": true, "hash": plan.Hash, "actions": plan.Actions, "kept": plan.Kept, "privileged": plan.Privileged,
		})
		return
	}
	if err := s.applyParentOK(cfg, file); err != nil {
		s.writeJSON(w, 400, map[string]any{"ok": false, "code": 2, "error": err.Error()})
		return
	}
	if payload, blocked := s.applyEngineBlocked(file, plan); blocked {
		s.writeJSON(w, 409, payload)
		return
	}

	if kind == applyToken {
		for _, a := range plan.Actions {
			if a.Kind == "create_site" {
				s.writeJSON(w, 403, map[string]any{"ok": false, "code": 403, "error": "deploy token cannot create a site"})
				return
			}
		}
		if plan.Privileged {
			s.writeJSON(w, 409, map[string]any{
				"ok": false, "code": 13, "error": "approval required; run weborc apply on a laptop", "hash": plan.Hash, "lines": plan.PrivilegedLines(),
			})
			return
		}
		s.writeJSON(w, 200, map[string]any{"ok": true, "hash": plan.Hash, "actions": plan.Actions, "applied": false})
		return
	}

	if body.ApprovalID != "" {
		s.finishApply(w, cfg, file, plan, body)
		return
	}
	warnings := s.applyDirect(cfg, file, plan)
	if err := s.applyRuntimeError(warnings); err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if plan.Privileged {
		ap, err := s.openApplyApproval(file.Site, plan, body.Prune)
		if err != nil {
			s.writeErr(w, 500, err.Error())
			return
		}
		code, err := s.approvalCode(ap)
		if err != nil {
			s.writeErr(w, 500, err.Error())
			return
		}
		if code == 0 {
			body.ApprovalID = ap.ID
			s.finishApply(w, cfg, file, plan, body)
			return
		}
		s.writeJSON(w, 409, map[string]any{
			"ok": false, "code": code, "approval_id": ap.ID, "hash": plan.Hash,
			"short_hash": manifest.ShortHash(plan.Hash), "lines": plan.PrivilegedLines(),
			"hint": "sudo wbr approve " + ap.ID, "warnings": warnings,
		})
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "code": 0, "hash": plan.Hash, "actions": plan.Actions, "warnings": warnings})
}

func (s *Server) finishApply(w http.ResponseWriter, cfg *config.Config, file *manifest.File, plan *manifest.Plan, body applyRequest) {
	ap, err := s.approvalStore().Get(body.ApprovalID)
	if err != nil {
		s.writeJSON(w, 404, map[string]any{"ok": false, "code": 10, "error": err.Error()})
		return
	}
	code, err := s.approvalCode(ap)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if code == 12 || ap.ArgsHash != applyArgsHash(file.Site, plan, body.Prune) {
		if code == 0 || code == 13 {
			code = 12
		}
	}
	if code != 0 {
		status := 409
		if code == 10 {
			status = 410
		}
		if code == 11 {
			status = 403
		}
		s.writeJSON(w, status, map[string]any{"ok": false, "code": code, "approval_id": ap.ID, "hash": plan.Hash})
		return
	}
	if err := s.applyPrivileged(cfg, file, plan, ap.ApprovedBy); err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	args := applyApprovalArgs(file.Site, plan, body.Prune)
	if err := s.approvalStore().Consume(ap.ID, manifest.ApplyOp, args); err != nil {
		s.writeJSON(w, 409, map[string]any{"ok": false, "code": 12, "error": err.Error()})
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "code": 0, "hash": plan.Hash})
}

func (s *Server) approvalCode(ap *auth.Approval) (int, error) {
	if ap.DeniedAt != nil {
		return 11, nil
	}
	if time.Now().UTC().After(ap.ExpiresAt) && ap.UsedAt == nil && ap.ApprovedBy == "" {
		return 10, nil
	}
	if ap.ApprovedBy == "" {
		return 13, nil
	}
	if ap.UsedAt != nil {
		return 12, nil
	}
	return 0, nil
}

func (s *Server) openApplyApproval(site string, plan *manifest.Plan, prune bool) (*auth.Approval, error) {
	args := applyApprovalArgs(site, plan, prune)
	existing, err := s.approvalStore().FindOpen(manifest.ApplyOp, args)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	return s.approvalStore().CreateWithTTL(manifest.ApplyOp, args, applyTTL)
}

func applyApprovalArgs(site string, plan *manifest.Plan, prune bool) map[string]any {
	return map[string]any{
		"site":      site,
		"plan_hash": plan.Hash,
		"prune":     prune,
		"lines":     plan.PrivilegedLines(),
	}
}

func applyArgsHash(site string, plan *manifest.Plan, prune bool) string {
	raw, err := auth.CanonicalArgs(applyApprovalArgs(site, plan, prune))
	if err != nil {
		return ""
	}
	return auth.ArgsHash(raw)
}

func (s *Server) approvalStore() *auth.Store {
	return &auth.Store{DB: s.Account.DB}
}

func (s *Server) applyAuth(r *http.Request, site string) applyAuthKind {
	if s.sessionOK(r) != nil {
		return applyAdmin
	}
	if s.Account != nil {
		if _, err := s.Account.LookupCLI(bearerToken(r)); err == nil {
			return applyAdmin
		}
	}
	tok := s.deployTokenOK(r)
	if tok != nil && strings.EqualFold(tok.Site, site) {
		return applyToken
	}
	return applyNone
}

func manifestState(cfg *config.Config, name string) manifest.State {
	st := manifest.State{}
	site, _, ok := cfg.FindSite(name)
	if !ok {
		return manifest.NormalizeState(st)
	}
	st.Exists = true
	st.Cache = strings.ToLower(strings.TrimSpace(site.Cache))
	for _, r := range site.Routes {
		if !r.Enabled {
			continue
		}
		st.Routes = append(st.Routes, stateRoute(r))
	}
	for _, d := range site.Databases {
		st.Databases = append(st.Databases, d.ID)
	}
	for _, c := range site.Cron {
		st.Cron = append(st.Cron, c.Name)
	}
	for _, j := range site.Jobs {
		st.Jobs = append(st.Jobs, j.Name)
	}
	return manifest.NormalizeState(st)
}

func stateRoute(r config.SiteRoute) manifest.StateRoute {
	config.NormalizeRoute(&r)
	out := manifest.StateRoute{Name: r.Name, Path: r.Path, Handler: r.Handler}
	switch {
	case r.Handler == config.RouteHandlerStatic:
		out.Spa = r.SpaFallback
	case r.HasNodeRuntime():
		out.Runtime = "node"
		out.Node = manifest.NodeMajor(r.Runtime.Version)
		out.Entry = r.Exec
	default:
		out.Runtime = "binary"
		if !isDefaultBinaryExec(r.Exec) {
			out.Entry = r.Exec
		}
	}
	return out
}

func isDefaultBinaryExec(exec string) bool {
	exec = strings.TrimPrefix(strings.TrimSpace(exec), "./")
	return exec == "" || exec == sites.DefaultAppBinary
}

func (s *Server) applyDirect(cfg *config.Config, file *manifest.File, plan *manifest.Plan) []string {
	var warnings []string
	site, idx, ok := cfg.FindSite(file.Site)
	if !ok {
		site = config.Site{
			Name: file.Site, Parent: file.Parent, Type: config.SiteTypeStatic, Root: "public",
			Limits: config.Limits{DiskQuota: config.DefaultDiskQuota},
		}
		cfg.Sites = append(cfg.Sites, site)
		idx = len(cfg.Sites) - 1
		if err := s.siteFS().CreateSiteUser(file.Site); err != nil {
			warnings = append(warnings, "CreateSiteUser: "+err.Error())
		}
	} else if file.Parent != "" && strings.TrimSpace(cfg.Sites[idx].Parent) == "" {
		cfg.Sites[idx].Parent = file.Parent
	}
	for _, route := range file.Routes {
		if err := s.upsertManifestRoute(cfg, idx, route); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	for _, db := range file.Databases {
		if db.Engine != "sqlite" {
			continue
		}
		if _, exists := cfg.Sites[idx].FindDatabase(db.Name); exists {
			continue
		}
		if _, err := s.ensureSiteDatabase(file.Site, "sqlite", db.Name, ""); err != nil {
			warnings = append(warnings, "sqlite "+db.Name+": "+err.Error())
		}
		cfg.Sites[idx].Databases = append(cfg.Sites[idx].Databases, config.SiteDatabase{ID: db.Name, Engine: "sqlite"})
	}
	for _, job := range file.Jobs {
		if _, _, exists := cfg.Sites[idx].FindJob(job.Name); exists {
			continue
		}
		cfg.Sites[idx].Jobs = append(cfg.Sites[idx].Jobs, jobFromManifest(job))
	}
	if len(file.Env) > 0 || len(file.Databases) > 0 {
		cfg.Sites[idx].EnvFile = s.secretPath(file.Site)
	}
	if err := config.Save(s.configPath(), cfg); err != nil {
		warnings = append(warnings, err.Error())
	}
	for _, job := range cfg.Sites[idx].Jobs {
		_ = s.installJob(cfg.Sites[idx], job, false)
	}
	warnings = append(warnings, s.applyAppRoutes(cfg, file.Site)...)
	if err := s.writeManifestEnv(cfg, file); err != nil {
		warnings = append(warnings, "env: "+err.Error())
	} else if len(file.Env) > 0 {
		if site, _, ok := cfg.FindSite(file.Site); ok {
			s.reloadSiteEnvProcesses(site)
		}
	}
	_ = plan
	return warnings
}

func (s *Server) applyPrivileged(cfg *config.Config, file *manifest.File, plan *manifest.Plan, approvedBy string) error {
	_, idx, ok := cfg.FindSite(file.Site)
	if !ok {
		return fmt.Errorf("site not found")
	}
	for _, a := range plan.Actions {
		if a.Direct {
			continue
		}
		switch a.Kind {
		case "attach_cache":
			cfg.Sites[idx].Cache = "valkey"
		case "create_server_db":
			if err := s.applyServerDatabase(cfg, idx, file.Site, file, a.Target, approvedBy); err != nil {
				return err
			}
		case "create_cron":
			for _, c := range file.Cron {
				if c.Name != a.Target {
					continue
				}
				cfg.Sites[idx].Cron = append(cfg.Sites[idx].Cron, cronFromManifest(c))
			}
		case "write_secret":
			if err := s.ensureSecret(file.Site, a.Target); err != nil {
				return err
			}
		case "prune_route":
			cfg.Sites[idx].Routes = filterRoutes(cfg.Sites[idx].Routes, a.Target)
		case "prune_database":
			cfg.Sites[idx].Databases = filterDBs(cfg.Sites[idx].Databases, a.Target)
		case "prune_cache":
			cfg.Sites[idx].Cache = ""
		case "prune_cron":
			cfg.Sites[idx].Cron = filterCron(cfg.Sites[idx].Cron, a.Target)
		case "prune_job":
			cfg.Sites[idx].Jobs = filterJobs(cfg.Sites[idx].Jobs, a.Target)
		}
	}
	if len(file.Env) > 0 || len(file.Databases) > 0 || file.Parent != "" {
		cfg.Sites[idx].EnvFile = s.secretPath(file.Site)
	}
	if err := config.Save(s.configPath(), cfg); err != nil {
		return err
	}
	for _, c := range cfg.Sites[idx].Cron {
		_ = s.installCronJob(cfg.Sites[idx], c)
	}
	if warns := s.applyAppRoutes(cfg, file.Site); len(warns) > 0 {
		return fmt.Errorf("%s", strings.Join(warns, "; "))
	}
	if err := s.writeManifestEnv(cfg, file); err != nil {
		return err
	}
	if len(file.Env) > 0 {
		if site, _, ok := cfg.FindSite(file.Site); ok {
			s.reloadSiteEnvProcesses(site)
		}
	}
	return nil
}

func (s *Server) applyRuntimeError(warnings []string) error {
	if s.HelperSocket == "" {
		return nil
	}
	for _, w := range warnings {
		if strings.HasPrefix(w, "unit ") || strings.HasPrefix(w, "caddy: ") || strings.HasPrefix(w, "node ") {
			return fmt.Errorf("%s", w)
		}
	}
	return nil
}

func (s *Server) applyAppRoutes(cfg *config.Config, siteName string) []string {
	var warnings []string
	site, _, ok := cfg.FindSite(siteName)
	if !ok {
		return []string{"site not found"}
	}
	for _, route := range site.Routes {
		if !route.Enabled || route.Handler != config.RouteHandlerApp {
			continue
		}
		config.NormalizeRoute(&route)
		if route.HasNodeRuntime() && route.Runtime != nil && route.Runtime.Command == "" {
			if err := s.ensureNodeRuntime(route.Runtime.Version); err != nil {
				warnings = append(warnings, "node "+route.Name+": "+err.Error())
			}
		}
		if _, err := s.ensureHTTPBackend(site, route); err != nil {
			warnings = append(warnings, "unit "+route.Name+": "+err.Error())
		}
	}
	if s.CaddyConfigPath != "" {
		if err := s.applyCaddy(cfg); err != nil {
			warnings = append(warnings, "caddy: "+err.Error())
		}
	}
	return warnings
}

func (s *Server) upsertManifestRoute(cfg *config.Config, idx int, route manifest.Route) error {
	want := routeFromManifest(route)
	config.NormalizeRoute(&want)
	existing, existingIdx, exists := cfg.Sites[idx].FindRoute(route.Name)
	if exists {
		config.NormalizeRoute(&existing)
		if existing.Handler == want.Handler {
			merged := mergeManifestRoute(existing, want)
			if reflect.DeepEqual(merged, existing) {
				return nil
			}
			if merged.Handler == config.RouteHandlerApp && routeOwnsRoot(merged) && !routeOwnsRoot(existing) {
				cfg.Sites[idx].Routes = dropStaticRoot(cfg.Sites[idx].Routes, merged.Name)
				_, existingIdx, _ = cfg.Sites[idx].FindRoute(route.Name)
			}
			cfg.Sites[idx].Routes[existingIdx] = merged
			return nil
		}
	}
	if want.Handler == config.RouteHandlerApp {
		port, err := ports.Allocate(cfg)
		if err != nil {
			return err
		}
		want.Port = port
		if routeOwnsRoot(want) {
			cfg.Sites[idx].Routes = dropStaticRoot(cfg.Sites[idx].Routes, want.Name)
			if exists {
				_, existingIdx, exists = cfg.Sites[idx].FindRoute(route.Name)
			}
		}
	} else if exists && existing.Handler == config.RouteHandlerApp {
		_ = s.removeHTTPBackend(cfg.Sites[idx].Name, existing.Name)
	}
	if exists && existingIdx >= 0 {
		cfg.Sites[idx].Routes[existingIdx] = want
		return nil
	}
	cfg.Sites[idx].Routes = append(cfg.Sites[idx].Routes, want)
	return nil
}

// mergeManifestRoute applies the fields webor.yaml owns onto an existing route
// of the same handler. Port, Dir, Persist, and other panel-set fields stay;
// Dir must not move or static files would be served from a different tree.
func mergeManifestRoute(existing, want config.SiteRoute) config.SiteRoute {
	out := existing
	out.Path = want.Path
	out.SpaFallback = want.SpaFallback
	if want.Runtime != nil || !isDefaultBinaryExec(want.Exec) || !isDefaultBinaryExec(existing.Exec) {
		out.Exec = want.Exec
	}
	if want.Runtime == nil {
		out.Runtime = nil
	} else {
		rt := *want.Runtime
		if existing.Runtime != nil {
			rt.Command = existing.Runtime.Command
		}
		out.Runtime = &rt
	}
	return out
}

func routeOwnsRoot(route config.SiteRoute) bool {
	for _, p := range route.RoutePathPrefixes() {
		if p == "/" {
			return true
		}
	}
	return false
}

func dropStaticRoot(routes []config.SiteRoute, keepName string) []config.SiteRoute {
	out := make([]config.SiteRoute, 0, len(routes))
	for _, r := range routes {
		config.NormalizeRoute(&r)
		if strings.EqualFold(r.Name, keepName) {
			out = append(out, r)
			continue
		}
		if r.Handler == config.RouteHandlerStatic && routeOwnsRoot(r) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func routeFromManifest(route manifest.Route) config.SiteRoute {
	if route.Static != "" {
		dir := "public"
		if route.Path != "/" {
			dir = route.Name
		}
		return config.SiteRoute{
			Name: route.Name, Enabled: true, Handler: config.RouteHandlerStatic,
			Path: route.Path, Dir: dir, SpaFallback: route.Spa,
		}
	}
	if route.Runtime == "binary" {
		return config.SiteRoute{
			Name: route.Name, Enabled: true, Handler: config.RouteHandlerApp,
			Path: route.Path, Exec: sites.DefaultAppBinary, WebSocket: true,
		}
	}
	return config.SiteRoute{
		Name: route.Name, Enabled: true, Handler: config.RouteHandlerApp,
		Path: route.Path, Exec: route.Entry, WebSocket: true,
		Runtime: &config.SiteRuntime{Kind: "node", Version: manifest.NodeMajor(route.Node)},
	}
}

func cronFromManifest(c manifest.Cron) config.CronJob {
	job := config.CronJob{Name: c.Name, Schedule: c.Schedule, Exec: "./crons/" + c.Name + "/"}
	if c.Runtime == "binary" {
		job.Exec += sites.DefaultAppBinary
		return job
	}
	job.Exec += c.Entry
	job.Runtime = &config.SiteRuntime{Kind: "node", Version: manifest.NodeMajor(c.Node)}
	return job
}

func jobFromManifest(j manifest.Job) config.Job {
	job := config.Job{Name: j.Name, Exec: "./processes/" + j.Name + "/"}
	if j.Runtime == "binary" {
		job.Exec += sites.DefaultAppBinary
		return job
	}
	job.Exec += j.Entry
	job.Runtime = &config.SiteRuntime{Kind: "node", Version: manifest.NodeMajor(j.Node)}
	return job
}

func (s *Server) applyParentOK(cfg *config.Config, file *manifest.File) error {
	if file.Parent == "" {
		return nil
	}
	parent, _, ok := cfg.FindSite(file.Parent)
	if !ok {
		return fmt.Errorf("parent site %s not found", file.Parent)
	}
	if !parent.CanHaveChildren() {
		return fmt.Errorf("cannot add subdomain under a child site (enable Zone on the parent first)")
	}
	return nil
}

func (s *Server) applyEngineBlocked(file *manifest.File, plan *manifest.Plan) (map[string]any, bool) {
	need := map[string]struct{}{}
	for _, a := range plan.Actions {
		if a.Kind != "create_server_db" {
			continue
		}
		for _, d := range file.Databases {
			if d.Name == a.Target {
				need[d.Engine] = struct{}{}
			}
		}
	}
	for engine := range need {
		st, err := s.engineStatus(engine)
		if err != nil {
			return map[string]any{"ok": false, "code": 1, "error": err.Error()}, true
		}
		if !st.Installed {
			payload := s.engineInstallRequiredPayload(engine, false)
			payload["code"] = 1
			return payload, true
		}
		if !st.Active {
			payload := s.engineInstallRequiredPayload(engine, true)
			payload["code"] = 1
			return payload, true
		}
	}
	return nil, false
}

func (s *Server) applyServerDatabase(cfg *config.Config, idx int, domain string, file *manifest.File, id, approvedBy string) error {
	var engine string
	for _, d := range file.Databases {
		if d.Name == id {
			engine = d.Engine
			break
		}
	}
	if engine == "" {
		return fmt.Errorf("database %s missing from manifest", id)
	}
	if _, exists := cfg.Sites[idx].FindDatabase(id); exists {
		return nil
	}
	approvalID := ""
	if dbengine.NeedsApproval(engine) && s.HelperSocket != "" {
		ap, err := s.approvalStore().Create(ipc.OpEnsureSiteDatabase, map[string]any{
			"domain": domain, "engine": engine, "id": dbengine.NormalizeID(domain, id),
		})
		if err != nil {
			return err
		}
		if err := s.approvalStore().Approve(ap.ID, approvedBy); err != nil {
			return err
		}
		approvalID = ap.ID
	}
	if err := s.siteFS().CreateSiteUser(domain); err != nil {
		return err
	}
	if s.HelperSocket == "" && dbengine.NeedsApproval(engine) && approvalID == "" {
		approvalID = "apply"
	}
	if _, err := s.ensureSiteDatabase(domain, engine, id, approvalID); err != nil {
		return err
	}
	cfg.Sites[idx].Databases = append(cfg.Sites[idx].Databases, config.SiteDatabase{ID: id, Engine: engine})
	s.rebuildDBAdminer()
	return nil
}

func siteRoute(site config.Site, name string) (config.SiteRoute, bool) {
	for _, r := range site.Routes {
		if strings.EqualFold(r.Name, name) {
			return r, true
		}
	}
	return config.SiteRoute{}, false
}

func filterRoutes(in []config.SiteRoute, name string) []config.SiteRoute {
	out := make([]config.SiteRoute, 0, len(in))
	for _, r := range in {
		if strings.EqualFold(r.Name, name) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func filterDBs(in []config.SiteDatabase, id string) []config.SiteDatabase {
	out := make([]config.SiteDatabase, 0, len(in))
	for _, d := range in {
		if d.ID == id {
			continue
		}
		out = append(out, d)
	}
	return out
}

func filterCron(in []config.CronJob, name string) []config.CronJob {
	out := make([]config.CronJob, 0, len(in))
	for _, c := range in {
		if c.Name == name {
			continue
		}
		out = append(out, c)
	}
	return out
}

func filterJobs(in []config.Job, name string) []config.Job {
	out := make([]config.Job, 0, len(in))
	for _, j := range in {
		if j.Name == name {
			continue
		}
		out = append(out, j)
	}
	return out
}

func (s *Server) secretPath(domain string) string {
	return filepath.Join(s.stateDir(), "secrets", strings.ToLower(domain)+".env")
}

func (s *Server) secretNames(domain string) ([]string, error) {
	data, err := os.ReadFile(s.secretPath(domain))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, _, ok := strings.Cut(line, "=")
		if ok && k != "" {
			names = append(names, k)
		}
	}
	return names, nil
}

func (s *Server) ensureSecret(domain, name string) error {
	have, err := s.secretNames(domain)
	if err != nil {
		return err
	}
	for _, k := range have {
		if k == name {
			return nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	path := s.secretPath(domain)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "%s=%s\n", name, hex.EncodeToString(buf))
	return err
}

func (s *Server) handleSetSecret(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if s.applyAuth(r, name) != applyAdmin {
		s.writeJSON(w, 401, map[string]any{"ok": false, "code": 3, "error": "not logged in"})
		return
	}
	var body struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Key) == "" || body.Value == "" {
		s.writeJSON(w, 400, map[string]any{"ok": false, "code": 2, "error": "key and value are required"})
		return
	}
	key := strings.TrimSpace(body.Key)
	err := s.writeEnvValue(name, key, body.Value)
	s.auditSecret(r, "SecretSet", name, map[string]any{"key": key}, err)
	if err != nil {
		s.writeJSON(w, envWriteStatus(err), map[string]any{"ok": false, "code": 2, "error": err.Error()})
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "updated": true})
}
