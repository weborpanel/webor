package helper

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	anyVersionRE      = regexp.MustCompile(`\d+(?:\.\d+)+`)
	postgresVersionRE = regexp.MustCompile(`\(PostgreSQL\)\s+(\d+(?:\.\d+)*)`)
	mariadbVersionRE  = regexp.MustCompile(`(\d+(?:\.\d+)+)-MariaDB`)
	mysqlDistribRE    = regexp.MustCompile(`Distrib\s+(\d+(?:\.\d+)+)`)
	valkeyVersionRE   = regexp.MustCompile(`v=(\d+(?:\.\d+)+)`)
)

// ParseEngineVersion extracts the server version from `<binary> --version`
// output for postgres, mariadb, or valkey (Redis output shares the format).
func ParseEngineVersion(engine, out string) string {
	out = strings.TrimSpace(out)
	var re *regexp.Regexp
	switch engine {
	case "postgres":
		re = postgresVersionRE
	case "mariadb":
		if m := mariadbVersionRE.FindStringSubmatch(out); m != nil {
			return m[1]
		}
		re = mysqlDistribRE
	case "valkey":
		re = valkeyVersionRE
	}
	if re != nil {
		if m := re.FindStringSubmatch(out); m != nil {
			return m[1]
		}
	}
	return anyVersionRE.FindString(out)
}

// engineVersion runs the first available binary with --version. Server
// binaries come first so the reported version is the server's, not a client's.
func engineVersion(engine string, candidates []string) string {
	for _, bin := range candidates {
		path := bin
		if !filepath.IsAbs(bin) {
			p, err := exec.LookPath(bin)
			if err != nil {
				continue
			}
			path = p
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
		cancel()
		if err != nil {
			continue
		}
		if v := ParseEngineVersion(engine, string(out)); v != "" {
			return v
		}
	}
	return ""
}

// postgresServerBinaries lists postgres server binaries, newest major first.
// Debian keeps them under /usr/lib/postgresql/<major>/bin, PGDG under
// /usr/pgsql-<major>/bin; neither is on PATH.
func postgresServerBinaries() []string {
	var found []string
	for _, pattern := range []string{"/usr/lib/postgresql/*/bin/postgres", "/usr/pgsql-*/bin/postgres"} {
		matches, _ := filepath.Glob(pattern)
		found = append(found, matches...)
	}
	sort.SliceStable(found, func(i, j int) bool { return pgMajor(found[i]) > pgMajor(found[j]) })
	return append(append([]string{"postgres"}, found...), "psql")
}

var pgMajorRE = regexp.MustCompile(`(?:postgresql/|pgsql-)(\d+)`)

func pgMajor(path string) int {
	m := pgMajorRE.FindStringSubmatch(path)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}
