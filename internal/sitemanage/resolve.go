package sitemanage

import (
	"fmt"
	"os/user"
	"strconv"
	"strings"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/sites"
)

// ResolveSite maps a Linux uid to a configured site domain via sites.Username.
// Rejects root (0) and any uid that does not match exactly one site user.
func ResolveSite(cfg *config.Config, uid uint32) (domain string, username string, err error) {
	if uid == 0 {
		return "", "", fmt.Errorf("root cannot use site-manage")
	}
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return "", "", fmt.Errorf("unknown uid %d", uid)
	}
	username = u.Username
	if username == "webor" || username == "caddy" || username == "root" {
		return "", "", fmt.Errorf("uid %d (%s) is not a site user", uid, username)
	}
	if cfg == nil {
		return "", "", fmt.Errorf("no config")
	}
	var match string
	for _, site := range cfg.Sites {
		if config.IsProxyOnly(site) {
			continue
		}
		if sites.Username(site.Name) == username {
			if match != "" {
				return "", "", fmt.Errorf("username %s maps to multiple sites", username)
			}
			match = strings.ToLower(strings.TrimSpace(site.Name))
		}
	}
	if match == "" {
		return "", "", fmt.Errorf("uid %d (%s) is not a site user", uid, username)
	}
	return match, username, nil
}

// ApexOf returns the ultimate apex domain (walks parents).
func ApexOf(cfg *config.Config, domain string) (string, error) {
	return cfg.UltimateApex(domain)
}

// ZoneRootOf returns the zone root where the caller may create tenants.
// Apex or non-zone child of apex → apex; zone site → itself; child of zone → that zone.
func ZoneRootOf(cfg *config.Config, domain string) (string, error) {
	site, _, ok := cfg.FindSite(domain)
	if !ok {
		return "", fmt.Errorf("site not found")
	}
	name := strings.ToLower(strings.TrimSpace(site.Name))
	parent := strings.ToLower(strings.TrimSpace(site.Parent))
	if parent == "" {
		return name, nil
	}
	if site.Zone {
		return name, nil
	}
	ps, _, ok := cfg.FindSite(parent)
	if !ok {
		return "", fmt.Errorf("parent site missing")
	}
	if ps.Zone {
		return parent, nil
	}
	// Non-zone child of apex → create under apex.
	if strings.TrimSpace(ps.Parent) == "" {
		return parent, nil
	}
	return "", fmt.Errorf("caller has no zone root")
}

// CanManage reports whether caller may mutate target (self or managed_by tenant under zone root).
func CanManage(cfg *config.Config, caller, target string) error {
	caller = strings.ToLower(strings.TrimSpace(caller))
	target = strings.ToLower(strings.TrimSpace(target))
	if caller == "" || target == "" {
		return fmt.Errorf("site not found")
	}
	if caller == target {
		return nil
	}
	ts, _, ok := cfg.FindSite(target)
	if !ok {
		return fmt.Errorf("site not found")
	}
	mb := strings.ToLower(strings.TrimSpace(ts.ManagedBy))
	if mb != caller {
		return fmt.Errorf("not allowed to manage this site")
	}
	zr, err := ZoneRootOf(cfg, caller)
	if err != nil {
		return err
	}
	if strings.ToLower(strings.TrimSpace(ts.Parent)) != zr {
		return fmt.Errorf("not allowed to manage this site")
	}
	return nil
}
