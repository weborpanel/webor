package api

import (
	"encoding/json"
	"html"
	"net/http"
	"time"
)

func (s *Server) MountCLI(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/cli/device", s.handleCLIDevice)
	mux.HandleFunc("POST /api/cli/device/approve", s.handleCLIDeviceApprove)
	mux.HandleFunc("POST /api/cli/device/token", s.handleCLIDeviceToken)
	mux.HandleFunc("POST /api/cli/refresh", s.handleCLIRefresh)
	mux.HandleFunc("POST /api/cli/logout", s.handleCLILogout)
	mux.HandleFunc("GET /cli/login", s.handleCLILoginPage)
}

func (s *Server) handleCLIDevice(w http.ResponseWriter, r *http.Request) {
	device, user, exp, err := s.Account.StartCLIDevice()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"ok": true, "device_code": device, "user_code": user,
		"expires_at": exp.UTC().Format(time.RFC3339), "interval": 2,
	})
}

func (s *Server) handleCLIDeviceApprove(w http.ResponseWriter, r *http.Request) {
	if s.sessionOK(r) == nil {
		s.writeJSON(w, 401, map[string]any{"ok": false, "code": 3, "error": "sign in with password and TOTP first"})
		return
	}
	var body struct {
		UserCode string `json:"user_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	if err := s.Account.ApproveCLIDevice(body.UserCode); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleCLIDeviceToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeviceCode string `json:"device_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	access, refresh, exp, err := s.Account.ExchangeCLIDevice(body.DeviceCode)
	if err != nil {
		if err.Error() == "authorization pending" {
			s.writeJSON(w, 202, map[string]any{"ok": false, "pending": true})
			return
		}
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"ok": true, "access_token": access, "refresh_token": refresh,
		"expires_at": exp.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleCLIRefresh(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	access, exp, err := s.Account.RefreshCLI(body.RefreshToken)
	if err != nil {
		s.writeJSON(w, 401, map[string]any{"ok": false, "code": 3, "error": err.Error()})
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true, "access_token": access, "expires_at": exp.UTC().Format(time.RFC3339)})
}

func (s *Server) handleCLILogout(w http.ResponseWriter, r *http.Request) {
	plain := bearerToken(r)
	if plain == "" {
		s.writeJSON(w, 401, map[string]any{"ok": false, "code": 3, "error": "not logged in"})
		return
	}
	if err := s.Account.RevokeCLI(plain); err != nil {
		s.writeErr(w, 400, err.Error())
		return
	}
	s.writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleCLILoginPage(w http.ResponseWriter, r *http.Request) {
	code := html.EscapeString(r.URL.Query().Get("code"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Approve the CLI · Webor</title>
<link rel="icon" href="/icon.svg" type="image/svg+xml">
<style>
@font-face { font-family: 'Nunito'; font-style: normal; font-weight: 200 1000; font-display: swap; src: url('/fonts/nunito-latin.ttf') format('truetype'); }
:root {
  color-scheme: light;
  --page: #f4f6fa; --surface: #fff; --text: #0e1330; --muted: #4a5270;
  --border: #e3e6ef; --border-strong: #cfd4e2; --accent: #2b3fd6; --accent-hover: #2233b8;
  --accent-contrast: #fff; --danger: #b42318; --ok: #067647;
  --radius-lg: 14px; --radius-sm: 7px;
  --shadow-lg: 0 12px 32px rgb(16 24 40 / 0.14), 0 4px 8px rgb(16 24 40 / 0.06);
  --font: 'Nunito', ui-sans-serif, system-ui, sans-serif;
}
@media (prefers-color-scheme: dark) {
  :root {
    color-scheme: dark;
    --page: #0b0f24; --surface: #12173a; --text: #e9ecf7; --muted: #a3abc9;
    --border: #262e5c; --border-strong: #343d72; --accent: #7d8cff; --accent-hover: #9aa6ff;
    --accent-contrast: #0b0f24; --danger: #f97066; --ok: #47cd89;
    --shadow-lg: 0 16px 40px rgb(0 0 0 / 0.5);
  }
}
* { box-sizing: border-box; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 1.5rem; background: var(--page); color: var(--text); font: 500 16px/1.45 var(--font); }
.card { width: min(26rem, 100%); padding: 2rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-lg); box-shadow: var(--shadow-lg); }
.logo { display: block; height: 2rem; width: auto; margin: 0 0 1.25rem; }
h1 { margin: 0 0 0.35rem; font-size: 1.6rem; font-weight: 800; }
.lede { margin: 0 0 1.25rem; color: var(--muted); }
.code { margin: 0 0 1.25rem; padding: 0.7rem 0.9rem; border: 1px dashed var(--border-strong); border-radius: var(--radius-sm); font-weight: 800; letter-spacing: 0.08em; text-align: center; }
form { display: grid; gap: 1rem; }
label { display: grid; gap: 0.35rem; font-weight: 700; font-size: 0.88rem; }
input { font: inherit; font-weight: 500; font-size: 0.92rem; padding: 0.55rem 0.75rem; border-radius: var(--radius-sm); border: 1px solid var(--border-strong); background: var(--surface); color: var(--text); }
input:focus { outline: none; border-color: var(--accent); box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 22%, transparent); }
button { font: inherit; font-weight: 700; padding: 0.7rem 1rem; border: 0; border-radius: var(--radius-sm); background: var(--accent); color: var(--accent-contrast); cursor: pointer; }
button:hover { background: var(--accent-hover); }
button:disabled { opacity: 0.6; cursor: not-allowed; }
.msg { margin: 0; font-weight: 700; }
.msg.err { color: var(--danger); }
.msg.ok { color: var(--ok); }
</style>
</head>
<body>
<main class="card">
<picture>
<source srcset="/logo-dark.svg" media="(prefers-color-scheme: dark)">
<img class="logo" src="/logo-light.svg" alt="Webor">
</picture>
<h1>Approve the CLI</h1>
<p class="lede">Sign in with the panel password. If two-factor is on, enter that code too.</p>
<p class="code">` + code + `</p>
<form id="f">
<label>Email <input name="email" type="email" autocomplete="username" required></label>
<label>Password <input name="password" type="password" autocomplete="current-password" required></label>
<label>Authenticator code <input name="totp" inputmode="numeric" autocomplete="one-time-code" placeholder="000000"></label>
<input type="hidden" name="code" value="` + code + `">
<p id="out" class="msg" role="status" hidden></p>
<button id="go" type="submit">Approve</button>
</form>
</main>
<script>
const f = document.getElementById('f');
const out = document.getElementById('out');
function show(text, ok) {
  out.hidden = false;
  out.className = 'msg ' + (ok ? 'ok' : 'err');
  out.textContent = text;
}
f.onsubmit = async (ev) => {
  ev.preventDefault();
  const body = Object.fromEntries(new FormData(f));
  const btn = document.getElementById('go');
  btn.disabled = true;
  try {
    const login = await fetch('/api/auth/login', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body: JSON.stringify({email: body.email, password: body.password, totp: body.totp})});
    const lj = await login.json().catch(() => ({}));
    if (lj.mfa_required) {
      const mfa = await fetch('/api/auth/login/mfa', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body: JSON.stringify({mfa_token: lj.mfa_token, totp: body.totp})});
      const mj = await mfa.json().catch(() => ({}));
      if (!mfa.ok) { show(mj.error || 'Authenticator code was not accepted', false); return; }
    } else if (!login.ok) { show(lj.error || 'Login failed', false); return; }
    const ok = await fetch('/api/cli/device/approve', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body: JSON.stringify({user_code: body.code})});
    const aj = await ok.json().catch(() => ({}));
    if (!ok.ok) { show(aj.error || 'Could not approve the CLI', false); return; }
    show('CLI approved. You can return to the terminal.', true);
    btn.hidden = true;
  } catch {
    show('Could not reach the panel.', false);
  } finally {
    btn.disabled = false;
  }
};
</script>
</body>
</html>`))
}
