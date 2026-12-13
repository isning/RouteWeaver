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
	outputAccessReady       outputAccessState = "ready"
	outputEntryUnconfirmed  outputAccessState = "OUTPUT_ENTRY_UNCONFIRMED"
	outputRepublishRequired outputAccessState = "OUTPUT_REPUBLISH_REQUIRED"
)

var (
	errOutputAccessUnavailable = errors.New("subscription is currently unavailable")
	errOutputAccessUnknown     = errors.New("subscription availability could not be checked")
)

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
	return outputAccessReady, nil
}

// authorizeOutputDelivery verifies account authorization for published feeds
// without failing closed on node-level manifest confirmation lag.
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
	return &overview, nil
}
