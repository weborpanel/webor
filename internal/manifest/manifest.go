// Package manifest parses webor.yaml, the site contract applied by wbr.
package manifest

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/weborpanel/webor/internal/config"
)

const Version = 1

var (
	envRefRE = regexp.MustCompile(`^\$\{(db\.[a-z][a-z0-9_]*\.url|cache\.url|secret\.[A-Za-z_][A-Za-z0-9_]*)\}$`)
	nameRE   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	dbNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	pathRE   = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)
	cronRE   = regexp.MustCompile(`^(\S+\s+){4}\S+$`)
	hostRE   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

// File is a webor.yaml document.
type File struct {
	Version   int               `yaml:"version" json:"version"`
	Site      string            `yaml:"site" json:"site"`
	Parent    string            `yaml:"parent,omitempty" json:"parent,omitempty"`
	Routes    []Route           `yaml:"routes,omitempty" json:"routes,omitempty"`
	Databases []Database        `yaml:"databases,omitempty" json:"databases,omitempty"`
	Cache     *Cache            `yaml:"cache,omitempty" json:"cache,omitempty"`
	Cron      []Cron            `yaml:"cron,omitempty" json:"cron,omitempty"`
	Jobs      []Job             `yaml:"jobs,omitempty" json:"jobs,omitempty"`
	Env       map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
}

// Route is one serving path.
type Route struct {
	Name    string `yaml:"name" json:"name"`
	Path    string `yaml:"path" json:"path"`
	Runtime string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Node    string `yaml:"node,omitempty" json:"node,omitempty"`
	Entry   string `yaml:"entry,omitempty" json:"entry,omitempty"`
	Root    string `yaml:"root,omitempty" json:"root,omitempty"`
	Static  string `yaml:"static,omitempty" json:"static,omitempty"`
	Spa     bool   `yaml:"spa,omitempty" json:"spa,omitempty"`
}

// Database is a site database.
type Database struct {
	Name   string `yaml:"name" json:"name"`
	Engine string `yaml:"engine" json:"engine"`
}

// Cache is a shared cache attachment.
type Cache struct {
	Engine string `yaml:"engine" json:"engine"`
}

// Cron is a oneshot. Empty schedule means Run now only.
type Cron struct {
	Name     string `yaml:"name" json:"name"`
	Schedule string `yaml:"schedule,omitempty" json:"schedule,omitempty"`
	Runtime  string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Node     string `yaml:"node,omitempty" json:"node,omitempty"`
	Entry    string `yaml:"entry" json:"entry"`
	Root     string `yaml:"root,omitempty" json:"root,omitempty"`
}

// Job is a long-running process (worker).
type Job struct {
	Name    string `yaml:"name" json:"name"`
	Runtime string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Node    string `yaml:"node,omitempty" json:"node,omitempty"`
	Entry   string `yaml:"entry" json:"entry"`
	Root    string `yaml:"root,omitempty" json:"root,omitempty"`
}

// Parse unmarshals and validates a webor.yaml document.
func Parse(data []byte) (*File, error) {
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse webor.yaml: %w", err)
	}
	if err := f.Normalize(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Normalize trims fields, sorts collections, and validates.
func (f *File) Normalize() error {
	if f.Version != Version {
		return fmt.Errorf("unsupported manifest version %d (want %d)", f.Version, Version)
	}
	f.Site = strings.ToLower(strings.TrimSpace(f.Site))
	if f.Site == "" || strings.Contains(f.Site, " ") {
		return fmt.Errorf("site is required")
	}
	f.Parent = strings.ToLower(strings.TrimSpace(f.Parent))
	if f.Parent != "" {
		if f.Parent == f.Site {
			return fmt.Errorf("parent: cannot reference self")
		}
		if !hostRE.MatchString(f.Parent) {
			return fmt.Errorf("parent: invalid hostname")
		}
		if len(f.Databases) > 0 {
			return fmt.Errorf("child sites cannot declare databases (use parent)")
		}
		if f.Cache != nil {
			return fmt.Errorf("child sites cannot declare cache (use parent)")
		}
	}
	for i := range f.Routes {
		r := &f.Routes[i]
		r.Name = strings.ToLower(strings.TrimSpace(r.Name))
		r.Path = strings.TrimSpace(r.Path)
		r.Runtime = strings.ToLower(strings.TrimSpace(r.Runtime))
		r.Node = strings.TrimPrefix(strings.TrimSpace(r.Node), "v")
		r.Entry = strings.TrimSpace(r.Entry)
		r.Root = strings.Trim(strings.TrimSpace(r.Root), "/")
		r.Static = strings.Trim(strings.TrimSpace(r.Static), "/")
		if err := config.ValidateRouteName(r.Name); err != nil {
			return fmt.Errorf("routes[%d]: %w", i, err)
		}
		if r.Path == "" || !pathRE.MatchString(r.Path) {
			return fmt.Errorf("routes[%d]: path must start with /", i)
		}
		if strings.Contains(r.Root, "..") || strings.Contains(r.Static, "..") || strings.Contains(r.Entry, "..") {
			return fmt.Errorf("routes[%d]: root, static, and entry must stay inside the repo", i)
		}
		switch {
		case r.Static != "" && r.Runtime == "":
			r.Entry = ""
			r.Node = ""
		case r.Runtime == "node" && r.Static == "":
			if err := normalizeNode("routes", i, &r.Node, r.Entry); err != nil {
				return err
			}
		case r.Runtime == "binary" && r.Static == "":
			if r.Entry == "" {
				return fmt.Errorf("routes[%d]: binary entry is required", i)
			}
			r.Node = ""
		default:
			return fmt.Errorf("routes[%d]: set static, runtime node, or runtime binary", i)
		}
	}
	for i := range f.Databases {
		d := &f.Databases[i]
		d.Name = strings.ToLower(strings.TrimSpace(d.Name))
		d.Engine = strings.ToLower(strings.TrimSpace(d.Engine))
		if !dbNameRE.MatchString(d.Name) {
			return fmt.Errorf("databases[%d]: name must match %s", i, dbNameRE.String())
		}
		switch d.Engine {
		case "sqlite", "postgres", "mariadb":
		default:
			return fmt.Errorf("databases[%d]: engine must be sqlite, postgres, or mariadb", i)
		}
	}
	if f.Cache != nil {
		f.Cache.Engine = strings.ToLower(strings.TrimSpace(f.Cache.Engine))
		if f.Cache.Engine != "valkey" {
			return fmt.Errorf("cache.engine must be valkey")
		}
	}
	for i := range f.Cron {
		c := &f.Cron[i]
		if err := normalizeTask("cron", i, &c.Name, &c.Runtime, &c.Node, &c.Entry, &c.Root); err != nil {
			return err
		}
		c.Schedule = strings.TrimSpace(c.Schedule)
		if c.Schedule != "" && !cronRE.MatchString(c.Schedule) {
			return fmt.Errorf("cron[%d]: schedule must have 5 fields", i)
		}
	}
	for i := range f.Jobs {
		j := &f.Jobs[i]
		if err := normalizeTask("jobs", i, &j.Name, &j.Runtime, &j.Node, &j.Entry, &j.Root); err != nil {
			return err
		}
	}
	for k, v := range f.Env {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "=\n ") {
			return fmt.Errorf("env %q: name is invalid", k)
		}
		if !envRefRE.MatchString(strings.TrimSpace(v)) {
			return fmt.Errorf("env %s: value must be ${db.NAME.url}, ${cache.url}, or ${secret.NAME}", k)
		}
		f.Env[k] = strings.TrimSpace(v)
	}
	sort.Slice(f.Routes, func(i, j int) bool { return f.Routes[i].Name < f.Routes[j].Name })
	sort.Slice(f.Databases, func(i, j int) bool { return f.Databases[i].Name < f.Databases[j].Name })
	sort.Slice(f.Cron, func(i, j int) bool { return f.Cron[i].Name < f.Cron[j].Name })
	sort.Slice(f.Jobs, func(i, j int) bool { return f.Jobs[i].Name < f.Jobs[j].Name })
	return nil
}

func normalizeNode(kind string, i int, node *string, entry string) error {
	if entry == "" {
		return fmt.Errorf("%s[%d]: node entry is required", kind, i)
	}
	if *node == "" {
		*node = "22"
	}
	if *node != "20" && *node != "22" && *node != "24" && !strings.HasPrefix(*node, "20.") && !strings.HasPrefix(*node, "22.") && !strings.HasPrefix(*node, "24.") {
		return fmt.Errorf("%s[%d]: node must be 20, 22, or 24", kind, i)
	}
	return nil
}

func normalizeTask(kind string, i int, name, runtime, node, entry, root *string) error {
	*name = strings.ToLower(strings.TrimSpace(*name))
	*runtime = strings.ToLower(strings.TrimSpace(*runtime))
	*node = strings.TrimPrefix(strings.TrimSpace(*node), "v")
	*entry = strings.TrimSpace(*entry)
	*root = strings.Trim(strings.TrimSpace(*root), "/")
	if !nameRE.MatchString(*name) {
		return fmt.Errorf("%s[%d]: name is required", kind, i)
	}
	if *runtime == "" {
		*runtime = "node"
	}
	switch *runtime {
	case "node":
		if err := normalizeNode(kind, i, node, *entry); err != nil {
			return err
		}
	case "binary":
		if *entry == "" {
			return fmt.Errorf("%s[%d]: binary entry is required", kind, i)
		}
		*node = ""
	default:
		return fmt.Errorf("%s[%d]: runtime must be node or binary", kind, i)
	}
	if strings.Contains(*root, "..") || strings.Contains(*entry, "..") {
		return fmt.Errorf("%s[%d]: entry must stay inside the repo", kind, i)
	}
	return nil
}

// SecretNames returns ${secret.NAME} names referenced by env.
func (f *File) SecretNames() []string {
	var out []string
	for _, v := range f.Env {
		const p = "${secret."
		if strings.HasPrefix(v, p) && strings.HasSuffix(v, "}") {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(v, p), "}"))
		}
	}
	sort.Strings(out)
	return out
}

// NeedsServerDB reports whether the manifest asks for Postgres or MariaDB.
func (f *File) NeedsServerDB() bool {
	for _, d := range f.Databases {
		if d.Engine == "postgres" || d.Engine == "mariadb" {
			return true
		}
	}
	return false
}
