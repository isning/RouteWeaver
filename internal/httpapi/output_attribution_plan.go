package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

type attributedDeploymentPlan struct {
	Deployment ServerDeployment
	Writes     []store.RecordWrite
	Bindings   []store.EntryAdmissionBinding
	Compares   []store.RecordCompare
}

func (h *server) prepareAttributedDeployment(in attributedOutputIntent, deploymentID string, now time.Time) (attributedDeploymentPlan, error) {
	out := attributedDeploymentPlan{}
	if in.State != "reserved" && in.State != "provisioning" {
		return out, fmt.Errorf("output intent is not provisioning")
	}
	if !now.Before(in.Deadline) {
		return out, fmt.Errorf("output provisioning expired")
	}
	var original json.RawMessage
	if err := h.s.Get("server-deployments", deploymentID, &original); err != nil {
		return out, err
	}
	if err := json.Unmarshal(original, &out.Deployment); err != nil {
		return out, err
	}
	out.Compares = append(out.Compares, store.RecordCompare{Kind: "server-deployments", ID: deploymentID, Expected: original})
	rates, err := h.s.Rates()
	if err != nil {
		return out, err
	}
	routeCompared := map[string]bool{}
	for _, plan := range in.Plans {
		if plan.Grant.DeploymentID != deploymentID {
			continue
		}
		found := false
		principal := plan.Principal
		grant := plan.Grant
		for i := range out.Deployment.IR.Programs {
			program := &out.Deployment.IR.Programs[i]
			if program.Instance.ID != plan.InstanceID || program.Listener.ID != plan.EntryID {
				continue
			}
			if !render.IsManagedServerTarget(program.Instance.AdapterID, program.Instance.Version) {
				return out, fmt.Errorf("unsupported managed runtime")
			}
			for _, existing := range program.Principals {
				sameUUID := principal.Credential.UUID != "" && strings.EqualFold(existing.Credential.UUID, principal.Credential.UUID)
				samePassword := principal.Credential.Password != "" && existing.Credential.Password == principal.Credential.Password
				if existing.SubjectID == principal.SubjectID || sameUUID || samePassword {
					return out, fmt.Errorf("principal already exists; recover its migration instead of reprovisioning")
				}
			}
			var route domain.PublishedRoute
			var routeRaw json.RawMessage
			if err := h.s.Get("published-routes", grant.RouteID, &routeRaw); err != nil {
				return out, err
			}
			if err := json.Unmarshal(routeRaw, &route); err != nil {
				return out, err
			}
			if h.routeServerDeploymentID(nil, route) != deploymentID || route.Path.Entry != plan.EntryID {
				return out, fmt.Errorf("output route no longer matches its managed entry")
			}
			if !routeCompared[route.ID] {
				out.Compares = append(out.Compares, store.RecordCompare{Kind: "published-routes", ID: route.ID, Expected: routeRaw})
				routeCompared[route.ID] = true
			}
			endpoints := make([]domain.ManagedEndpoint, 0, len(route.EndpointIDs))
			for _, endpointID := range route.EndpointIDs {
				var endpoint *domain.ManagedEndpoint
				for j := range out.Deployment.IR.Programs {
					if out.Deployment.IR.Programs[j].Listener.ID == endpointID {
						if endpoint != nil {
							return out, fmt.Errorf("output route listener is ambiguous")
						}
						copy := out.Deployment.IR.Programs[j].Listener
						endpoint = &copy
					}
				}
				if endpoint == nil {
					return out, fmt.Errorf("output route listener disappeared")
				}
				endpoints = append(endpoints, *endpoint)
			}
			if len(endpoints) > 1 {
				baseAction, err := h.publishedPathAction(out.Deployment.IR, route, endpoints)
				if err != nil {
					return out, err
				}
				action, transitBindings, issued, err := h.provisionPublishedTransit(&out.Deployment.IR, route, endpoints, principal, baseAction)
				if err != nil {
					return out, err
				}
				principal.Action = action
				grant.RouteAction = action
				grant.TransitCredentials = transitBindings
				for _, record := range issued {
					key := strings.ToLower(record.Credential.UUID)
					if key == "" {
						key = "password:" + record.Credential.Password
					}
					issuedID := record.InstanceID + ":" + auth.Digest(key)
					var previous string
					if err := h.s.Get("issued-principal-credentials", issuedID, &previous); err == nil {
						return out, fmt.Errorf("transit credential was already issued")
					} else if err != store.ErrNotFound {
						return out, err
					}
					out.Compares = append(out.Compares, store.RecordCompare{Kind: "issued-principal-credentials", ID: issuedID})
					out.Writes = append(out.Writes, store.RecordWrite{Kind: "issued-principal-credentials", ID: issuedID, Value: principal.SubjectID})
					if record.Managed {
						out.Bindings = append(out.Bindings, store.EntryAdmissionBinding{
							ID:                principal.SubjectID,
							InstanceID:        record.InstanceID,
							EntryID:           record.EndpointID,
							SubjectID:         principal.SubjectID,
							UserID:            in.Owner,
							RouteID:           grant.RouteID,
							GrantID:           grant.ID,
							CredentialVersion: grant.CredentialVersion,
							OutputID:          in.ID,
							OutputRevision:    in.Revision,
							TransitRelay:      true,
						})
					}
				}
			}
			program.Principals = append(program.Principals, principal)
			found = true
		}
		if !found {
			return out, fmt.Errorf("authorized entry disappeared")
		}
		if grant.UserID != in.Owner || grant.OutputID != in.ID || grant.OutputRevision != in.Revision {
			return out, fmt.Errorf("invalid output credential plan")
		}
		out.Bindings = append(out.Bindings, store.EntryAdmissionBinding{ID: plan.Principal.SubjectID, InstanceID: plan.InstanceID, EntryID: plan.EntryID, SubjectID: plan.Principal.SubjectID, UserID: in.Owner, RouteID: grant.RouteID, GrantID: grant.ID, CredentialVersion: grant.CredentialVersion, OutputID: in.ID, OutputRevision: in.Revision})
		rateID := ""
		rateAt := time.Time{}
		for _, rate := range rates {
			if rate.RouteID == grant.RouteID && !rate.EffectiveAt.After(now) && rate.EffectiveAt.After(rateAt) {
				rateID = rate.ID
				rateAt = rate.EffectiveAt
			}
		}
		meter := store.MeterBinding{ID: plan.Principal.SubjectID, InstanceID: plan.InstanceID, SubjectID: plan.Principal.SubjectID, UserID: in.Owner, RouteID: grant.RouteID, PolicyRevision: plan.Principal.PolicyRevision, CycleID: plan.Principal.CycleID, MeasurementLayer: entrypolicy.MeasurementLayer, LedgerMode: "admission-budget", RateID: rateID, EffectiveAt: now}
		meterRecord, err := store.MeterBindingRecord(meter)
		if err != nil {
			return out, err
		}
		credKey := strings.ToLower(principal.Credential.UUID)
		if credKey == "" {
			credKey = "password:" + principal.Credential.Password
		}
		issuedID := plan.InstanceID + ":" + auth.Digest(credKey)
		writes := []store.RecordWrite{{Kind: store.TenantKind(in.Owner, "platform-entries"), ID: grant.ID, Value: grant}, {Kind: store.TenantKind(in.Owner, "entry-versions"), ID: grant.ID + ":" + grant.CredentialVersion, Value: connectionDigest(grant.Connection)}, {Kind: "issued-principal-credentials", ID: issuedID, Value: principal.SubjectID}, meterRecord}
		for _, w := range writes {
			out.Compares = append(out.Compares, store.RecordCompare{Kind: w.Kind, ID: w.ID})
			out.Writes = append(out.Writes, w)
		}
	}
	if len(out.Bindings) == 0 {
		return out, fmt.Errorf("no planned managed principals for deployment")
	}
	if _, err := render.DefaultServers().Render(out.Deployment.IR); err != nil {
		return out, err
	}
	out.Deployment.UpdatedAt = now
	return out, nil
}
