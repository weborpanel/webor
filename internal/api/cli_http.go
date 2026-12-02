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
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Webor CLI login</title>
<h1>Approve the Webor CLI</h1>
<p>Sign in with the panel password. If two-factor is on, enter that code too. The panel URL must be the one you passed to <code>weborc login</code>.</p>
<form id="f">
<label>Email <input name="email" type="email" required></label>
<label>Password <input name="password" type="password" required></label>
<label>Authenticator code <input name="totp" autocomplete="one-time-code"></label>
<input type="hidden" name="code" value="` + code + `">
<button>Approve</button>
</form>
<pre id="out"></pre>
<script>
const f = document.getElementById('f');
f.onsubmit = async (ev) => {
  ev.preventDefault();
  const body = Object.fromEntries(new FormData(f));
  const login = await fetch('/api/auth/login', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body: JSON.stringify({email: body.email, password: body.password, totp: body.totp})});
  const lj = await login.json();
  if (lj.mfa_required) {
    const mfa = await fetch('/api/auth/login/mfa', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body: JSON.stringify({mfa_token: lj.mfa_token, totp: body.totp})});
    if (!mfa.ok) { document.getElementById('out').textContent = await mfa.text(); return; }
  } else if (!login.ok) { document.getElementById('out').textContent = JSON.stringify(lj); return; }
  const ok = await fetch('/api/cli/device/approve', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body: JSON.stringify({user_code: body.code})});
  document.getElementById('out').textContent = await ok.text();
};
</script>`))
}
