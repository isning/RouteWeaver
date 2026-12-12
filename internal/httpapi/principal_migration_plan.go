package httpapi

import (
	"fmt"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strings"
)

// validatePrincipalServiceAddition allows only account principals and the
// route-derived transit connector deltas needed to provision them.
func validatePrincipalServiceAddition(before, after domain.ServerDeploymentIR, owner string, allowedRoutes map[string]bool, maxNew int, routes []domain.PublishedRoute) ([]domain.ServerPrincipal, error) {
	if !domain.ValidID(owner) || maxNew < 1 || maxNew > 100 || len(before.Programs) != len(after.Programs) {
		return nil, fmt.Errorf("invalid bounded principal migration")
	}
	oldHeader, newHeader := before, after
	oldHeader.Programs, newHeader.Programs = nil, nil
	if !reflect.DeepEqual(oldHeader, newHeader) {
		return nil, fmt.Errorf("deployment metadata changed")
	}
	routeByID := map[string]domain.PublishedRoute{}
	for _, route := range routes {
		if allowedRoutes[route.ID] {
			routeByID[route.ID] = route
		}
	}
	identitySeen, credentialSeen := map[string]bool{}, map[string]bool{}
	for _, program := range before.Programs {
		for _, principal := range program.Principals {
			identity := program.Instance.ID + "\x00" + principal.SubjectID
			if identitySeen[identity] {
				return nil, fmt.Errorf("ambiguous existing principal identity")
			}
			identitySeen[identity] = true
			if key := principalCredentialKey(principal.Credential); key != "" {
				credentialSeen[key] = true
			}
		}
	}
	additions := []domain.ServerPrincipal{}
	allowedTransit := map[int]map[string]bool{}
	allowedTemplate := map[int]map[string]bool{}
	allowedDefault := map[int]domain.ActionRef{}
	for i := range before.Programs {
		oldProgram, newProgram := before.Programs[i], after.Programs[i]
		if len(newProgram.Principals) < len(oldProgram.Principals) {
			return nil, fmt.Errorf("existing principals changed")
		}
		for j := range oldProgram.Principals {
			if !reflect.DeepEqual(oldProgram.Principals[j], newProgram.Principals[j]) {
				return nil, fmt.Errorf("existing principal changed")
			}
		}
		for _, principal := range newProgram.Principals[len(oldProgram.Principals):] {
			route, ok := routeByID[principal.RouteID]
			if principal.AccountID != owner || !ok || !domain.ValidID(principal.SubjectID) || !domain.ValidID(principal.CredentialVersion) {
				return nil, fmt.Errorf("principal is not fresh and confined to an authorized route")
			}
			identity := newProgram.Instance.ID + "\x00" + principal.SubjectID
			if identitySeen[identity] {
				return nil, fmt.Errorf("principal identity is not fresh")
			}
			identitySeen[identity] = true
			key := principalCredentialKey(principal.Credential)
			if key == "" || credentialSeen[key] {
				return nil, fmt.Errorf("principal credential is not fresh")
			}
			credentialSeen[key] = true
			if _, err := domain.ConnectionWithPrincipalCredential(newProgram.Listener.Connection, principal.Credential); err != nil {
				return nil, fmt.Errorf("principal credential does not match its listener protocol")
			}
			index := -1
			for j, endpointID := range route.EndpointIDs {
				if endpointID == newProgram.Listener.ID {
					index = j
					break
				}
			}
			if index < 0 || newProgram.Listener.Authentication != "principals" {
				return nil, fmt.Errorf("principal is outside its authorized route listeners")
			}
			if index == 0 && !render.IsManagedServerTarget(newProgram.Instance.AdapterID, newProgram.Instance.Version) {
				return nil, fmt.Errorf("public entry principal target is not the managed runtime")
			}
			additions = append(additions, principal)
			if len(additions) > maxNew {
				return nil, fmt.Errorf("principal migration bound exceeded")
			}
			if index == len(route.EndpointIDs)-1 {
				if principal.Action != (domain.ActionRef{Kind: "direct"}) {
					return nil, fmt.Errorf("terminal route principal must use direct egress")
				}
				continue
			}
			targetID := route.EndpointIDs[index+1]
			var target *domain.ManagedEndpoint
			for k := range after.Programs {
				if after.Programs[k].Listener.ID == targetID {
					copy := after.Programs[k].Listener
					target = &copy
					break
				}
			}
			if target == nil {
				return nil, fmt.Errorf("principal route next listener is missing")
			}
			if target.Authentication != "principals" {
				if principal.Action.Kind != "forward" {
					return nil, fmt.Errorf("principal route action does not forward to its next listener")
				}
				continue
			}
			connectorID := transitConnectorID(principal.SubjectID, target.ID)
			if principal.Action != (domain.ActionRef{Kind: "forward", Ref: connectorID}) {
				return nil, fmt.Errorf("principal action %q/%q does not select its isolated transit connector %q", principal.Action.Kind, principal.Action.Ref, connectorID)
			}
			if allowedTransit[i] == nil {
				allowedTransit[i] = map[string]bool{}
				allowedTemplate[i] = map[string]bool{}
			}
			perUser := findConnector(newProgram.Connectors, connectorID)
			var template *domain.ServerConnector
			for j := range newProgram.Connectors {
				connector := &newProgram.Connectors[j]
				if !transitConnector(connector.ID) && sameTransitListenerNetwork(connector.Connection, target.Connection) {
					if template != nil {
						return nil, fmt.Errorf("transit path has ambiguous shared connector templates")
					}
					template = connector
				}
			}
			if perUser == nil || template == nil || perUser.Via != template.Via || !sameTransitListenerNetwork(perUser.Connection, target.Connection) {
				return nil, fmt.Errorf("per-user transit connector does not match the next listener")
			}
			allowedTransit[i][connectorID] = true
			for _, connector := range newProgram.Connectors {
				if connector.ID == "egress-1" || (!transitConnector(connector.ID) && sameTransitListenerNetwork(connector.Connection, target.Connection)) {
					allowedTemplate[i][connector.ID] = true
				}
			}
			allowedDefault[i] = oldProgram.DefaultAction
		}
	}
	if len(additions) == 0 {
		return nil, fmt.Errorf("empty principal migration")
	}
	for i := range before.Programs {
		oldProgram, newProgram := before.Programs[i], after.Programs[i]
		baseOld, baseNew := oldProgram, newProgram
		baseOld.Principals, baseNew.Principals = nil, nil
		if len(allowedTransit[i]) > 0 {
			filtered := make([]domain.ServerConnector, 0, len(baseNew.Connectors))
			for _, connector := range baseNew.Connectors {
				generatedEgress := connector.ID == "egress-1" && len(baseOld.Egress) == 1 && allowedTemplate[i][connector.ID] && findConnector(baseOld.Connectors, connector.ID) == nil
				if allowedTransit[i][connector.ID] || generatedEgress {
					continue
				}
				filtered = append(filtered, connector)
			}
			baseNew.Connectors = filtered
			if len(baseOld.Egress) == 1 && len(baseNew.Egress) == 0 && allowedTemplate[i]["egress-1"] {
				var converted *domain.ServerConnector
				for j := range newProgram.Connectors {
					if newProgram.Connectors[j].ID == "egress-1" {
						converted = &newProgram.Connectors[j]
						break
					}
				}
				if converted == nil || !sameTransitListenerNetwork(converted.Connection, baseOld.Egress[0]) {
					return nil, fmt.Errorf("converted transit egress changed its destination")
				}
				baseNew.Egress = append([]domain.Connection(nil), baseOld.Egress...)
			}
			for j := range baseNew.Connectors {
				oldConnector := findConnector(baseOld.Connectors, baseNew.Connectors[j].ID)
				if oldConnector == nil || reflect.DeepEqual(oldConnector.Connection, baseNew.Connectors[j].Connection) {
					continue
				}
				if !allowedTemplate[i][baseNew.Connectors[j].ID] || !sameTransitListenerNetwork(oldConnector.Connection, baseNew.Connectors[j].Connection) {
					return nil, fmt.Errorf("shared route connector changed beyond its transit credentials")
				}
				baseNew.Connectors[j].Connection = oldConnector.Connection
			}
			if newProgram.DefaultAction.Kind == "reject" && (oldProgram.DefaultAction.Kind == "" || oldProgram.DefaultAction.Kind == "forward") {
				baseNew.DefaultAction = allowedDefault[i]
			}
		}
		if !reflect.DeepEqual(baseOld, baseNew) {
			return nil, fmt.Errorf("non-principal configuration changed")
		}
	}
	return additions, nil
}

func principalCredentialKey(credential domain.PrincipalCredential) string {
	if credential.UUID != "" {
		return "uuid:" + strings.ToLower(credential.UUID)
	}
	if credential.Username != "" || credential.Password != "" {
		return "password:" + credential.Username + "\x00" + credential.Password
	}
	return ""
}

func findConnector(connectors []domain.ServerConnector, id string) *domain.ServerConnector {
	for i := range connectors {
		if connectors[i].ID == id {
			return &connectors[i]
		}
	}
	return nil
}

// validatePrincipalAddition is a structural confinement check, not permission to
// publish. Callers must also validate the current explicit delegation, owner
// policy, path actions and all CAS snapshots in the final writer transaction.
// The proposal may only append fresh principals belonging to the requesting
// account; no pre-existing credential or non-principal configuration may change.
func validatePrincipalAddition(before, after domain.ServerDeploymentIR, owner string, allowedRoutes map[string]bool, maxNew int) ([]domain.ServerPrincipal, error) {
	if !domain.ValidID(owner) || maxNew < 1 || maxNew > 100 || len(before.Programs) != len(after.Programs) {
		return nil, fmt.Errorf("invalid bounded principal migration")
	}
	oldHeader, newHeader := before, after
	oldHeader.Programs, newHeader.Programs = nil, nil
	if !reflect.DeepEqual(oldHeader, newHeader) {
		return nil, fmt.Errorf("deployment metadata changed")
	}
	subjects, credentials := map[string]bool{}, map[string]bool{}
	for _, p := range before.Programs {
		for _, principal := range p.Principals {
			identity := p.Instance.ID + "\x00" + principal.SubjectID
			if subjects[identity] {
				return nil, fmt.Errorf("ambiguous existing principal identity")
			}
			subjects[identity] = true
			if principal.Credential.UUID != "" {
				credentials[strings.ToLower(principal.Credential.UUID)] = true
			}
		}
	}
	additions := []domain.ServerPrincipal{}
	for i, p := range before.Programs {
		n := after.Programs[i]
		oldProgram, newProgram := p, n
		oldProgram.Principals, newProgram.Principals = nil, nil
		if !reflect.DeepEqual(oldProgram, newProgram) {
			return nil, fmt.Errorf("non-principal configuration changed")
		}
		if len(n.Principals) < len(p.Principals) {
			return nil, fmt.Errorf("existing principals changed")
		}
		for j := range p.Principals {
			if !reflect.DeepEqual(p.Principals[j], n.Principals[j]) {
				return nil, fmt.Errorf("existing principal changed")
			}
		}
		fresh := n.Principals[len(p.Principals):]
		if len(fresh) > 0 && (!render.IsManagedServerTarget(p.Instance.AdapterID, p.Instance.Version) || p.Listener.Authentication != "principals") {
			return nil, fmt.Errorf("unmanaged principal target")
		}
		for _, principal := range fresh {
			identity := p.Instance.ID + "\x00" + principal.SubjectID
			if principal.AccountID != owner || !allowedRoutes[principal.RouteID] || !domain.ValidID(principal.SubjectID) || !domain.ValidID(principal.CredentialVersion) || principal.Credential.UUID == "" || subjects[identity] || credentials[strings.ToLower(principal.Credential.UUID)] {
				return nil, fmt.Errorf("principal is not fresh and confined to the account routes")
			}
			subjects[identity] = true
			credentials[strings.ToLower(principal.Credential.UUID)] = true
			additions = append(additions, principal)
			if len(additions) > maxNew {
				return nil, fmt.Errorf("principal migration bound exceeded")
			}
		}
	}
	if len(additions) == 0 {
		return nil, fmt.Errorf("empty principal migration")
	}
	return additions, nil
}
