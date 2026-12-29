package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/weborpanel/webor/internal/manifest"
	"github.com/weborpanel/webor/internal/nodebuild"
)

const (
	exitInvalid = 2
	exitLogin   = 3
	exitRuntime = 4
	exitExpired = 10
	exitDenied  = 11
	exitChanged = 12
	exitPending = 13
)

type clientCreds struct {
	PanelURL     string    `json:"panel_url"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(exitInvalid)
	}
	os.Exit(runClient(os.Args[1:]))
}

func usage() {
	fmt.Fprintf(os.Stderr, `weborc — Webor laptop client

Usage:
  weborc login <panel-url>
  weborc logout
  weborc validate [webor.yaml]
  weborc secrets set KEY
  weborc secrets put-file NAME PATH [--env KEY]
  weborc apply [--dry-run] [--prune] [--resume id] [--json] [--file webor.yaml]

The panel URL is the one you pass to login. Root approval stays on the server: sudo wbr approve <id>
`)
}

func runClient(args []string) int {
	switch args[0] {
	case "login":
		return runLogin(args[1:])
	case "logout":
		return runLogout()
	case "validate":
		return runValidate(args[1:])
	case "secrets":
		return runSecrets(args[1:])
	case "apply":
		return runApply(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		usage()
		return exitInvalid
	}
}

func runLogin(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: weborc login <panel-url>")
		return exitInvalid
	}
	panel, err := normalizePanel(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitInvalid
	}
	var started struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		Interval   int    `json:"interval"`
	}
	if code, err := panelJSON(panel, "", "POST", "/api/cli/device", strings.NewReader("{}"), &started); err != nil || code >= 300 {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	link := panel + "/cli/login?code=" + url.QueryEscape(started.UserCode)
	fmt.Println("Open this URL and sign in, including the authenticator code if you use one:")
	fmt.Println(link)
	fmt.Println("Code:", started.UserCode)
	_ = exec.Command("xdg-open", link).Start()
	if started.Interval <= 0 {
		started.Interval = 2
	}
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		var tok struct {
			OK           bool   `json:"ok"`
			Pending      bool   `json:"pending"`
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresAt    string `json:"expires_at"`
			Error        string `json:"error"`
		}
		body := fmt.Sprintf(`{"device_code":%q}`, started.DeviceCode)
		status, err := panelJSON(panel, "", "POST", "/api/cli/device/token", strings.NewReader(body), &tok)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if status == 200 && tok.OK {
			exp, _ := time.Parse(time.RFC3339, tok.ExpiresAt)
			if err := saveCreds(clientCreds{PanelURL: panel, AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken, ExpiresAt: exp}); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			fmt.Println("logged in to", panel)
			return 0
		}
		time.Sleep(time.Duration(started.Interval) * time.Second)
	}
	fmt.Fprintln(os.Stderr, "login expired")
	return exitExpired
}

func runLogout() int {
	creds, err := loadCreds()
	if err != nil {
		fmt.Fprintln(os.Stderr, "not logged in")
		return exitLogin
	}
	req, _ := http.NewRequest("POST", creds.PanelURL+"/api/cli/logout", nil)
	req.Header.Set("Authorization", "Bearer "+creds.AccessToken)
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
	_ = os.Remove(credsPath())
	fmt.Println("logged out")
	return 0
}

func runValidate(args []string) int {
	path := "webor.yaml"
	if len(args) == 1 {
		path = args[0]
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitInvalid
	}
	if _, err := manifest.Parse(data); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitInvalid
	}
	fmt.Println("webor.yaml ok")
	return 0
}

func runSecrets(args []string) int {
	if len(args) >= 1 && args[0] == "put-file" {
		return runSecretPutFile(args[1:])
	}
	if len(args) != 2 || args[0] != "set" {
		fmt.Fprintln(os.Stderr, "usage: weborc secrets set KEY\n       weborc secrets put-file NAME PATH [--env KEY]")
		return exitInvalid
	}
	creds, err := loadCreds()
	if err != nil {
		fmt.Fprintln(os.Stderr, "not logged in")
		return exitLogin
	}
	value, err := readSecretValue(args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if value == "" {
		fmt.Fprintln(os.Stderr, "value is required")
		return exitInvalid
	}
	if strings.ContainsAny(value, "\r\n") {
		fmt.Fprintln(os.Stderr, "value must be one line; upload multi-line credentials with: weborc secrets put-file NAME PATH --env KEY")
		return exitInvalid
	}
	file, err := readManifest("webor.yaml")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitInvalid
	}
	body, _ := json.Marshal(map[string]string{"key": args[1], "value": value})
	var out map[string]any
	status, err := panelJSON(creds.PanelURL, creds.AccessToken, "POST", "/api/sites/"+file.Site+"/secrets", bytes.NewReader(body), &out)
	if err != nil || status >= 300 {
		fmt.Fprintf(os.Stderr, "secrets set failed: %v %v\n", err, out["error"])
		return exitFrom(out, status)
	}
	fmt.Println("secret stored")
	return 0
}

// readSecretValue prompts without echo on a terminal, or reads a piped value
// (one trailing newline is dropped) so scripts can run `... | weborc secrets set KEY`.
func readSecretValue(key string) (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprintf(os.Stderr, "Value for %s (input hidden): ", key)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"), nil
}

func runSecretPutFile(args []string) int {
	envKey := ""
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--env" {
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "usage: weborc secrets put-file NAME PATH [--env KEY]")
				return exitInvalid
			}
			envKey = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) != 2 {
		fmt.Fprintln(os.Stderr, "usage: weborc secrets put-file NAME PATH [--env KEY]")
		return exitInvalid
	}
	name, path := rest[0], rest[1]
	creds, err := loadCreds()
	if err != nil {
		fmt.Fprintln(os.Stderr, "not logged in")
		return exitLogin
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitInvalid
	}
	file, err := readManifest("webor.yaml")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitInvalid
	}
	urlPath := "/api/sites/" + file.Site + "/secret-files/" + url.PathEscape(name)
	if envKey != "" {
		urlPath += "?env=" + url.QueryEscape(envKey)
	}
	req, err := http.NewRequest(http.MethodPut, creds.PanelURL+urlPath, bytes.NewReader(data))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	req.Header.Set("Authorization", "Bearer "+creds.AccessToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 300 {
		fmt.Fprintf(os.Stderr, "secrets put-file failed: %v\n", out["error"])
		return exitFrom(out, resp.StatusCode)
	}
	if p, _ := out["path"].(string); p != "" {
		fmt.Println("secret file stored at", p)
	} else {
		fmt.Println("secret file stored")
	}
	if envKey != "" {
		fmt.Println("environment", envKey, "set to that path")
	}
	return 0
}

func runApply(args []string) int {
	dry := false
	prune := false
	asJSON := false
	resume := ""
	filePath := "webor.yaml"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--dry-run":
			dry = true
		case "--prune":
			prune = true
		case "--json":
			asJSON = true
		case "--resume":
			i++
			if i >= len(args) {
				fmt.Fprintln(os.Stderr, "usage: weborc apply --resume <id>")
				return exitInvalid
			}
			resume = args[i]
		case "--file":
			i++
			if i >= len(args) {
				return exitInvalid
			}
			filePath = args[i]
		default:
			fmt.Fprintln(os.Stderr, "unknown flag", args[i])
			return exitInvalid
		}
	}
	creds, err := loadCreds()
	if err != nil {
		fmt.Fprintln(os.Stderr, "not logged in")
		return exitLogin
	}
	file, raw, err := readManifestBytes(filePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitInvalid
	}
	payload := map[string]any{"manifest": string(raw), "dry_run": dry, "prune": prune}
	if resume != "" {
		payload["approval_id"] = resume
	}
	body, _ := json.Marshal(payload)
	out := map[string]any{}
	status, err := panelJSON(creds.PanelURL, creds.AccessToken, "POST", "/api/sites/"+file.Site+"/apply", bytes.NewReader(body), &out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
	}
	code := exitFrom(out, status)
	if dry || code != 0 && code != exitPending {
		if !asJSON && out["error"] != nil {
			fmt.Fprintln(os.Stderr, out["error"])
		}
		return code
	}
	if code == exitPending {
		id, _ := out["approval_id"].(string)
		if !asJSON {
			fmt.Println("Root approval needed. Log in on the server and run:")
			if hint, ok := out["hint"].(string); ok {
				fmt.Println(hint)
			}
			if lines, ok := out["lines"].([]any); ok {
				for _, line := range lines {
					fmt.Println("-", line)
				}
			}
			if h, ok := out["short_hash"].(string); ok {
				fmt.Println("plan", h)
			}
		}
		deadline := time.Now().Add(15 * time.Minute)
		for time.Now().Before(deadline) {
			time.Sleep(2 * time.Second)
			payload["approval_id"] = id
			body, _ = json.Marshal(payload)
			out = map[string]any{}
			status, err = panelJSON(creds.PanelURL, creds.AccessToken, "POST", "/api/sites/"+file.Site+"/apply", bytes.NewReader(body), &out)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			code = exitFrom(out, status)
			if code != exitPending {
				break
			}
		}
		if code == exitPending {
			fmt.Fprintf(os.Stderr, "approval still pending; resume with weborc apply --resume %s\n", id)
			return exitExpired
		}
		if code != 0 {
			if !asJSON && out["error"] != nil {
				fmt.Fprintln(os.Stderr, out["error"])
			}
			return code
		}
	}
	if err := deployBuilt(creds, file); err != nil {
		if err == nodebuild.ErrNoRuntime {
			fmt.Fprintln(os.Stderr, err)
			return exitRuntime
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !asJSON {
		if warns, ok := out["warnings"].([]any); ok {
			for _, w := range warns {
				fmt.Fprintln(os.Stderr, "warning:", w)
			}
		}
		fmt.Println("applied", file.Site)
	}
	return 0
}

func deployBuilt(creds clientCreds, file *manifest.File) error {
	arch := "amd64"
	var ci struct {
		Arch string `json:"arch"`
	}
	if _, err := panelJSON(creds.PanelURL, creds.AccessToken, "GET", "/api/sites/"+file.Site+"/ci", nil, &ci); err == nil && ci.Arch != "" {
		arch = ci.Arch
	}
	for _, route := range file.Routes {
		if route.Runtime == "binary" {
			bin, cleanup, err := prepareBinary(route.Root, route.Entry, arch)
			if err != nil {
				return err
			}
			uploadURL := creds.PanelURL + "/api/sites/" + file.Site + "/routes/" + route.Name + "/deploy"
			err = postFile(uploadURL, creds.AccessToken, bin)
			cleanup()
			if err != nil {
				return err
			}
			continue
		}
		var dir, uploadURL string
		if route.Runtime == "node" {
			dir = route.Root
			if dir == "" {
				dir = "."
			}
			major := route.Node
			if i := strings.IndexByte(major, '.'); i > 0 {
				major = major[:i]
			}
			if err := nodebuild.Run(dir, route.Entry, arch, major); err != nil {
				return err
			}
			uploadURL = creds.PanelURL + "/api/sites/" + file.Site + "/routes/" + route.Name + "/deploy-zip"
		} else {
			dir = route.Static
			if err := prepareStatic(dir); err != nil {
				return err
			}
			uploadURL = creds.PanelURL + "/api/sites/" + file.Site + "/fs/extract"
		}
		zipPath, err := zipDir(dir)
		if err != nil {
			return err
		}
		defer os.Remove(zipPath)
		if err := postZip(uploadURL, creds.AccessToken, zipPath, route.Runtime == ""); err != nil {
			return err
		}
	}
	for _, job := range file.Jobs {
		if err := deployTask(creds, file.Site, "processes", job.Name, job.Runtime, job.Node, job.Root, job.Entry, arch); err != nil {
			return err
		}
	}
	for _, cron := range file.Cron {
		if err := deployTask(creds, file.Site, "cron", cron.Name, cron.Runtime, cron.Node, cron.Root, cron.Entry, arch); err != nil {
			return err
		}
	}
	return nil
}

func deployTask(creds clientCreds, site, kind, name, runtime, node, root, entry, arch string) error {
	base := creds.PanelURL + "/api/sites/" + site + "/" + kind + "/" + name
	if runtime == "binary" {
		bin, cleanup, err := prepareBinary(root, entry, arch)
		if err != nil {
			return err
		}
		err = postFile(base+"/deploy", creds.AccessToken, bin)
		cleanup()
		return err
	}
	dir := root
	if dir == "" {
		dir = "."
	}
	major := node
	if i := strings.IndexByte(major, '.'); i > 0 {
		major = major[:i]
	}
	if err := nodebuild.Run(dir, entry, arch, major); err != nil {
		return err
	}
	zipPath, err := zipDir(dir)
	if err != nil {
		return err
	}
	defer os.Remove(zipPath)
	return postZip(base+"/deploy-zip", creds.AccessToken, zipPath, false)
}

func prepareBinary(root, entry, arch string) (string, func(), error) {
	dir := root
	if dir == "" {
		dir = "."
	}
	candidate := entry
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(dir, entry)
	}
	if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
		return candidate, func() {}, nil
	}
	if _, err := exec.LookPath("go"); err != nil {
		return "", func() {}, fmt.Errorf("binary %s not found and go is not installed", entry)
	}
	out, err := os.CreateTemp("", "webor-bin-*")
	if err != nil {
		return "", func() {}, err
	}
	out.Close()
	pkg := entry
	if !strings.HasPrefix(pkg, ".") && !filepath.IsAbs(pkg) {
		pkg = "./" + pkg
	}
	cmd := exec.Command("go", "build", "-o", out.Name(), pkg)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.Remove(out.Name())
		return "", func() {}, fmt.Errorf("go build %s: %w", entry, err)
	}
	return out.Name(), func() { os.Remove(out.Name()) }, nil
}

func postFile(url, token, path string) error {
	buf := &bytes.Buffer{}
	w := multipart.NewWriter(buf)
	part, err := w.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(part, f); err != nil {
		return err
	}
	_ = w.Close()
	req, err := http.NewRequest("POST", url, buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("upload %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

func postZip(url, token, zipPath string, extract bool) error {
	buf := &bytes.Buffer{}
	w := multipart.NewWriter(buf)
	part, err := w.CreateFormFile("file", filepath.Base(zipPath))
	if err != nil {
		return err
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(part, f); err != nil {
		return err
	}
	if extract {
		_ = w.WriteField("format", "zip")
	}
	_ = w.Close()
	req, err := http.NewRequest("POST", url, buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("upload %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

// prepareStatic makes sure a static route directory exists. A missing
// directory is built with npm when the repository has a package.json.
func prepareStatic(dir string) error {
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return nil
	}
	if _, err := os.Stat("package.json"); err != nil {
		return fmt.Errorf("static directory %s does not exist", dir)
	}
	npm, err := exec.LookPath("npm")
	if err != nil {
		return fmt.Errorf("static directory %s does not exist; install Node.js and build it", dir)
	}
	fmt.Fprintf(os.Stderr, "building static files into %s\n", dir)
	if _, err := os.Stat("node_modules"); err != nil {
		cmd := exec.Command(npm, "ci")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("npm ci: %w", err)
		}
	}
	cmd := exec.Command(npm, "run", "build")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("npm run build: %w", err)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("build finished but %s is still missing", dir)
	}
	return nil
}

func zipDir(dir string) (string, error) {
	f, err := os.CreateTemp("", "webor-*.zip")
	if err != nil {
		return "", err
	}
	name := f.Name()
	f.Close()
	// zip updates an existing archive. The temp file is empty, which is not a zip.
	if err := os.Remove(name); err != nil {
		return "", err
	}
	cmd := exec.Command("zip", "-qr", name, ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		os.Remove(name)
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return "", fmt.Errorf("zip %s: %w", dir, err)
		}
		return "", fmt.Errorf("zip %s: %w: %s", dir, err, msg)
	}
	return name, nil
}

func readManifest(path string) (*manifest.File, error) {
	f, _, err := readManifestBytes(path)
	return f, err
}

func readManifestBytes(path string) (*manifest.File, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	f, err := manifest.Parse(data)
	if err != nil {
		return nil, nil, err
	}
	return f, data, nil
}

func exitFrom(out map[string]any, status int) int {
	if code, ok := out["code"].(float64); ok && code != 0 {
		return int(code)
	}
	if status >= 200 && status < 300 {
		return 0
	}
	return 1
}

func normalizePanel(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("panel URL must be an http or https URL you type yourself")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func panelJSON(panel, token, method, path string, body io.Reader, dest any) (int, error) {
	req, err := http.NewRequest(method, panel+path, body)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if dest != nil && len(b) > 0 {
		_ = json.Unmarshal(b, dest)
	}
	return resp.StatusCode, nil
}

func credsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "webor", "credentials.json")
}

func saveCreds(c clientCreds) error {
	path := credsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func loadCreds() (clientCreds, error) {
	var c clientCreds
	raw, err := os.ReadFile(credsPath())
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, err
	}
	if c.PanelURL == "" || c.AccessToken == "" {
		return c, fmt.Errorf("not logged in")
	}
	return c, nil
}
