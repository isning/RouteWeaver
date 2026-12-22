package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"errors"
	"github.com/go-chi/chi/v5"
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"strings"
	"time"
)

type Settings struct {
	Logo         string `json:"logo,omitempty"`
	Name         string `json:"name"`
	Timezone     string `json:"timezone"`
	Registration string `json:"registration"`
}

type batchUserQuotaRequest struct {
	UserIDs    []string `json:"userIds" minItems:"2" maxItems:"100" uniqueItems:"true"`
	QuotaBytes *int64   `json:"quotaBytes" minimum:"0" doc:"Base quota in bytes. Zero removes the base quota limit."`
}

type batchUserEnabledRequest struct {
	UserIDs []string `json:"userIds" minItems:"2" maxItems:"100" uniqueItems:"true"`
	Enabled *bool    `json:"enabled"`
}

type batchUserResetRequest struct {
	UserIDs     []string `json:"userIds" minItems:"2" maxItems:"100" uniqueItems:"true"`
	OperationID string   `json:"operationId" pattern:"^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$"`
	Reason      string   `json:"reason" minLength:"1" maxLength:"1024" doc:"Nonblank reset reason, limited to 1024 UTF-8 bytes after trimming."`
}

type batchUserExpiryRequest struct {
	UserIDs   []string `json:"userIds" minItems:"2" maxItems:"100" uniqueItems:"true"`
	ExpiresAt *string  `json:"expiresAt" doc:"RFC3339 timestamp, or an empty string to clear the expiration."`
}

type batchUserServicePauseRequest struct {
	UserIDs []string `json:"userIds" minItems:"2" maxItems:"100" uniqueItems:"true"`
	Paused  *bool    `json:"paused"`
}

type batchUserServiceRequest struct {
	UserIDs   []string `json:"userIds" minItems:"2" maxItems:"100" uniqueItems:"true"`
	ServiceID string   `json:"serviceId" pattern:"^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$"`
}

type batchUserLimitOverrideRequest struct {
	UserIDs []string `json:"userIds" minItems:"2" maxItems:"100" uniqueItems:"true"`
	Field   string   `json:"field" enum:"onlineIpLimit,connectionLimit,entryRateBps"`
	Value   *int64   `json:"value,omitempty" minimum:"0" doc:"For entryRateBps, bytes per second. Zero removes the limit. Omit to inherit each user's plan/group value."`
}

type batchUserUpdateResponse struct {
	Users int `json:"users" doc:"Number of users selected in the request, including unchanged users."`
}

func (h *server) registerAdmin(r chi.Router) {
	h.registerSubscriptionOriginAdmin(r)
	h.registerSubscriptionDeliveryAdmin(r)
	h.registerAccessPolicyAdmin(r)
	h.registerFleetAdmin(r)
	h.registerIPMetadataAdmin(r)
	h.registerNodeObservationAdmin(r)
	h.registerCoreDiagnosticAdmin(r)
	h.registerRawCoreLogAdmin(r)
	h.registerEntryAdmin(r)
	h.registerAgentAdmin(r)
	h.registerServerAdmin(r)
	h.registerXrayGeoCatalog(r)
	h.registerPublishedRouteAdmin(r)
	r.Get("/users/{id}/entitlement", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		o, e := h.overviewContext(r.Context(), id, time.Now())
		if e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, o.Entitlement)
	})
	r.Post("/invites", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name           string `json:"name"`
			Email          string `json:"email"`
			Role           string `json:"role"`
			GroupID        string `json:"groupId,omitempty"`
			ExpiresInHours int    `json:"expiresInHours"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Role == "" {
			in.Role = "user"
		}
		if in.ExpiresInHours == 0 {
			in.ExpiresInHours = 24
		}
		if in.ExpiresInHours < 1 || in.ExpiresInHours > 168 {
			fail(w, 400, "invite expiry must be 1–168 hours")
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" {
			fail(w, 400, "invite name is required")
			return
		}
		normEmail, err := store.NormalizeInviteEmail(in.Email)
		if err != nil {
			fail(w, 400, "valid invite email is required")
			return
		}
		in.Email = normEmail
		in.GroupID = strings.TrimSpace(in.GroupID)
		if in.GroupID != "" {
			var ug service.Group
			if !domain.ValidID(in.GroupID) || h.s.Get("user-groups", in.GroupID, &ug) != nil {
				fail(w, 422, "selected user group not found")
				return
			}
		}
		v, token, e := h.s.CreateInvite(in.Name, in.Email, in.Role, time.Now().Add(time.Duration(in.ExpiresInHours)*time.Hour), in.GroupID)
		if e != nil {
			storeError(w, e)
			return
		}
		h.s.Audit(current(r).Account.ID, "invite.created", v.ID)
		resp := map[string]any{"id": v.ID, "token": token, "name": v.Name, "email": v.Email, "role": v.Role, "expiresAt": v.ExpiresAt}
		if v.GroupID != "" {
			resp["groupId"] = v.GroupID
		}
		writeJSON(w, 201, resp)
	})
	r.Post("/invites/batch", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Recipients     []store.InviteBatchRecipient `json:"recipients"`
			Role           string                       `json:"role"`
			GroupID        string                       `json:"groupId,omitempty"`
			ExpiresInHours int                          `json:"expiresInHours"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Role == "" {
			in.Role = "user"
		}
		if in.ExpiresInHours == 0 {
			in.ExpiresInHours = 24
		}
		if len(in.Recipients) < 1 || len(in.Recipients) > store.MaxInviteBatch || in.ExpiresInHours < 1 || in.ExpiresInHours > 168 ||
			(in.Role != "user" && in.Role != "admin") {
			fail(w, 400, "invalid invitation count, role or expiry")
			return
		}
		for i, rec := range in.Recipients {
			in.Recipients[i].Name = strings.TrimSpace(rec.Name)
			if in.Recipients[i].Name == "" {
				fail(w, 400, "each invitation must have a name")
				return
			}
			normEmail, err := store.NormalizeInviteEmail(rec.Email)
			if err != nil {
				fail(w, 400, "each invitation must have a valid email")
				return
			}
			in.Recipients[i].Email = normEmail
		}
		in.GroupID = strings.TrimSpace(in.GroupID)
		if in.GroupID != "" {
			var ug service.Group
			if !domain.ValidID(in.GroupID) || h.s.Get("user-groups", in.GroupID, &ug) != nil {
				fail(w, 422, "selected user group not found")
				return
			}
		}
		expires := time.Now().Add(time.Duration(in.ExpiresInHours) * time.Hour)
		receipts, err := h.s.CreateInviteBatch(current(r).Account.ID, in.Recipients, in.Role, expires, in.GroupID)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 201, map[string]any{"invitations": receipts})
	})
	r.Get("/services", func(w http.ResponseWriter, r *http.Request) { h.listGlobal(w, "services") })
	savePlan := func(w http.ResponseWriter, r *http.Request) {
		var v service.Plan
		if !decode(w, r, &v) {
			return
		}
		if !domain.ValidID(v.ID) || v.Name == "" || v.QuotaBytes < 0 || v.OnlineIPLimit < 0 || v.ConnectionLimit < 0 || v.EntryRateBPS < 0 {
			fail(w, 400, "invalid service plan")
			return
		}
		if id := chi.URLParam(r, "id"); id != "" && id != v.ID {
			fail(w, 400, "id mismatch")
			return
		}
		validationPolicy := v.Cycle
		if validationPolicy.Anchor.IsZero() {
			validationPolicy.Anchor = time.Now()
		}
		if e := validationPolicy.Validate(); e != nil {
			storeError(w, e)
			return
		}
		st, e := h.s.State()
		if e != nil {
			fail(w, 500, "cannot read routes")
			return
		}
		known := map[string]bool{}
		for _, x := range st.Routes {
			known[x.ID] = true
		}
		managed, e := h.s.List("published-routes")
		if e != nil {
			storeError(w, e)
			return
		}
		for _, raw := range managed {
			var route domain.PublishedRoute
			if e = json.Unmarshal(raw, &route); e != nil {
				storeError(w, e)
				return
			}
			known[route.ID] = true
		}
		for _, id := range v.RouteIDs {
			if !known[id] {
				fail(w, 400, "service references unknown route")
				return
			}
		}
		if e = h.s.PutServicePlan(v); e != nil {
			storeError(w, e)
			return
		}
		h.s.Audit(current(r).Account.ID, "service.saved", v.ID)
		h.ensureEntitledForwardingPathGrantsForUsers(current(r).Account.ID, nil)
		writeJSON(w, 200, v)
	}
	r.Post("/services", savePlan)
	r.Put("/services/{id}", savePlan)
	r.Delete("/services/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if !domain.ValidID(id) {
			fail(w, 400, "invalid service plan id")
			return
		}
		var existing service.Plan
		if err := h.s.Get("services", id, &existing); err != nil {
			storeError(w, err)
			return
		}
		var refGroups []service.Group
		if groupRaws, err := h.s.List("user-groups"); err == nil {
			for _, raw := range groupRaws {
				var g service.Group
				if json.Unmarshal(raw, &g) == nil && g.ServiceID == id {
					refGroups = append(refGroups, g)
				}
			}
		}
		var refEntitlements []service.Entitlement
		if entRaws, err := h.s.List("entitlements"); err == nil {
			for _, raw := range entRaws {
				var ent service.Entitlement
				if json.Unmarshal(raw, &ent) == nil && ent.ServiceID == id {
					refEntitlements = append(refEntitlements, ent)
				}
			}
		}
		groupCount := len(refGroups)
		userCount := len(refEntitlements)
		reassignTo := strings.TrimSpace(r.URL.Query().Get("reassignTo"))
		detachUsers := r.URL.Query().Get("detachUsers") == "true"
		if groupCount > 0 || userCount > 0 {
			if reassignTo != "" {
				if !domain.ValidID(reassignTo) || reassignTo == id {
					fail(w, http.StatusBadRequest, "目标服务方案无效")
					return
				}
				var target service.Plan
				if err := h.s.Get("services", reassignTo, &target); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						fail(w, http.StatusBadRequest, "目标服务方案不存在")
						return
					}
					storeError(w, err)
					return
				}
				for _, g := range refGroups {
					g.ServiceID = reassignTo
					if err := h.s.Put("user-groups", g.ID, g); err != nil {
						storeError(w, err)
						return
					}
				}
				for _, ent := range refEntitlements {
					ent.ServiceID = reassignTo
					if err := h.s.Put("entitlements", ent.UserID, ent); err != nil {
						storeError(w, err)
						return
					}
				}
			} else if detachUsers && groupCount == 0 {
				for _, ent := range refEntitlements {
					ent.ServiceID = ""
					if err := h.s.Put("entitlements", ent.UserID, ent); err != nil {
						storeError(w, err)
						return
					}
				}
			} else {
				var refs []string
				if groupCount > 0 {
					refs = append(refs, fmt.Sprintf("%d 个用户组", groupCount))
				}
				if userCount > 0 {
					refs = append(refs, fmt.Sprintf("%d 位用户", userCount))
				}
				writeJSON(w, http.StatusConflict, map[string]any{
					"detail":     fmt.Sprintf("该服务方案仍被 %s 引用，请先解除关联后再删除", strings.Join(refs, "、")),
					"code":       "SERVICE_IN_USE",
					"groupCount": groupCount,
					"userCount":  userCount,
				})
				return
			}
		}
		if err := h.s.Remove("services", id); err != nil {
			storeError(w, err)
			return
		}
		_ = h.s.Audit(current(r).Account.ID, "service.deleted", id)
		writeJSON(w, 200, map[string]any{
			"deleted":       true,
			"id":            id,
			"reassignedTo":  reassignTo,
			"detachedUsers": detachUsers && groupCount == 0 && userCount > 0,
			"updatedGroups": groupCount,
			"updatedUsers":  userCount,
		})
	})
	r.Get("/settings", func(w http.ResponseWriter, r *http.Request) {
		v := Settings{Name: "RouteWeaver", Timezone: "UTC+8", Registration: "invite"}
		if e := h.s.Get("settings", "platform", &v); e != nil && e != store.ErrNotFound {
			fail(w, 500, "cannot read settings")
			return
		}
		writeJSON(w, 200, v)
	})
	r.Put("/settings", func(w http.ResponseWriter, r *http.Request) {
		var v Settings
		if !decode(w, r, &v) {
			return
		}
		if !validBranding(v.Name, v.Logo) {
			fail(w, 400, "invalid platform name or logo; use PNG, JPEG or safe SVG up to 128 KiB")
			return
		}
		if v.Timezone == "" {
			fail(w, 400, "timezone required")
			return
		}
		if _, err := service.DisplayLocation(v.Timezone); err != nil {
			fail(w, 400, "invalid timezone")
			return
		}
		if v.Registration != "invite" && v.Registration != "closed" {
			fail(w, 400, "registration must be invite or closed")
			return
		}
		if e := h.s.Put("settings", "platform", v); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, v)
	})
	r.Get("/rates", func(w http.ResponseWriter, r *http.Request) {
		v, e := h.s.Rates()
		if e != nil {
			fail(w, 500, "cannot read rates")
			return
		}
		writeJSON(w, 200, v)
	})
	r.Post("/rates", func(w http.ResponseWriter, r *http.Request) {
		var v service.Rate
		if !decode(w, r, &v) {
			return
		}
		if e := h.s.SetRate(v); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 201, v)
	})
	r.Post("/usage", func(w http.ResponseWriter, r *http.Request) {
		var v store.MeterBatch
		if !decode(w, r, &v) {
			return
		}
		if e := h.s.RecordMeter(v); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	r.Post("/users/batch-quota", func(w http.ResponseWriter, r *http.Request) {
		var input batchUserQuotaRequest
		if !decode(w, r, &input) {
			return
		}
		if input.QuotaBytes == nil {
			fail(w, http.StatusBadRequest, "base quota is required")
			return
		}
		if err := h.s.SetUserQuotaBatch(current(r).Account.ID, input.UserIDs, *input.QuotaBytes); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, batchUserUpdateResponse{Users: len(input.UserIDs)})
	})
	r.Post("/users/batch-enabled", func(w http.ResponseWriter, r *http.Request) {
		var input batchUserEnabledRequest
		if !decode(w, r, &input) {
			return
		}
		if input.Enabled == nil {
			fail(w, http.StatusBadRequest, "enabled status is required")
			return
		}
		if err := h.s.SetUserEnabledBatch(current(r).Account.ID, input.UserIDs, *input.Enabled); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, batchUserUpdateResponse{Users: len(input.UserIDs)})
	})
	r.Post("/users/batch-expiry", func(w http.ResponseWriter, r *http.Request) {
		var input batchUserExpiryRequest
		if !decode(w, r, &input) {
			return
		}
		if input.ExpiresAt == nil {
			fail(w, http.StatusBadRequest, "expiry is required")
			return
		}
		var expiry *time.Time
		if *input.ExpiresAt != "" {
			instant, err := time.Parse(time.RFC3339, *input.ExpiresAt)
			if err != nil {
				fail(w, http.StatusBadRequest, "invalid expiry")
				return
			}
			utc := instant.UTC()
			expiry = &utc
		}
		if err := h.s.SetUserExpiryBatch(current(r).Account.ID, input.UserIDs, expiry); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, batchUserUpdateResponse{Users: len(input.UserIDs)})
	})
	r.Post("/users/batch-service-pause", func(w http.ResponseWriter, r *http.Request) {
		var input batchUserServicePauseRequest
		if !decode(w, r, &input) {
			return
		}
		if input.Paused == nil {
			fail(w, http.StatusBadRequest, "paused status is required")
			return
		}
		if err := h.s.SetUserServicePausedBatch(current(r).Account.ID, input.UserIDs, *input.Paused); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, batchUserUpdateResponse{Users: len(input.UserIDs)})
	})
	r.Post("/users/batch-service", func(w http.ResponseWriter, r *http.Request) {
		var input batchUserServiceRequest
		if !decode(w, r, &input) {
			return
		}
		if input.ServiceID == "" {
			fail(w, http.StatusBadRequest, "service plan is required")
			return
		}
		if err := h.s.SetUserServiceBatch(current(r).Account.ID, input.UserIDs, input.ServiceID); err != nil {
			storeError(w, err)
			return
		}
		h.ensureEntitledForwardingPathGrantsForUsers(current(r).Account.ID, input.UserIDs)
		writeJSON(w, http.StatusOK, batchUserUpdateResponse{Users: len(input.UserIDs)})
	})
	r.Post("/users/batch-limit-override", func(w http.ResponseWriter, r *http.Request) {
		var input batchUserLimitOverrideRequest
		if !decode(w, r, &input) {
			return
		}
		if input.Field != "onlineIpLimit" && input.Field != "connectionLimit" && input.Field != "entryRateBps" {
			fail(w, http.StatusBadRequest, "unsupported user limit field")
			return
		}
		if err := h.s.SetUserLimitOverrideBatch(current(r).Account.ID, input.UserIDs, input.Field, input.Value); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, batchUserUpdateResponse{Users: len(input.UserIDs)})
	})
	r.Put("/users/{id}/entitlement", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		var v service.Entitlement
		if !decode(w, r, &v) {
			return
		}
		v.UserID = id
		now := time.Now().UTC()
		var previous service.Entitlement
		previousErr := h.s.Get("entitlements", id, &previous)
		if previousErr != nil && !errors.Is(previousErr, store.ErrNotFound) {
			storeError(w, previousErr)
			return
		}
		if v.Cycle.Mode == "" && previousErr == nil {
			v.Cycle = previous.Cycle
		}
		if v.ServiceID != "" {
			var p service.Plan
			if e := h.s.Get("services", v.ServiceID, &p); e != nil {
				if errors.Is(e, store.ErrNotFound) {
					fail(w, 400, "unknown service")
					return
				}
				storeError(w, e)
				return
			}
			if v.Cycle.Mode == "" {
				v.Cycle = p.Cycle
			}
		}
		if v.StartsAt.IsZero() {
			if previousErr == nil {
				v.StartsAt = previous.StartsAt
			} else {
				v.StartsAt = time.Now().UTC()
			}
		}
		cycleDefinitionChanged := previousErr != nil || v.Cycle.Mode != previous.Cycle.Mode || v.Cycle.Day != previous.Cycle.Day || v.Cycle.Days != previous.Cycle.Days
		startChanged := previousErr == nil && !v.StartsAt.Equal(previous.StartsAt)
		explicitAnchorChange := !v.Cycle.Anchor.IsZero() && (previousErr != nil || !v.Cycle.Anchor.Equal(previous.Cycle.Anchor))
		switch {
		case v.Cycle.Anchor.IsZero():
			if previousErr == nil && !cycleDefinitionChanged && !startChanged {
				v.Cycle.Anchor = previous.Cycle.Anchor
			} else {
				v.Cycle.Anchor = v.StartsAt
			}
		case cycleDefinitionChanged && !explicitAnchorChange:
			v.Cycle.Anchor = v.StartsAt
		case startChanged && !explicitAnchorChange:
			v.Cycle.Anchor = v.StartsAt
		}
		if v.Cycle.Mode == "" {
			v.Cycle.Mode = "none"
		}
		if e := v.Cycle.Validate(); e != nil {
			fail(w, 400, e.Error())
			return
		}
		if v.ExpiresAt != nil && !v.ExpiresAt.After(v.StartsAt) || v.QuotaOverride != nil && *v.QuotaOverride < 0 {
			fail(w, 400, "invalid expiry or quota")
			return
		}
		change := service.PolicyChange{Entitlement: &v}
		if _, e := h.applyPolicyChangeLWW(change, now); e != nil {
			storeError(w, e)
			return
		}
		h.s.Audit(current(r).Account.ID, "entitlement.saved", id)
		h.ensureEntitledForwardingPathGrantsForUsers(current(r).Account.ID, []string{id})
		writeJSON(w, 200, v)
	})
	r.Post("/users/batch-reset", func(w http.ResponseWriter, r *http.Request) {
		var input batchUserResetRequest
		if !decode(w, r, &input) {
			return
		}
		if err := h.s.ManualResetBatch(current(r).Account.ID, input.OperationID, input.UserIDs, input.Reason, time.Now().UTC()); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, batchUserUpdateResponse{Users: len(input.UserIDs)})
	})
	r.Post("/users/{id}/reset", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reason string `json:"reason"`
		}
		if !decode(w, r, &in) {
			return
		}
		id := chi.URLParam(r, "id")
		if e := h.s.ManualReset(id, in.Reason, time.Now().UTC()); e != nil {
			storeError(w, e)
			return
		}
		h.s.Audit(current(r).Account.ID, "usage.reset", id)
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	r.Get("/audit", func(w http.ResponseWriter, r *http.Request) { h.listGlobal(w, "audit") })
}
func (h *server) listGlobal(w http.ResponseWriter, kind string) {
	v, e := h.s.List(kind)
	if e != nil {
		fail(w, 500, "cannot list records")
		return
	}
	if kind == "core-instances" {
		out := make([]any, 0, len(v))
		for _, raw := range v {
			var inst domain.CoreInstance
			if json.Unmarshal(raw, &inst) != nil {
				fail(w, 500, "cannot read core instances")
				return
			}
			out = append(out, redactCoreInstanceView(inst))
		}
		writeJSON(w, 200, out)
		return
	}
	writeJSON(w, 200, v)
}

type Overview struct {
	QuotaForecast     *store.QuotaForecast    `json:"quotaForecast,omitempty"`
	EffectivePolicy   service.EffectivePolicy `json:"effectivePolicy"`
	AccountingPending bool                    `json:"accountingPending"`
	User              domain.User             `json:"user"`
	Entitlement       service.Entitlement     `json:"entitlement"`
	Service           *service.Plan           `json:"service,omitempty"`
	Usage             service.UsageTotals     `json:"usage"`
	Cycle             service.CycleWindow     `json:"cycle"`
	Status            string                  `json:"status"`
	QuotaBytes        int64                   `json:"quotaBytes"`
	RemainingBytes    *int64                  `json:"remainingBytes"`
	Routes            []OverviewRoute         `json:"routes"`
}
type OverviewRoute struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	RateMicros int64  `json:"rateMicros"`
}

func (h *server) userWeightedUsageContext(ctx context.Context, id string, now time.Time) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	policy, e := h.s.EffectivePolicy(id, now)
	if e != nil {
		return 0, e
	}
	cycle, e := policy.Entitlement.Cycle.Window(now)
	if e != nil {
		return 0, e
	}
	cycle.Start, e = h.s.LastReset(id, cycle.Start, now)
	if e != nil {
		return 0, e
	}
	usage, e := h.s.UsageContext(ctx, id, cycle.Start, now.Add(time.Nanosecond))
	if e != nil {
		return 0, e
	}
	return usage.WeightedBytes, nil
}

func (h *server) overview(id string, now time.Time) (Overview, error) {
	return h.overviewContext(context.Background(), id, now)
}
func (h *server) overviewContext(ctx context.Context, id string, now time.Time) (Overview, error) {
	if err := ctx.Err(); err != nil {
		return Overview{}, err
	}
	v := Overview{Routes: []OverviewRoute{}, Status: "active"}
	if e := h.s.Get("users", id, &v.User); e != nil {
		return v, e
	}
	policy, e := h.s.EffectivePolicy(id, now)
	if e != nil {
		return v, e
	}
	v.EffectivePolicy = policy
	v.Entitlement = policy.Entitlement
	v.Service = policy.Service
	v.QuotaBytes = policy.QuotaBytes
	v.Status = policy.Status
	authorized := map[string]bool{}
	for _, routeID := range policy.RouteIDs {
		authorized[routeID] = true
	}
	v.Cycle, e = v.Entitlement.Cycle.Window(now)
	if e != nil {
		return v, e
	}
	v.Cycle.Start, e = h.s.LastReset(id, v.Cycle.Start, now)
	if e != nil {
		return v, e
	}
	v.Usage, e = h.s.UsageContext(ctx, id, v.Cycle.Start, now.Add(time.Nanosecond))
	if e != nil {
		return v, e
	}
	if v.QuotaBytes > 0 {
		remaining := v.QuotaBytes - v.Usage.WeightedBytes
		if remaining < 0 {
			remaining = 0
		}
		v.RemainingBytes = &remaining
	}
	if v.Status == "active" && v.QuotaBytes > 0 && v.Usage.WeightedBytes >= v.QuotaBytes {
		v.Status = "exhausted"
	}
	v.AccountingPending, e = h.s.HasAccountingHold(id)
	if e != nil {
		return v, e
	}
	st, e := h.s.State()
	if e != nil {
		return v, e
	}
	rates, e := h.s.Rates()
	if e != nil {
		return v, e
	}
	for _, r := range st.Routes {
		assigned := authorized[r.ID]
		if !assigned {
			continue
		}
		rate := service.Rate{Micros: service.RateScale}
		for _, x := range rates {
			if x.RouteID == r.ID && !x.EffectiveAt.After(now) && x.EffectiveAt.After(rate.EffectiveAt) {
				rate = x
			}
		}
		v.Routes = append(v.Routes, OverviewRoute{ID: r.ID, Name: r.Name, RateMicros: rate.Micros, Kind: "legacy-client-chain"})
	}
	managed, e := h.s.List("published-routes")
	if e != nil {
		return v, e
	}
	for _, raw := range managed {
		var route domain.PublishedRoute
		if e = json.Unmarshal(raw, &route); e != nil {
			return v, e
		}
		if !authorized[route.ID] {
			continue
		}
		rate := service.Rate{Micros: service.RateScale}
		for _, x := range rates {
			if x.RouteID == route.ID && !x.EffectiveAt.After(now) && x.EffectiveAt.After(rate.EffectiveAt) {
				rate = x
			}
		}
		v.Routes = append(v.Routes, OverviewRoute{ID: route.ID, Name: route.Name, RateMicros: rate.Micros, Kind: "managed-server-path"})
	}
	return v, nil
}
