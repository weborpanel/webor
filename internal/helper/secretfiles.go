package helper

import (
	"strings"

	"github.com/weborpanel/webor/internal/config"
	"github.com/weborpanel/webor/internal/secretfiles"
)

// MaterializeSiteSecretFiles copies canonical secret files into the site tree.
func (o *Ops) MaterializeSiteSecretFiles(domain, stateDir string) error {
	if strings.TrimSpace(stateDir) == "" && o != nil {
		stateDir = o.StateDir
	}
	if strings.TrimSpace(stateDir) == "" {
		stateDir = config.DefaultStateDir
	}
	return secretfiles.Materialize(stateDir, domain)
}
