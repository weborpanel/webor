// Package manifest parses webor.yaml, the site contract applied by wbr.
package manifest

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const Version = 1

var (
	envRefRE = regexp.MustCompile(`^\$\{(db\.[a-z][a-z0-9_]*\.url|cache\.url|secret\.[A-Za-z_][A-Za-z0-9_]*)\}$`)
	nameRE   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	dbNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	pathRE   = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)
	cronRE   = regexp.MustCompile(`^(\S+\s+){4}\S+$`)
)

// File is a webor.yaml document.
type File struct {
	Version   int               `yaml:"version" json:"version"`
	Site      string            `yaml:"site" json:"site"`
	Routes    []Route           `yaml:"routes,omitempty" json:"routes,omitempty"`
	Databases []Database        `yaml:"databases,omitempty" json:"databases,omitempty"`
	Cache     *Cache            `yaml:"cache,omitempty" json:"cache,omitempty"`
	Cron      []Cron            `yaml:"cron,omitempty" json:"cron,omitempty"`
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

// Database is a site database. This slice accepts sqlite only.
type Database struct {
	Name   string `yaml:"name" json:"name"`
	Engine string `yaml:"engine" json:"engine"`
}

// Cache is a shared cache attachment.
type Cache struct {
	Engine string `yaml:"engine" json:"engine"`
}

// Cron is a scheduled oneshot.
type Cron struct {
	Name     string `yaml:"name" json:"name"`
	Schedule string `yaml:"schedule" json:"schedule"`
	Runtime  string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Node     string `yaml:"node,omitempty" json:"node,omitempty"`
	Entry    string `yaml:"entry" json:"entry"`
	Root     string `yaml:"root,omitempty" json:"root,omitempty"`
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
	for i := range f.Routes {
		r := &f.Routes[i]
		r.Name = strings.ToLower(strings.TrimSpace(r.Name))
		r.Path = strings.TrimSpace(r.Path)
		r.Runtime = strings.ToLower(strings.TrimSpace(r.Runtime))
		r.Node = strings.TrimPrefix(strings.TrimSpace(r.Node), "v")
		r.Entry = strings.TrimSpace(r.Entry)
		r.Root = strings.Trim(strings.TrimSpace(r.Root), "/")
		r.Static = strings.Trim(strings.TrimSpace(r.Static), "/")
		if r.Name == "" || !nameRE.MatchString(r.Name) {
			return fmt.Errorf("routes[%d]: name must match %s", i, nameRE.String())
		}
		if r.Path == "" || !pathRE.MatchString(r.Path) {
			return fmt.Errorf("routes[%d]: path must start with /", i)
		}
		if strings.Contains(r.Root, "..") || strings.Contains(r.Static, "..") {
			return fmt.Errorf("routes[%d]: root and static must stay inside the repo", i)
		}
		switch {
		case r.Static != "" && r.Runtime == "":
			r.Entry = ""
			r.Node = ""
		case r.Runtime == "node" && r.Static == "":
			if r.Entry == "" {
				return fmt.Errorf("routes[%d]: node entry is required", i)
			}
			if r.Node == "" {
				r.Node = "22"
			}
			if r.Node != "20" && r.Node != "22" && r.Node != "24" && !strings.HasPrefix(r.Node, "20.") && !strings.HasPrefix(r.Node, "22.") && !strings.HasPrefix(r.Node, "24.") {
				return fmt.Errorf("routes[%d]: node must be 20, 22, or 24", i)
			}
		default:
			return fmt.Errorf("routes[%d]: set static or runtime node, not both", i)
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
		case "sqlite":
		case "postgres", "mariadb":
			return fmt.Errorf("databases[%d]: %s is out of scope for webor.yaml; use sqlite or add it in the panel", i, d.Engine)
		default:
			return fmt.Errorf("databases[%d]: engine must be sqlite", i)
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
		c.Name = strings.ToLower(strings.TrimSpace(c.Name))
		c.Schedule = strings.TrimSpace(c.Schedule)
		c.Runtime = strings.ToLower(strings.TrimSpace(c.Runtime))
		c.Node = strings.TrimPrefix(strings.TrimSpace(c.Node), "v")
		c.Entry = strings.TrimSpace(c.Entry)
		c.Root = strings.Trim(strings.TrimSpace(c.Root), "/")
		if !nameRE.MatchString(c.Name) {
			return fmt.Errorf("cron[%d]: name is required", i)
		}
		if !cronRE.MatchString(c.Schedule) {
			return fmt.Errorf("cron[%d]: schedule must have 5 fields", i)
		}
		if c.Runtime != "node" || c.Entry == "" {
			return fmt.Errorf("cron[%d]: runtime node and entry are required", i)
		}
		if c.Node == "" {
			c.Node = "22"
		}
		if strings.Contains(c.Root, "..") || strings.Contains(c.Entry, "..") {
			return fmt.Errorf("cron[%d]: entry must stay inside the repo", i)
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
