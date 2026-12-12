package httpapi

import (
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"

	"github.com/go-chi/chi/v5"
)

func (h *server) downloadMyOpenVPNProfile(w http.ResponseWriter, r *http.Request) {
	owner, profileID, endpointID := current(r).Account.ID, chi.URLParam(r, "id"), chi.URLParam(r, "endpointID")
	var profile Profile
	if err := h.s.TenantGet(owner, "profiles", profileID, &profile); err != nil || profile.ID != profileID {
		fail(w, http.StatusNotFound, "OpenVPN profile unavailable")
		return
	}
	inputs := newTemplateInputs(h.s)
	if err := h.resolveProfile(owner, &profile, inputs); err != nil {
		fail(w, http.StatusConflict, "OpenVPN profile is no longer valid")
		return
	}
	var endpoint *domain.ClientEndpoint
	for i := range profile.IR.Endpoints {
		if profile.IR.Endpoints[i].ID == endpointID {
			endpoint = &profile.IR.Endpoints[i]
			break
		}
	}
	if endpoint == nil || endpoint.Origin != "imported" || endpoint.Connection.Protocol != "openvpn" {
		fail(w, http.StatusNotFound, "OpenVPN profile unavailable")
		return
	}
	artifact, err := render.RenderOpenVPNClientProfile(*endpoint)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := h.s.Audit(owner, "tenant.openvpn-client-profile-downloaded", profileID+"/"+endpointID); err != nil {
		fail(w, http.StatusServiceUnavailable, "required audit unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/x-openvpn-profile")
	w.Header().Set("Content-Disposition", `attachment; filename="`+endpointID+`.ovpn"`)
	_, _ = w.Write([]byte(artifact.Content))
}
