package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/weborpanel/webor/internal/distro"
	"github.com/weborpanel/webor/internal/ipc"
	"github.com/weborpanel/webor/internal/providers/dbengine"
)

// Package installs run apt/dnf on the helper; they can take minutes, so the
// install request returns at once and the UI polls GET /api/engines.
const engineInstallIPCTimeout = 20 * time.Minute

const engineValkey = "valkey"

type engineSiteUse struct {
	Site string   `json:"site"`
	IDs  []string `json:"ids,omitempty"`
}

type engineView struct {
	Engine       string          `json:"engine"`
	Label        string          `json:"label"`
	Kind         string          `json:"kind"` // database | cache
	Builtin      bool            `json:"builtin,omitempty"`
	Installed    bool            `json:"installed"`
	Active       bool            `json:"active"`
	Version      string          `json:"version,omitempty"`
	Unit         string          `json:"unit,omitempty"`
	Message      string          `json:"message,omitempty"`
	Installing   bool            `json:"installing,omitempty"`
	InstallError string          `json:"install_error,omitempty"`
	InstallHint  string          `json:"install_hint,omitempty"`
	StartHint    string          `json:"start_hint,omitempty"`
	Sites        []engineSiteUse `json:"sites"`
}

type engineInstallState struct {
	installing bool
	err        string
}

func (s *Server) mountEngineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/engines", s.handleListEngines)
	mux.HandleFunc("POST /api/engines/{engine}/install", s.handleInstallEngine)
}

func engineInstallOp(engine string) string {
	switch engine {
	case dbengine.Postgres:
		return ipc.OpInstallPostgres
	case dbengine.MariaDB:
		return ipc.OpInstallMariaDB
	case engineValkey:
		return ipc.OpInstallValkey
	}
	return ""
}

func (s *Server) installState(engine string) engineInstallState {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if st, ok := s.engineInstalls[engine]; ok {
		return *st
	}
	return engineInstallState{}
}

// beginInstall marks engine as installing unless an install is already running.
func (s *Server) beginInstall(engine string) bool {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if st, ok := s.engineInstalls[engine]; ok && st.installing {
		return false
	}
	if s.engineInstalls == nil {
		s.engineInstalls = map[string]*engineInstallState{}
	}
	s.engineInstalls[engine] = &engineInstallState{installing: true}
	return true
}

func (s *Server) setInstallState(engine string, st engineInstallState) {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.engineInstalls == nil {
		s.engineInstalls = map[string]*engineInstallState{}
	}
	s.engineInstalls[engine] = &st
}

// engineServiceStatus asks the helper for one managed engine's status.
func (s *Server) engineServiceStatus(engine string) (engineView, error) {
	v := engineView{Engine: engine}
	switch engine {
	case dbengine.Postgres:
		st, err := s.postgresStatus()
		if err != nil || st == nil {
			return v, err
		}
		v.Installed, v.Active, v.Version, v.Unit, v.Message = st.Installed, st.Active, st.Version, st.Unit, st.Message
	case dbengine.MariaDB:
		st, err := s.mariaDBStatus()
		if err != nil || st == nil {
			return v, err
		}
		v.Installed, v.Active, v.Version, v.Unit, v.Message = st.Installed, st.Active, st.Version, st.Unit, st.Message
	case engineValkey:
		st, err := s.valkeyStatus()
		if err != nil || st == nil {
			return v, err
		}
		v.Installed, v.Active, v.Version, v.Unit, v.Message = st.Installed, st.Active, st.Version, st.Unit, st.Message
	}
	return v, nil
}

func (s *Server) handleListEngines(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	sitesMu.Lock()
	cfg, err := s.loadOrEmptyConfig()
	sitesMu.Unlock()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}

	uses := map[string]map[string][]string{}
	addUse := func(engine, site, id string) {
		if uses[engine] == nil {
			uses[engine] = map[string][]string{}
		}
		ids := uses[engine][site]
		if id != "" {
			ids = append(ids, id)
		}
		uses[engine][site] = ids
	}
	for _, site := range cfg.Sites {
		for _, db := range site.Databases {
			engine, err := dbengine.Normalize(db.Engine)
			if err != nil {
				continue
			}
			addUse(engine, site.Name, db.ID)
		}
		if strings.TrimSpace(site.Cache) != "" {
			addUse(engineValkey, site.Name, "")
		}
	}
	sitesFor := func(engine string) []engineSiteUse {
		out := []engineSiteUse{}
		for site, ids := range uses[engine] {
			sort.Strings(ids)
			out = append(out, engineSiteUse{Site: site, IDs: ids})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Site < out[j].Site })
		return out
	}

	info := distro.Detect()
	managed := []struct {
		engine, label, kind, install, start string
	}{
		{dbengine.Postgres, "PostgreSQL", "database", info.InstallHintPostgres(), info.StartHintPostgres()},
		{dbengine.MariaDB, "MariaDB", "database", info.InstallHintMariaDB(), info.StartHintMariaDB()},
		{engineValkey, "Valkey", "cache", info.InstallHintValkey(), info.StartHintValkey()},
	}
	views := make([]engineView, len(managed))
	var wg sync.WaitGroup
	for i, m := range managed {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := s.engineServiceStatus(m.engine)
			if err != nil {
				v.Message = err.Error()
			}
			v.Engine, v.Label, v.Kind = m.engine, m.label, m.kind
			v.InstallHint, v.StartHint = m.install, m.start
			st := s.installState(m.engine)
			v.Installing, v.InstallError = st.installing, st.err
			v.Sites = sitesFor(m.engine)
			views[i] = v
		}()
	}
	wg.Wait()
	views = append(views, engineView{
		Engine: dbengine.SQLite, Label: "SQLite", Kind: "database", Builtin: true,
		Installed: true, Active: true, Message: "built in; one file per database",
		Sites: sitesFor(dbengine.SQLite),
	})
	s.writeJSON(w, 200, map[string]any{"ok": true, "os": info.Pretty, "engines": views})
}

func (s *Server) handleInstallEngine(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	engine := strings.ToLower(strings.TrimSpace(r.PathValue("engine")))
	op := engineInstallOp(engine)
	if op == "" {
		s.writeErr(w, 400, "engine must be postgres, mariadb, or valkey")
		return
	}
	var body struct {
		ApprovalID string `json:"approval_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		s.writeErr(w, 400, "invalid json")
		return
	}
	if s.installState(engine).installing {
		s.writeErr(w, 409, engine+" install is already running")
		return
	}
	st, err := s.engineServiceStatus(engine)
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	if st.Installed && st.Active {
		s.writeJSON(w, 200, map[string]any{"ok": true, "already_installed": true})
		return
	}
	approvalID := strings.TrimSpace(body.ApprovalID)
	if approvalID == "" {
		s.writeJSON(w, 403, map[string]any{
			"ok":                 false,
			"error":              engine + " install requires approval",
			"approval_required":  true,
			"approval_operation": op,
			"approval_args":      map[string]string{},
			"hint":               "Root approval required to install and start " + engine,
		})
		return
	}
	if !s.beginInstall(engine) {
		s.writeErr(w, 409, engine+" install is already running")
		return
	}
	go func() {
		next := engineInstallState{}
		if err := s.installEngine(engine, approvalID); err != nil {
			next.err = err.Error()
		}
		s.setInstallState(engine, next)
	}()
	s.writeJSON(w, 202, map[string]any{"ok": true, "installing": true})
}

func (s *Server) installEngine(engine, approvalID string) error {
	op := engineInstallOp(engine)
	if s.HelperSocket != "" {
		return s.helperJSON(op, map[string]string{"approval_id": approvalID}, nil, engineInstallIPCTimeout)
	}
	switch engine {
	case dbengine.Postgres:
		return s.ops().InstallPostgres()
	case dbengine.MariaDB:
		return s.ops().InstallMariaDB()
	default:
		return s.ops().InstallValkey()
	}
}
