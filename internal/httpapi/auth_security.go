package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/store"
	"strings"
	"time"
)

func (h *server) localSecuritySession(w http.ResponseWriter, r *http.Request) bool {
	if current(r).Bearer {
		fail(w, 403, "local browser session required")
		return false
	}
	return true
}
func securityError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, store.ErrCredentials):
		fail(w, 403, "invalid credentials")
	case errors.Is(e, store.ErrUsernameUnavailable):
		fail(w, 409, "username unavailable")
	case errors.Is(e, store.ErrAccountProtected):
		fail(w, 409, "account action is not allowed: self, retired or last administrator account is protected")
	case errors.Is(e, store.ErrConflict):
		fail(w, 409, "security state changed; sign in again and retry")
	case errors.Is(e, store.ErrNotFound):
		fail(w, 404, "not found")
	case errors.Is(e, store.ErrInvalidSecurityAction):
		fail(w, 400, e.Error())
	default:
		fail(w, 500, "security action could not be committed; retry safely")
	}
}
func (h *server) registerAccountSecurity(r chi.Router) {
	r.Post("/auth/mfa/disable", h.disableMFA)
	r.Post("/auth/profile", func(w http.ResponseWriter, r *http.Request) {
		if !h.localSecuritySession(w, r) {
			return
		}
		p := current(r)
		if !h.allowLogin(r) {
			fail(w, 429, "too many security attempts; retry later")
			return
		}
		var in struct {
			Name            string `json:"name"`
			Username        string `json:"username"`
			CurrentPassword string `json:"currentPassword"`
			TOTP            string `json:"totp"`
		}
		if !decode(w, r, &in) {
			return
		}
		a, e := h.s.UpdateOwnProfile(p.Account.ID, p.Session.Digest, in.Name, in.Username, in.CurrentPassword, in.TOTP, time.Now())
		if e != nil {
			securityError(w, e)
			return
		}
		writeJSON(w, 200, map[string]any{"user": publicAccount(a), "csrfToken": p.Session.CSRFToken})
	})
	r.Post("/auth/password", func(w http.ResponseWriter, r *http.Request) {
		if !h.localSecuritySession(w, r) {
			return
		}
		p := current(r)
		if !h.allowLogin(r) {
			fail(w, 429, "too many security attempts; retry later")
			return
		}
		var in struct {
			CurrentPassword string `json:"currentPassword"`
			NewPassword     string `json:"newPassword"`
			TOTP            string `json:"totp"`
		}
		if !decode(w, r, &in) {
			return
		}
		a, s, token, e := h.s.ChangePassword(p.Account.ID, p.Session.Digest, in.CurrentPassword, in.NewPassword, in.TOTP, time.Now())
		if e != nil {
			securityError(w, e)
			return
		}
		h.sessionResponse(w, a, s, token)
	})
	r.Get("/auth/sessions", func(w http.ResponseWriter, r *http.Request) {
		if !h.localSecuritySession(w, r) {
			return
		}
		p := current(r)
		v, e := h.s.Sessions(p.Account.ID, p.Session.Digest, time.Now())
		if e != nil {
			securityError(w, e)
			return
		}
		writeJSON(w, 200, v)
	})
	r.Post("/auth/sessions/revoke-others", func(w http.ResponseWriter, r *http.Request) {
		if !h.localSecuritySession(w, r) {
			return
		}
		p := current(r)
		if !h.allowLogin(r) {
			fail(w, 429, "too many security attempts; retry later")
			return
		}
		var in struct {
			CurrentPassword string `json:"currentPassword"`
			TOTP            string `json:"totp"`
		}
		if !decode(w, r, &in) {
			return
		}
		if e := h.s.RevokeOtherSessions(p.Account.ID, p.Session.Digest, in.CurrentPassword, in.TOTP, time.Now()); e != nil {
			securityError(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	r.Delete("/auth/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !h.localSecuritySession(w, r) {
			return
		}
		p := current(r)
		own, e := h.s.RevokeSession(p.Account.ID, p.Session.Digest, chi.URLParam(r, "id"), time.Now())
		if e != nil {
			securityError(w, e)
			return
		}
		if own {
			http.SetCookie(w, &http.Cookie{Name: "routeweaver_session", Value: "", Path: "/", HttpOnly: true, Secure: h.opts.SecureCookies, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		}
		writeJSON(w, 200, map[string]bool{"ok": true, "current": own})
	})
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Get("/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
			if !h.localSecuritySession(w, r) {
				return
			}
			all, e := h.s.List("accounts")
			if e != nil {
				fail(w, 500, "cannot list accounts")
				return
			}
			out := []map[string]any{}
			for _, raw := range all {
				var a store.Account
				if json.Unmarshal(raw, &a) != nil {
					fail(w, 500, "cannot read accounts")
					return
				}
				out = append(out, publicAccount(a))
			}
			writeJSON(w, 200, out)
		})
		r.Post("/admin/accounts", func(w http.ResponseWriter, r *http.Request) {
			if !h.localSecuritySession(w, r) {
				return
			}
			p := current(r)
			if !h.allowLogin(r) {
				fail(w, 429, "too many security attempts; retry later")
				return
			}
			var in struct {
				Name                   string `json:"name"`
				Username               string `json:"username"`
				Password               string `json:"password"`
				Role                   string `json:"role"`
				PasswordChangeRequired bool   `json:"passwordChangeRequired"`
			}
			if !decode(w, r, &in) {
				return
			}
			role := strings.TrimSpace(in.Role)
			if role == "" {
				role = "user"
			}
			a, e := h.s.AdminCreateAccount(p.Account.ID, p.Session.Digest, in.Name, in.Username, in.Password, role, in.PasswordChangeRequired, time.Now())
			if e != nil {
				securityError(w, e)
				return
			}
			writeJSON(w, 201, publicAccount(a))
		})
		r.Post("/admin/accounts/{id}/security", func(w http.ResponseWriter, r *http.Request) {
			if !h.localSecuritySession(w, r) {
				return
			}
			p := current(r)
			if !h.allowLogin(r) {
				fail(w, 429, "too many security attempts; retry later")
				return
			}
			var in store.SecurityAction
			if !decode(w, r, &in) {
				return
			}
			targetID := chi.URLParam(r, "id")
			if in.Action == "delete" {
				var err error
				var affected []string
				for attempt := 0; attempt < 3; attempt++ {
					var compares []store.RecordCompare
					var writes []store.RecordWrite
					compares, writes, affected, err = h.prepareUserTopologyStrip(targetID, time.Now().UTC())
					if err != nil {
						securityError(w, err)
						return
					}
					err = h.s.PurgeAccount(p.Account.ID, p.Session.Digest, targetID, in, compares, writes, time.Now())
					if err == nil || !errors.Is(err, store.ErrConflict) {
						break
					}
				}
				if err != nil {
					securityError(w, err)
					return
				}
				h.pushForwardingPathInstancesBestEffort(affected)
				writeJSON(w, 200, map[string]any{"id": targetID, "deleted": true})
				return
			}
			a, e := h.s.AccountSecurity(p.Account.ID, p.Session.Digest, targetID, in, time.Now())
			if e != nil {
				securityError(w, e)
				return
			}
			writeJSON(w, 200, publicAccount(a))
		})
		r.Post("/admin/users/{id}/purge", func(w http.ResponseWriter, r *http.Request) {
			p := current(r)
			targetID := chi.URLParam(r, "id")
			var err error
			var affected []string
			for attempt := 0; attempt < 3; attempt++ {
				var compares []store.RecordCompare
				var writes []store.RecordWrite
				compares, writes, affected, err = h.prepareUserTopologyStrip(targetID, time.Now().UTC())
				if err != nil {
					securityError(w, err)
					return
				}
				err = h.s.PurgeQuotaUser(p.Account.ID, targetID, compares, writes, time.Now())
				if err == nil || !errors.Is(err, store.ErrConflict) {
					break
				}
			}
			if err != nil {
				securityError(w, err)
				return
			}
			h.pushForwardingPathInstancesBestEffort(affected)
			writeJSON(w, 200, map[string]any{"id": targetID, "deleted": true})
		})
	})
}

func (h *server) prepareUserTopologyStrip(targetID string, now time.Time) ([]store.RecordCompare, []store.RecordWrite, []string, error) {
	bindingsBySubject := map[string][]TransitCredentialBinding{}
	targetSubjects := map[string]bool{targetID: true}
	if grantRaws, err := h.s.TenantList(targetID, "platform-entries"); err == nil {
		for _, raw := range grantRaws {
			var grant PublicEntryGrant
			if json.Unmarshal(raw, &grant) == nil && grant.SubjectID != "" {
				targetSubjects[grant.SubjectID] = true
				if len(grant.TransitCredentials) > 0 {
					bindingsBySubject[grant.SubjectID] = append(bindingsBySubject[grant.SubjectID], grant.TransitCredentials...)
				}
			}
		}
	}

	compares := []store.RecordCompare{}
	writes := []store.RecordWrite{}
	affectedSet := map[string]bool{}
	affectedInstances := []string{}

	pathRaws, err := h.s.List("forwarding-paths")
	if err != nil {
		return nil, nil, nil, err
	}
	for _, raw := range pathRaws {
		var probe domain.ForwardingPath
		if err := json.Unmarshal(raw, &probe); err != nil || probe.ID == "" {
			continue
		}
		hasTarget := false
		for _, hop := range probe.Hops {
			for _, pr := range hop.Principals {
				if pr.AccountID == targetID || (pr.SubjectID != "" && targetSubjects[pr.SubjectID]) {
					hasTarget = true
					if pr.SubjectID != "" {
						targetSubjects[pr.SubjectID] = true
					}
				}
			}
		}
		if !hasTarget {
			continue
		}
		var prevRaw json.RawMessage
		if err := h.s.Get("forwarding-paths", probe.ID, &prevRaw); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return nil, nil, nil, err
		}
		var fp domain.ForwardingPath
		if err := json.Unmarshal(prevRaw, &fp); err != nil {
			return nil, nil, nil, err
		}
		pathSubjects := map[string]bool{}
		for _, hop := range fp.Hops {
			for _, pr := range hop.Principals {
				if pr.AccountID == targetID || (pr.SubjectID != "" && targetSubjects[pr.SubjectID]) {
					if pr.SubjectID != "" {
						pathSubjects[pr.SubjectID] = true
						targetSubjects[pr.SubjectID] = true
					}
				}
			}
		}
		changed := false
		for sub := range pathSubjects {
			if stripPrincipalFromForwardingPath(&fp, sub, "", bindingsBySubject[sub]) {
				changed = true
			}
		}
		for i := range fp.Hops {
			hop := &fp.Hops[i]
			kept := make([]domain.ServerPrincipal, 0, len(hop.Principals))
			for _, pr := range hop.Principals {
				if pr.AccountID == targetID {
					changed = true
					continue
				}
				kept = append(kept, pr)
			}
			hop.Principals = kept
		}
		compares = append(compares, store.RecordCompare{Kind: "forwarding-paths", ID: fp.ID, Expected: prevRaw})
		if !changed {
			continue
		}
		fp.UpdatedAt = now
		writes = append(writes, store.RecordWrite{Kind: "forwarding-paths", ID: fp.ID, Value: fp})
		if fp.Enabled && (fp.Exposure == "" || fp.Exposure == domain.ForwardingPathExposurePublic) {
			var existingRouteRaw json.RawMessage
			if err := h.s.Get("published-routes", fp.ID, &existingRouteRaw); err == nil {
				compares = append(compares, store.RecordCompare{Kind: "published-routes", ID: fp.ID, Expected: existingRouteRaw})
				writes = append(writes, store.RecordWrite{Kind: "published-routes", ID: fp.ID, Value: fp.ToPublishedRoute()})
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, nil, nil, err
			}
		}
		for _, hop := range fp.Hops {
			if hop.Kind != domain.PublishedHopManaged || hop.EndpointID == "" {
				continue
			}
			var ep domain.ManagedEndpoint
			if err := h.s.Get("managed-endpoints", hop.EndpointID, &ep); err == nil && ep.InstanceID != "" {
				if !affectedSet[ep.InstanceID] {
					affectedSet[ep.InstanceID] = true
					affectedInstances = append(affectedInstances, ep.InstanceID)
				}
			}
		}
	}

	depRaws, err := h.s.List("server-deployments")
	if err != nil {
		return nil, nil, nil, err
	}
	for _, raw := range depRaws {
		var probe ServerDeployment
		if err := json.Unmarshal(raw, &probe); err != nil || probe.ID == "" || strings.HasPrefix(probe.ID, "inst_") || strings.HasPrefix(probe.ID, "path_") {
			continue
		}
		hasTarget := false
		for _, prog := range probe.IR.Programs {
			for _, pr := range prog.Principals {
				if pr.AccountID == targetID || (pr.SubjectID != "" && targetSubjects[pr.SubjectID]) {
					hasTarget = true
					if pr.SubjectID != "" {
						targetSubjects[pr.SubjectID] = true
					}
				}
			}
		}
		if !hasTarget {
			continue
		}
		var prevRaw json.RawMessage
		if err := h.s.Get("server-deployments", probe.ID, &prevRaw); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return nil, nil, nil, err
		}
		var dep ServerDeployment
		if err := json.Unmarshal(prevRaw, &dep); err != nil {
			return nil, nil, nil, err
		}
		changed := false
		depSubjects := map[string]bool{}
		for i := range dep.IR.Programs {
			prog := &dep.IR.Programs[i]
			kept := make([]domain.ServerPrincipal, 0, len(prog.Principals))
			for _, pr := range prog.Principals {
				if pr.AccountID == targetID || (pr.SubjectID != "" && targetSubjects[pr.SubjectID]) {
					changed = true
					if pr.SubjectID != "" {
						depSubjects[pr.SubjectID] = true
					}
					continue
				}
				kept = append(kept, pr)
			}
			if len(kept) == 0 {
				kept = nil
			}
			prog.Principals = kept
		}
		for sub := range depSubjects {
			removeTransitBindings(&dep.IR, sub, bindingsBySubject[sub])
			prefix := "transit_" + sub + "_"
			for i := range dep.IR.Programs {
				prog := &dep.IR.Programs[i]
				if len(prog.Connectors) == 0 {
					continue
				}
				kept := make([]domain.ServerConnector, 0, len(prog.Connectors))
				for _, c := range prog.Connectors {
					if strings.HasPrefix(c.ID, prefix) {
						changed = true
						continue
					}
					kept = append(kept, c)
				}
				prog.Connectors = kept
			}
		}
		compares = append(compares, store.RecordCompare{Kind: "server-deployments", ID: dep.ID, Expected: prevRaw})
		if changed {
			dep.Status = "draft"
			dep.UpdatedAt = now
			refreshServerDeploymentDiagnostics(&dep)
			writes = append(writes, store.RecordWrite{Kind: "server-deployments", ID: dep.ID, Value: dep})
		}
	}

	return compares, writes, affectedInstances, nil
}
