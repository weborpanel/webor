package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
)

// ApplyOp is the helper approval operation for a privileged manifest apply.
const ApplyOp = "ApplyManifest"

// State is the server slice included in the plan hash. Names only, no timestamps.
type State struct {
	Exists    bool         `json:"exists"`
	Routes    []StateRoute `json:"routes"`
	Databases []string     `json:"databases"`
	Cache     string       `json:"cache"`
	Cron      []string     `json:"cron"`
	Jobs      []string     `json:"jobs"`
}

// StateRoute is one existing serving path. Spa applies to static routes;
// Runtime, Node (major), and Entry apply to app routes. Entry is empty for
// binary routes that run the default release binary.
type StateRoute struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Handler string `json:"handler"`
	Spa     bool   `json:"spa,omitempty"`
	Runtime string `json:"runtime,omitempty"`
	Node    string `json:"node,omitempty"`
	Entry   string `json:"entry,omitempty"`
}

// Action is one change the apply will make.
type Action struct {
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Target  string `json:"target,omitempty"`
	Direct  bool   `json:"direct"`
}

// Plan is the diff of a manifest against server state.
type Plan struct {
	Hash       string   `json:"hash"`
	Actions    []Action `json:"actions"`
	Kept       []string `json:"kept,omitempty"`
	Privileged bool     `json:"privileged"`
}

// HashDoc is the canonical document hashed for exit 12.
type HashDoc struct {
	Manifest *File `json:"manifest"`
	Server   State `json:"server"`
}

// NormalizeState sorts slices so the hash does not depend on config order.
func NormalizeState(st State) State {
	if st.Routes == nil {
		st.Routes = []StateRoute{}
	}
	if st.Databases == nil {
		st.Databases = []string{}
	}
	if st.Cron == nil {
		st.Cron = []string{}
	}
	if st.Jobs == nil {
		st.Jobs = []string{}
	}
	sort.Slice(st.Routes, func(i, j int) bool {
		if st.Routes[i].Name == st.Routes[j].Name {
			return st.Routes[i].Path < st.Routes[j].Path
		}
		return st.Routes[i].Name < st.Routes[j].Name
	})
	sort.Strings(st.Databases)
	sort.Strings(st.Cron)
	sort.Strings(st.Jobs)
	st.Cache = strings.ToLower(strings.TrimSpace(st.Cache))
	return st
}

// Hash is sha256 of canonical JSON for the manifest and server state.
func Hash(f *File, st State) (string, error) {
	doc := HashDoc{Manifest: f, Server: NormalizeState(st)}
	raw, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func routeHandler(r Route) string {
	if r.Static != "" {
		return "static"
	}
	return "app"
}

func routeKind(r Route) string {
	if r.Static != "" {
		return "static"
	}
	if r.Runtime == "binary" {
		return "binary"
	}
	return "node"
}

// NodeMajor returns the major part of a Node version ("22.14.0" -> "22").
func NodeMajor(v string) string {
	if i := strings.IndexByte(v, '.'); i > 0 {
		return v[:i]
	}
	return v
}

func routeSpec(r Route) StateRoute {
	path := r.Path
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	s := StateRoute{Name: r.Name, Path: path, Handler: routeHandler(r)}
	switch routeKind(r) {
	case "static":
		s.Spa = r.Spa
	case "binary":
		s.Runtime = "binary"
	default:
		s.Runtime = "node"
		s.Node = NodeMajor(r.Node)
		s.Entry = r.Entry
	}
	return s
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func orNone(s string) string {
	if s == "" {
		return "(default)"
	}
	return s
}

// routeChanges lists field changes between two routes with the same handler.
func routeChanges(have, want StateRoute) []string {
	var out []string
	if have.Path != want.Path {
		out = append(out, "path "+orNone(have.Path)+" -> "+want.Path)
	}
	if have.Spa != want.Spa {
		out = append(out, "spa "+onOff(have.Spa)+" -> "+onOff(want.Spa))
	}
	if have.Runtime != want.Runtime {
		out = append(out, "runtime "+orNone(have.Runtime)+" -> "+want.Runtime)
	}
	if have.Node != want.Node {
		out = append(out, "node "+orNone(have.Node)+" -> "+orNone(want.Node))
	}
	if have.Entry != want.Entry {
		out = append(out, "entry "+orNone(have.Entry)+" -> "+orNone(want.Entry))
	}
	return out
}

// ShortHash is the first 12 hex chars shown to the operator.
func ShortHash(full string) string {
	if len(full) > 12 {
		return full[:12]
	}
	return full
}

// Build diffs the manifest against state. presentSecrets lists secret names
// already stored; those names are not part of the plan hash. prune adds detach
// actions and never describes deleting files.
func Build(f *File, st State, presentSecrets []string, prune bool) (*Plan, error) {
	st = NormalizeState(st)
	h, err := Hash(f, st)
	if err != nil {
		return nil, err
	}
	p := &Plan{Hash: h, Actions: []Action{}}
	if !st.Exists {
		p.Actions = append(p.Actions, Action{Kind: "create_site", Summary: "create site " + f.Site, Target: f.Site, Direct: true})
	}
	haveRoute := map[string]StateRoute{}
	for _, r := range st.Routes {
		haveRoute[r.Name] = r
	}
	wantRoute := map[string]struct{}{}
	for _, r := range f.Routes {
		wantRoute[r.Name] = struct{}{}
		wantHandler := routeHandler(r)
		if have, ok := haveRoute[r.Name]; ok {
			if strings.EqualFold(have.Handler, wantHandler) {
				if diffs := routeChanges(have, routeSpec(r)); len(diffs) > 0 {
					p.Actions = append(p.Actions, Action{
						Kind: "update_route", Summary: "update path " + r.Name + ": " + strings.Join(diffs, ", "),
						Target: r.Name, Direct: true,
					})
				}
				continue
			}
			p.Actions = append(p.Actions, Action{
				Kind: "replace_route", Summary: "replace " + have.Handler + " path " + r.Name + " with " + routeKind(r) + " path at " + r.Path,
				Target: r.Name, Direct: true,
			})
			continue
		}
		switch {
		case r.Static != "":
			p.Actions = append(p.Actions, Action{Kind: "create_route", Summary: "add static path " + r.Name + " at " + r.Path, Target: r.Name, Direct: true})
		case r.Runtime == "binary":
			p.Actions = append(p.Actions, Action{Kind: "create_route", Summary: "add binary path " + r.Name + " at " + r.Path, Target: r.Name, Direct: true})
		default:
			p.Actions = append(p.Actions, Action{Kind: "create_route", Summary: "add node path " + r.Name + " at " + r.Path, Target: r.Name, Direct: true})
		}
	}
	haveDB := map[string]struct{}{}
	for _, id := range st.Databases {
		haveDB[id] = struct{}{}
	}
	wantDB := map[string]struct{}{}
	for _, d := range f.Databases {
		wantDB[d.Name] = struct{}{}
		if _, ok := haveDB[d.Name]; ok {
			continue
		}
		switch d.Engine {
		case "postgres", "mariadb":
			p.Actions = append(p.Actions, Action{Kind: "create_server_db", Summary: "create " + d.Engine + " database " + d.Name, Target: d.Name, Direct: false})
		default:
			p.Actions = append(p.Actions, Action{Kind: "create_sqlite", Summary: "create sqlite database " + d.Name, Target: d.Name, Direct: true})
		}
	}
	if f.Cache != nil && f.Cache.Engine == "valkey" && st.Cache != "valkey" {
		p.Actions = append(p.Actions, Action{Kind: "attach_cache", Summary: "create Valkey", Target: "valkey", Direct: false})
	}
	haveCron := map[string]struct{}{}
	for _, name := range st.Cron {
		haveCron[name] = struct{}{}
	}
	wantCron := map[string]struct{}{}
	for _, c := range f.Cron {
		wantCron[c.Name] = struct{}{}
		if _, ok := haveCron[c.Name]; ok {
			continue
		}
		summary := "add cron " + c.Name
		if c.Schedule != "" {
			summary += " at " + c.Schedule
		} else {
			summary += " (run now only)"
		}
		p.Actions = append(p.Actions, Action{Kind: "create_cron", Summary: summary, Target: c.Name, Direct: false})
	}
	haveJob := map[string]struct{}{}
	for _, name := range st.Jobs {
		haveJob[name] = struct{}{}
	}
	wantJob := map[string]struct{}{}
	for _, j := range f.Jobs {
		wantJob[j.Name] = struct{}{}
		if _, ok := haveJob[j.Name]; ok {
			continue
		}
		p.Actions = append(p.Actions, Action{Kind: "create_job", Summary: "add process " + j.Name, Target: j.Name, Direct: true})
	}
	haveSecret := map[string]struct{}{}
	for _, name := range presentSecrets {
		haveSecret[name] = struct{}{}
	}
	for _, name := range f.SecretNames() {
		if _, ok := haveSecret[name]; ok {
			continue
		}
		p.Actions = append(p.Actions, Action{Kind: "write_secret", Summary: "generate secret " + name, Target: name, Direct: false})
	}
	if prune {
		for _, r := range st.Routes {
			if _, ok := wantRoute[r.Name]; ok {
				continue
			}
			p.Actions = append(p.Actions, Action{Kind: "prune_route", Summary: "detach route " + r.Name + " (files stay)", Target: r.Name, Direct: false})
		}
		for id := range haveDB {
			if _, ok := wantDB[id]; ok {
				continue
			}
			p.Actions = append(p.Actions, Action{Kind: "prune_database", Summary: "detach database " + id + " (file stays)", Target: id, Direct: false})
		}
		if st.Cache == "valkey" && (f.Cache == nil || f.Cache.Engine == "") {
			p.Actions = append(p.Actions, Action{Kind: "prune_cache", Summary: "detach Valkey (keys stay)", Target: "valkey", Direct: false})
		}
		for name := range haveCron {
			if _, ok := wantCron[name]; ok {
				continue
			}
			p.Actions = append(p.Actions, Action{Kind: "prune_cron", Summary: "detach cron " + name + " (files stay)", Target: name, Direct: false})
		}
		for name := range haveJob {
			if _, ok := wantJob[name]; ok {
				continue
			}
			p.Actions = append(p.Actions, Action{Kind: "prune_job", Summary: "detach process " + name + " (files stay)", Target: name, Direct: false})
		}
	} else {
		for _, r := range st.Routes {
			if _, ok := wantRoute[r.Name]; !ok {
				p.Kept = append(p.Kept, "keep route "+r.Name)
			}
		}
		for id := range haveDB {
			if _, ok := wantDB[id]; !ok {
				p.Kept = append(p.Kept, "keep database "+id)
			}
		}
		if st.Cache == "valkey" && (f.Cache == nil || f.Cache.Engine == "") {
			p.Kept = append(p.Kept, "keep Valkey")
		}
		for name := range haveCron {
			if _, ok := wantCron[name]; !ok {
				p.Kept = append(p.Kept, "keep cron "+name)
			}
		}
		for name := range haveJob {
			if _, ok := wantJob[name]; !ok {
				p.Kept = append(p.Kept, "keep process "+name)
			}
		}
		sort.Strings(p.Kept)
	}
	for _, a := range p.Actions {
		if !a.Direct {
			p.Privileged = true
			break
		}
	}
	return p, nil
}

// PrivilegedLines returns the plain sentences root confirms.
func (p *Plan) PrivilegedLines() []string {
	var lines []string
	for _, a := range p.Actions {
		if !a.Direct {
			lines = append(lines, a.Summary)
		}
	}
	return lines
}
