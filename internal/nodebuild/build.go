// Package nodebuild runs the Node bundle script inside Ubuntu 22.04.
package nodebuild

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

//go:embed build.sh
var script []byte

// ErrNoRuntime is returned when docker is not installed.
var ErrNoRuntime = fmt.Errorf("a container runtime is required on the laptop to build a Node bundle; install Docker and try again")

var lookPath = exec.LookPath

// Docker returns the docker binary or ErrNoRuntime.
func Docker() (string, error) {
	p, err := lookPath("docker")
	if err != nil {
		return "", ErrNoRuntime
	}
	return p, nil
}

// Run builds appDir with the same build.sh as node-action.
// arch is amd64 or arm64. nodeMajor is 20, 22, or 24.
func Run(appDir, entry, arch, nodeMajor string) error {
	docker, err := Docker()
	if err != nil {
		return err
	}
	if entry == "" {
		entry = "server.js"
	}
	if nodeMajor == "" {
		nodeMajor = "22"
	}
	platform := "linux/amd64"
	if arch == "arm64" {
		platform = "linux/arm64"
	}
	dir, err := os.MkdirTemp("", "webor-build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	scriptPath := filepath.Join(dir, "build.sh")
	if err := os.WriteFile(scriptPath, script, 0o755); err != nil {
		return err
	}
	abs, err := filepath.Abs(appDir)
	if err != nil {
		return err
	}
	install := fmt.Sprintf(
		`apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq ca-certificates curl python3 xz-utils gnupg >/dev/null && curl -fsSL https://deb.nodesource.com/setup_%s.x | bash - && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq nodejs && bash /build.sh`,
		nodeMajor,
	)
	cmd := exec.Command(docker, "run", "--rm", "--platform", platform,
		"-v", abs+":/src", "-v", scriptPath+":/build.sh:ro",
		"-e", "WEBOR_APP_PATH=/src", "-e", "WEBOR_ENTRY="+entry,
		"-w", "/src", "ubuntu:22.04", "bash", "-lc", install)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
