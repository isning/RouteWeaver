package httpapi

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/store"
)

type independentMeteringEligibility struct {
	Available bool   `json:"available"`
	Required  bool   `json:"required"`
	Reason    string `json:"reason,omitempty"`
}

type independentEligibilityError struct {
	reason string
	err    error
}

func (e *independentEligibilityError) Error() string { return e.err.Error() }
func (e *independentEligibilityError) Unwrap() error { return e.err }
func meteringUnavailable(reason string, err error) error {
	return &independentEligibilityError{reason, err}
}

func platformOnlyProfile(p Profile) bool {
	if len(p.PlatformEntryIDs) == 0 || len(p.SourceIDs) != 0 || p.CollectionID != "" {
		return false
	}
	for _, endpoint := range p.IR.Endpoints {
		if endpoint.Origin == "imported" {
			return false
		}
	}
	return true
}

func (h *server) routeServerDeploymentID(proof *preparedFleet, route domain.PublishedRoute) string {
	if !strings.HasPrefix(route.DeploymentID, "path_") || route.Path.Entry == "" {
		return route.DeploymentID
	}
	var ep domain.ManagedEndpoint
	if proof != nil {
		if h.fleetRead(proof, "managed-endpoints", route.Path.Entry, &ep, false) == nil && ep.InstanceID != "" {
			return "instdeploy_" + ep.InstanceID
		}
	} else if h.s.Get("managed-endpoints", route.Path.Entry, &ep) == nil && ep.InstanceID != "" {
		return "instdeploy_" + ep.InstanceID
	}
	return route.DeploymentID
}

// requiresIndependentMetering checks whether a platform-only profile must go
// through per-output independent credential provisioning. ForwardingPath-backed
// entries share operator-provisioned per-account principals by default unless
// an administrator has explicitly enabled a PrincipalDelegation covering them.
// Legacy ServerDeployment-owned routes continue to require independent metering.
func (h *server) requiresIndependentMetering(owner string, p Profile, inputs *templateInputs, now time.Time) (bool, error) {
	if !platformOnlyProfile(p) {
		return false, nil
	}
	for _, entryID := range p.PlatformEntryIDs {
		var g PublicEntryGrant
		var err error
		if inputs != nil {
			err = inputs.TenantGet(owner, "platform-entries", entryID, &g)
		} else {
			err = h.s.TenantGet(owner, "platform-entries", entryID, &g)
		}
		if err != nil {
			return true, nil
		}
		var fp domain.ForwardingPath
		if err := h.s.Get("forwarding-paths", g.RouteID, &fp); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return true, nil
			}
			return false, err
		}
		candidates := []string{g.DeploymentID}
		var route domain.PublishedRoute
		if h.s.Get("published-routes", g.RouteID, &route) == nil {
			if eff := h.routeServerDeploymentID(nil, route); eff != "" && !containsID(candidates, eff) {
				candidates = append(candidates, eff)
			}
		}
		for _, depID := range candidates {
			if depID == "" {
				continue
			}
			var cap principalDelegation
			if h.s.Get("principal-delegations", depID, &cap) == nil && cap.Enabled && now.Before(cap.ExpiresAt) && containsID(cap.AllowedRouteIDs, g.RouteID) {
				return true, nil
			}
		}
	}
	return false, nil
}

// Reuse the actual reservation preparation, including capability, applied runtime,
// policy and capacity checks. This discards the private candidate: no reservation,
// credential, service job, or configuration is persisted or returned. The eventual
// POST still performs its own atomic authorization and configuration comparisons.
func (h *server) independentMeteringEligibility(owner string, in outputCreationRequest) independentMeteringEligibility {
	result := independentMeteringEligibility{Reason: "unavailable"}
	var p Profile
	if err := h.s.TenantGet(owner, "profiles", in.ProfileID, &p); err != nil {
		return result
	}
	if !platformOnlyProfile(p) {
		result.Reason = "not_platform_only"
		return result
	}
	now := time.Now().UTC()
	required, err := h.requiresIndependentMetering(owner, p, nil, now)
	if err != nil {
		return result
	}
	if !required {
		result.Required = false
		result.Reason = "not_required"
		return result
	}
	result.Required = true
	if len(p.PlatformEntryIDs) > 16 {
		result.Reason = "entry_limit"
		return result
	}
	// A preview establishes a new review, not a reservation of a previous digest.
	in.PreviewDigest = nil
	_, _, err = h.prepareAttributedOutputReservation(owner, in, "", now)
	if err == nil {
		result.Available = true
		result.Reason = ""
		return result
	}
	var classified *independentEligibilityError
	if errors.As(err, &classified) {
		result.Reason = classified.reason
	} else if errors.Is(err, store.ErrAttributionCapacity) {
		result.Reason = "capacity_reached"
	}
	return result
}

var errIndependentMeteringRequired = fmt.Errorf("platform-only subscriptions require independent metering; review and provision independent credentials")
