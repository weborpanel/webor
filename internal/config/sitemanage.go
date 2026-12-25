package config

import (
	"fmt"
	"strings"
)

// SiteManage is dashboard-granted site-manage policy for a caller or zone.
type SiteManage struct {
	// ProxyTargets lists sites this caller may reverse-proxy new hostnames to.
	// Empty means serve=proxy may target only the caller itself.
	ProxyTargets []string `yaml:"proxy_targets,omitempty"`
	// ReservedLabels are extra DNS labels AddSubdomain must reject under this zone.
	ReservedLabels []string `yaml:"reserved_labels,omitempty"`
}

// DefaultReservedLabels are hostnames a tenant manager must not claim.
var DefaultReservedLabels = []string{
	"www", "guest", "api", "app", "admin", "panel", "mail", "status", "newdev",
}

// IsProxyOnly reports a site whose enabled app routes are all exec:upstream
// reverse proxies (no local unit, no Linux user required).
func IsProxyOnly(s Site) bool {
	if s.Type != SiteTypeStatic && s.Type != "" {
		return false
	}
	cp := s
	NormalizeSiteRoutes(&cp)
	apps := cp.AppRoutes()
	if len(apps) == 0 {
		return false
	}
	for _, r := range apps {
		if !IsUpstreamRoute(r) {
			return false
		}
	}
	return true
}

func normalizeHostList(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, raw := range in {
		h := strings.ToLower(strings.TrimSpace(raw))
		if h == "" {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out
}

func normalizeLabelList(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, raw := range in {
		h := strings.ToLower(strings.TrimSpace(raw))
		if h == "" {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out
}

// NormalizeSiteManage trims and lowercases site_manage lists.
func NormalizeSiteManage(s *Site) {
	if s == nil || s.SiteManage == nil {
		return
	}
	s.SiteManage.ProxyTargets = normalizeHostList(s.SiteManage.ProxyTargets)
	s.SiteManage.ReservedLabels = normalizeLabelList(s.SiteManage.ReservedLabels)
	if len(s.SiteManage.ProxyTargets) == 0 && len(s.SiteManage.ReservedLabels) == 0 {
		s.SiteManage = nil
	}
}

func (s Site) proxyTargets() []string {
	if s.SiteManage == nil {
		return nil
	}
	return s.SiteManage.ProxyTargets
}

func (s Site) reservedLabels() []string {
	if s.SiteManage == nil {
		return nil
	}
	return s.SiteManage.ReservedLabels
}

// AllowsProxyTarget reports whether caller may reverse-proxy a new hostname to target.
// The caller itself is always allowed. Other sites must be listed in proxy_targets.
func (c *Config) AllowsProxyTarget(caller, target string) bool {
	caller = strings.ToLower(strings.TrimSpace(caller))
	target = strings.ToLower(strings.TrimSpace(target))
	if caller == "" || target == "" {
		return false
	}
	if caller == target {
		return true
	}
	cs, _, ok := c.FindSite(caller)
	if !ok {
		return false
	}
	for _, t := range cs.proxyTargets() {
		if t == target {
			return true
		}
	}
	return false
}

// ReservedLabel reports whether label is blocked for AddSubdomain under zoneRoot.
func (c *Config) ReservedLabel(zoneRoot, caller, label string) bool {
	label = strings.ToLower(strings.TrimSpace(label))
	if label == "" {
		return true
	}
	for _, d := range DefaultReservedLabels {
		if d == label {
			return true
		}
	}
	zoneRoot = strings.ToLower(strings.TrimSpace(zoneRoot))
	if zs, _, ok := c.FindSite(zoneRoot); ok {
		for _, d := range zs.reservedLabels() {
			if d == label {
				return true
			}
		}
		for _, child := range c.ChildrenOf(zoneRoot) {
			childLabel := strings.TrimSuffix(strings.ToLower(child.Name), "."+zoneRoot)
			if childLabel == label && !strings.Contains(childLabel, ".") {
				return true
			}
		}
	}
	if cs, _, ok := c.FindSite(caller); ok {
		for _, d := range cs.reservedLabels() {
			if d == label {
				return true
			}
		}
	}
	if c != nil {
		panel := strings.ToLower(strings.TrimSpace(c.Panel.Domain))
		if panel != "" {
			if panel == label+"."+zoneRoot || strings.HasPrefix(panel, label+".") {
				return true
			}
			if i := strings.IndexByte(panel, '.'); i > 0 && panel[:i] == label {
				return true
			}
		}
	}
	return false
}

func validateSiteManage(c *Config, i int, s Site, byName map[string]Site) error {
	if s.SiteManage == nil {
		return nil
	}
	prefix := fmt.Sprintf("sites[%d].site_manage", i)
	for j, t := range s.SiteManage.ProxyTargets {
		if err := validateDomain(t); err != nil {
			return fmt.Errorf("%s.proxy_targets[%d]: %w", prefix, j, err)
		}
		if _, ok := byName[t]; !ok {
			return fmt.Errorf("%s.proxy_targets[%d]: unknown site %q", prefix, j, t)
		}
	}
	for j, label := range s.SiteManage.ReservedLabels {
		if err := ValidateDomainLabel(label); err != nil {
			return fmt.Errorf("%s.reserved_labels[%d]: %w", prefix, j, err)
		}
	}
	return nil
}
