package systemd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/weborpanel/webor/internal/config"
	wbrruntime "github.com/weborpanel/webor/internal/runtime"
	"github.com/weborpanel/webor/internal/sites"
)

// AppExec describes the resolved ExecStart and optional PATH for an app/backend unit.
type AppExec struct {
	ExecStart string // full ExecStart= value (may include args)
	PathEnv   string // optional directory to prepend to PATH
}

// ResolveAppExec builds ExecStart for a type:app site. nodeBinOverride is used in tests;
// production passes "" and resolves from runtime on disk.
func ResolveAppExec(site config.Site, nodeBinOverride string) (AppExec, error) {
	execRaw := strings.TrimSpace(site.Exec)
	if execRaw == "" {
		return AppExec{}, fmt.Errorf("site %s: exec is required", site.Name)
	}
	if !site.HasNodeRuntime() {
		return resolveBinaryExec(sites.Root(site.Name), execRaw)
	}
	return resolveNodeExec(site.Name, sites.Root(site.Name), execRaw, site.Runtime, nodeBinOverride)
}

// ResolveTaskExec builds ExecStart for a cron or long-running process under the site root.
func ResolveTaskExec(domain, execRaw string, runtime *config.SiteRuntime, nodeBinOverride string) (AppExec, error) {
	execRaw = strings.TrimSpace(execRaw)
	if execRaw == "" {
		return AppExec{}, fmt.Errorf("exec is required")
	}
	workDir := sites.Root(domain)
	if runtime == nil {
		return resolveBinaryExec(workDir, execRaw)
	}
	config.NormalizeRuntime(runtime)
	if runtime.Kind == "" {
		return resolveBinaryExec(workDir, execRaw)
	}
	if runtime.Kind != config.RuntimeKindNode {
		return AppExec{}, fmt.Errorf("unsupported runtime kind %q", runtime.Kind)
	}
	return resolveNodeExec(domain, workDir, execRaw, runtime, nodeBinOverride)
}

// ResolveBackendExec builds ExecStart for one app route under apis/<name>/.
func ResolveBackendExec(site config.Site, route config.SiteRoute, nodeBinOverride string) (AppExec, error) {
	if !route.Enabled {
		return AppExec{}, fmt.Errorf("site %s: route not enabled", site.Name)
	}
	config.NormalizeRoute(&route)
	if route.Handler != config.RouteHandlerApp {
		return AppExec{}, fmt.Errorf("site %s: route %s is not an app handler", site.Name, route.Name)
	}
	execRaw := strings.TrimSpace(route.Exec)
	if execRaw == "" {
		return AppExec{}, fmt.Errorf("site %s route %s: exec is required", site.Name, route.Name)
	}
	if config.IsUpstreamRoute(route) {
		return AppExec{}, fmt.Errorf("site %s route %s: upstream proxy has no local unit", site.Name, route.Name)
	}
	apiRoot := sites.APIs(site.Name, route.Name)
	if !route.HasNodeRuntime() {
		return resolveBinaryExec(apiRoot, execRaw)
	}
	return resolveNodeExec(site.Name, apiRoot, execRaw, route.Runtime, nodeBinOverride)
}

func resolveBinaryExec(workDir, execRaw string) (AppExec, error) {
	fields := strings.Fields(strings.TrimSpace(execRaw))
	if len(fields) == 0 {
		return AppExec{}, fmt.Errorf("empty exec")
	}
	path := fields[0]
	if !filepath.IsAbs(path) {
		path = filepath.Join(workDir, path)
	}
	if len(fields) == 1 {
		return AppExec{ExecStart: path}, nil
	}
	return AppExec{ExecStart: path + " " + strings.Join(fields[1:], " ")}, nil
}

func resolveNodeExec(domain, workDir, execRaw string, r *config.SiteRuntime, nodeBinOverride string) (AppExec, error) {
	if r == nil {
		return AppExec{}, fmt.Errorf("site %s: runtime is nil", domain)
	}
	config.NormalizeRuntime(r)

	nodeBin := strings.TrimSpace(nodeBinOverride)
	var binDir string
	if nodeBin == "" {
		if r.Command != "" {
			nodeBin = r.Command
			binDir = filepath.Dir(nodeBin)
		} else {
			full := r.Version
			if !strings.Contains(full, ".") {
				if aliased, err := wbrruntime.ReadMajorAlias(full); err == nil {
					full = aliased
				}
			}
			var err error
			nodeBin, err = wbrruntime.ResolveNodeBinary(r, full)
			if err != nil {
				return AppExec{}, err
			}
			binDir = wbrruntime.BinDir(full)
		}
	} else {
		binDir = filepath.Dir(nodeBin)
	}

	entry := execRaw
	fields := strings.Fields(entry)
	if len(fields) >= 2 && (fields[0] == "node" || strings.HasSuffix(fields[0], "/node")) {
		entry = strings.Join(fields[1:], " ")
	}
	if !filepath.IsAbs(entry) {
		ef := strings.Fields(entry)
		if len(ef) == 0 {
			return AppExec{}, fmt.Errorf("site %s: empty exec", domain)
		}
		ef[0] = filepath.Join(workDir, ef[0])
		entry = strings.Join(ef, " ")
	}
	if st, err := os.Stat(strings.Fields(entry)[0]); err == nil && st.IsDir() {
		return AppExec{}, fmt.Errorf("site %s: exec points at a directory", domain)
	}

	return AppExec{
		ExecStart: nodeBin + " " + entry,
		PathEnv:   binDir,
	}, nil
}
