package config

import (
	"fmt"
	"path/filepath"
	"strings"
)

// NormalizePersistPaths trims, drops blanks, and de-duplicates persist directories.
func NormalizePersistPaths(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	for _, p := range in {
		p = cleanPersistPath(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ValidatePersistPaths rejects absolute paths, "..", and empty entries that are not blank.
func ValidatePersistPaths(in []string) error {
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if err := validateOnePersist(p); err != nil {
			return err
		}
	}
	return nil
}

func validateOnePersist(p string) error {
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return fmt.Errorf("%q must be relative", p)
	}
	clean := cleanPersistPath(p)
	if clean == "" || clean == "." {
		return fmt.Errorf("%q is not a directory", p)
	}
	if strings.Contains(clean, "..") {
		return fmt.Errorf("%q must not contain ..", p)
	}
	return nil
}

// PublicPersist returns kept directories for the static document root.
func (site Site) PublicPersist() []string {
	for i := range site.Routes {
		r := site.Routes[i]
		if !r.Enabled {
			continue
		}
		NormalizeRoute(&r)
		if r.Handler != RouteHandlerStatic {
			continue
		}
		dir := strings.TrimSpace(r.Dir)
		if dir == "" {
			dir = "public"
		}
		if r.Name == "web" || dir == "public" {
			return append([]string{}, r.Persist...)
		}
	}
	return nil
}

func cleanPersistPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(p))
}
