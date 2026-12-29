package api

import (
	"encoding/json"
	"net/http"
	"time"
)

// stepUpWindow is how long one confirmation unlocks secret reveals for a session.
const stepUpWindow = 5 * time.Minute

func (s *Server) handleStepUpStatus(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionOK(r)
	if sess == nil {
		s.writeErr(w, 401, "unauthorized")
		return
	}
	method, err := s.Account.StepUpMethod()
	if err != nil {
		s.writeErr(w, 500, err.Error())
		return
	}
	out := map[string]any{"ok": true, "method": method, "active": false}
	if until, ok := s.stepUpUntil(sess.ID); ok {
		out["active"] = true
		out["expires_at"] = until.UTC().Format(time.RFC3339)
	}
	s.writeJSON(w, 200, out)
}

func (s *Server) handleStepUp(w http.ResponseWriter, r *http.Request) {
	sess := s.sessionOK(r)
	if sess == nil {
		s.writeErr(w, 401, "unauthorized")
		return
	}
	var body struct {
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, 400, "invalid json")
		return
	}
	if err := s.Account.VerifyStepUp(body.Secret, clientIP(r)); err != nil {
		s.auditEvent(r, "StepUp", nil, err.Error())
		// 403, not 401: the panel client treats 401 as a dead session and logs out.
		s.writeErr(w, 403, err.Error())
		return
	}
	until := s.grantStepUp(sess.ID)
	s.auditEvent(r, "StepUp", nil, "ok")
	s.writeJSON(w, 200, map[string]any{"ok": true, "expires_at": until.UTC().Format(time.RFC3339)})
}

func (s *Server) stepUpUntil(sessionID string) (time.Time, bool) {
	s.stepUpMu.Lock()
	defer s.stepUpMu.Unlock()
	until, ok := s.stepUps[sessionID]
	if !ok || time.Now().After(until) {
		delete(s.stepUps, sessionID)
		return time.Time{}, false
	}
	return until, true
}

func (s *Server) grantStepUp(sessionID string) time.Time {
	s.stepUpMu.Lock()
	defer s.stepUpMu.Unlock()
	now := time.Now()
	if s.stepUps == nil {
		s.stepUps = map[string]time.Time{}
	}
	for id, until := range s.stepUps {
		if now.After(until) {
			delete(s.stepUps, id)
		}
	}
	until := now.Add(stepUpWindow)
	s.stepUps[sessionID] = until
	return until
}

func (s *Server) clearStepUp(sessionID string) {
	s.stepUpMu.Lock()
	defer s.stepUpMu.Unlock()
	delete(s.stepUps, sessionID)
}
