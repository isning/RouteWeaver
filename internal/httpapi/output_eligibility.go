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

// outputAccessReadiness reports an as-of delivery decision only to the owner.
// It does not publish, rotate, or weaken the feed/bundle's final authorization.
// Authorize every frozen dependency before examining any application proof.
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
	allowed := map[string]bool{}
	for _, route := range overview.Routes {
		allowed[route.ID] = true
	}
	grants := make([]PublicEntryGrant, 0, len(output.PlatformDependencies))
	for _, dependency := range output.PlatformDependencies {
		var grant PublicEntryGrant
		if err := h.s.TenantGet(owner, "platform-entries", dependency.ID, &grant); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return "", errOutputAccessUnavailable
			}
			return "", fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
		}
		if grant.ID != dependency.ID || grant.UserID != owner || grant.Revoked || !allowed[grant.RouteID] || (grant.StaticPrincipal && overview.EffectivePolicy.RequiresRuntimeLimits()) {
			return "", errOutputAccessUnavailable
		}
		// An entry moving to another route is not a newer credential for the
		// same intended identity. Never suggest republishing that mismatch.
		if grant.RouteID != dependency.RouteID || !domain.ValidID(grant.CredentialVersion) {
			return "", errOutputAccessUnavailable
		}
		if grant.PublishedRouteID != "" {
			if grant.PublishedRouteID != grant.RouteID || !domain.ValidID(grant.SubjectID) || !domain.ValidID(grant.DeploymentID) {
				return "", errOutputAccessUnavailable
			}
		} else {
			// Keep the existing guard against configured legacy credentials
			// impersonating a managed, application-confirmed entry.
			var managed domain.PublishedRoute
			if err := h.s.Get("published-routes", grant.RouteID, &managed); err == nil {
				return "", errOutputAccessUnavailable
			} else if !errors.Is(err, store.ErrNotFound) {
				return "", fmt.Errorf("%w: %w", errOutputAccessUnknown, err)
			}
		}
		grants = append(grants, grant)
	}
	unconfirmed, changed := false, false
	var unexpected error
	for index, grant := range grants {
		connection := grant.Connection
		if grant.PublishedRouteID != "" {
			resolved, err := h.probeEffectivePublishedGrant(grant)
			if err != nil {
				if errors.Is(err, errPublishedProofUnconfirmed) || errors.Is(err, domain.ErrPublishedPrincipalNotInManifest) {
					unconfirmed = true
				} else if unexpected == nil {
					unexpected = err
				}
				continue
			}
			connection = resolved
		}
		dependency := output.PlatformDependencies[index]
		changed = changed || grant.CredentialVersion != dependency.CredentialVersion || connectionDigest(connection) != dependency.ConnectionDigest
	}
	// The order of dependencies cannot turn an unknown/pending entry into
	// permission to update an Output that is not currently deliverable.
	if unexpected != nil {
		return "", fmt.Errorf("%w: %w", errOutputAccessUnknown, unexpected)
	}
	if unconfirmed {
		return outputEntryUnconfirmed, nil
	}
	if changed {
		return outputRepublishRequired, nil
	}
	return outputAccessReady, nil
}

// authorizeOutputDelivery checks the account authorization for every published
// feed. Private output delivery does not itself consume platform quota; only an
// output using frozen platform credentials receives the overview for metadata.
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
	var attributedByGrant map[string]string
	var attributedReader attributedOutputReader
	if output.Attribution != nil {
		attributedByGrant = make(map[string]string, len(output.Attribution.Grants))
		for profileEntryID, grantID := range output.Attribution.Grants {
			attributedByGrant[grantID] = profileEntryID
		}
		attributedReader = attributedOutputReader{
			inputs:      newTemplateInputs(h.s),
			owner:       owner,
			outputID:    output.ID,
			attribution: output.Attribution,
		}
	}
	for _, dependency := range output.PlatformDependencies {
		var entry domain.ClientEndpoint
		var err error
		if output.Attribution != nil {
			if profileEntryID, ok := attributedByGrant[dependency.ID]; ok {
				entry, err = h.resolveEntryWithReader(owner, profileEntryID, attributedReader)
			} else {
				err = fmt.Errorf("isolated credential does not belong to this output")
			}
		} else {
			entry, err = h.resolveEntry(owner, dependency.ID)
		}
		if err != nil || len(entry.Provenance) != 1 || entry.Provenance[0].SourceID != dependency.RouteID || entry.Provenance[0].SnapshotID != dependency.CredentialVersion || connectionDigest(entry.Connection) != dependency.ConnectionDigest {
			return nil, fmt.Errorf("published platform credentials are no longer eligible; publish an updated subscription")
		}
	}
	return &overview, nil
}
