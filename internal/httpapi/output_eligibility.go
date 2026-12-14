package httpapi

import (
	"errors"
	"fmt"
	"routeweaver/internal/domain"
	"routeweaver/internal/store"
	"time"
)

type outputAccessState string

const (
	outputAccessReady outputAccessState = "ready"
)

var (
	errOutputAccessUnavailable = errors.New("subscription is currently unavailable")
	errOutputAccessUnknown     = errors.New("subscription availability could not be checked")
)

func (h *server) verifyOutputDependencies(owner string, output Output, overview Overview) error {
	for _, dep := range output.PlatformDependencies {
		if !domain.ValidID(dep.ID) || !domain.ValidID(dep.RouteID) {
			return errOutputAccessUnavailable
		}
		var grant PublicEntryGrant
		if err := h.s.TenantGet(owner, "platform-entries", dep.ID, &grant); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errOutputAccessUnavailable
			}
			return fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
		}
		if grant.ID != dep.ID || grant.UserID != owner || grant.Revoked || grant.RouteID != dep.RouteID || !domain.ValidID(grant.CredentialVersion) {
			return errOutputAccessUnavailable
		}
		if !overview.EffectivePolicy.AllowsRoute(grant.RouteID) {
			return errOutputAccessUnavailable
		}
		if grant.StaticPrincipal && overview.EffectivePolicy.RequiresRuntimeLimits() {
			return errOutputAccessUnavailable
		}
		if grant.ParentGrantID != "" {
			var parent PublicEntryGrant
			if err := h.s.TenantGet(owner, "platform-entries", grant.ParentGrantID, &parent); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return errOutputAccessUnavailable
				}
				return fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
			}
			if parent.ID != grant.ParentGrantID || parent.UserID != owner || parent.Revoked || parent.RouteID != grant.RouteID {
				return errOutputAccessUnavailable
			}
		}
		if grant.PublishedRouteID != "" {
			if grant.PublishedRouteID != grant.RouteID || !domain.ValidID(grant.SubjectID) || !domain.ValidID(grant.DeploymentID) {
				return errOutputAccessUnavailable
			}
		} else {
			var managed domain.PublishedRoute
			if err := h.s.Get("published-routes", grant.RouteID, &managed); err == nil {
				return errOutputAccessUnavailable
			} else if !errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
			}
		}
	}
	return nil
}

// canFallbackToStoredOutput verifies that falling back to storedOutput after a
// live-render failure will not bypass a newly added or revoked platform entry
// on the underlying Profile.
func (h *server) canFallbackToStoredOutput(owner string, stored Output) error {
	var p Profile
	if err := h.s.TenantGet(owner, "profiles", stored.ProfileID, &p); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	if len(p.PlatformEntryIDs) == 0 {
		return nil
	}
	overview, err := h.overview(owner, time.Now())
	if err != nil || overview.Status != "active" {
		return fmt.Errorf("subscription access inactive")
	}
	for _, entryID := range p.PlatformEntryIDs {
		if !domain.ValidID(entryID) {
			return fmt.Errorf("platform entry is invalid")
		}
		var grant PublicEntryGrant
		if err := h.s.TenantGet(owner, "platform-entries", entryID, &grant); err != nil {
			return fmt.Errorf("platform entry is unavailable")
		}
		if grant.ID != entryID || grant.UserID != owner || grant.Revoked || !domain.ValidID(grant.CredentialVersion) {
			return fmt.Errorf("platform entry is revoked")
		}
		if !overview.EffectivePolicy.AllowsRoute(grant.RouteID) {
			return fmt.Errorf("platform route is not entitled")
		}
		if grant.StaticPrincipal && overview.EffectivePolicy.RequiresRuntimeLimits() {
			return fmt.Errorf("platform entry does not enforce required runtime limits")
		}
	}
	return nil
}

// outputAccessReadiness checks whether the owning account is active and allowed
// to access its published subscription without blocking on per-node applied proof.
func (h *server) outputAccessReadiness(owner string, output Output) (outputAccessState, error) {
	var account store.Account
	if err := h.s.Get("accounts", owner, &account); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", errOutputAccessUnavailable
		}
		return "", fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
	}
	var user domain.User
	if err := h.s.Get("users", owner, &user); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", errOutputAccessUnavailable
		}
		return "", fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
	}
	if account.ID != owner || account.Disabled || account.Retired || user.ID != owner || !user.Enabled {
		return "", errOutputAccessUnavailable
	}
	if len(output.PlatformDependencies) == 0 {
		policy, err := h.s.EffectivePolicy(owner, time.Now())
		if err != nil {
			return "", fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
		}
		if policy.Status == "not-started" {
			return "", errOutputAccessUnavailable
		}
		return outputAccessReady, nil
	}
	overview, err := h.overview(owner, time.Now())
	if err != nil {
		return "", fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
	}
	if overview.Status != "active" {
		return "", errOutputAccessUnavailable
	}
	if err := h.verifyOutputDependencies(owner, output, overview); err != nil {
		return "", err
	}
	return outputAccessReady, nil
}

// authorizeOutputDelivery verifies account and route/grant authorization for
// published feeds without failing closed on node-level manifest confirmation lag.
func (h *server) authorizeOutputDelivery(owner string, output Output) (*Overview, error) {
	var account store.Account
	var user domain.User
	if err := h.s.Get("accounts", owner, &account); err != nil || account.ID != owner || account.Disabled || account.Retired {
		return nil, fmt.Errorf("subscription account is unavailable")
	}
	if err := h.s.Get("users", owner, &user); err != nil || user.ID != owner || !user.Enabled {
		return nil, fmt.Errorf("subscription account is unavailable")
	}
	if len(output.PlatformDependencies) == 0 {
		policy, err := h.s.EffectivePolicy(owner, time.Now())
		if err != nil {
			return nil, fmt.Errorf("subscription authorization could not be checked: %w", err)
		}
		if policy.Status == "not-started" {
			return nil, fmt.Errorf("subscription authorization has not started")
		}
		return nil, nil
	}
	overview, err := h.overview(owner, time.Now())
	if err != nil || overview.Status != "active" {
		return nil, fmt.Errorf("subscription access inactive")
	}
	if err := h.verifyOutputDependencies(owner, output, overview); err != nil {
		return nil, fmt.Errorf("subscription entry access is unavailable")
	}
	return &overview, nil
}
