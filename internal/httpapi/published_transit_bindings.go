package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"

	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
)

type issuedTransitCredential struct {
	InstanceID string
	EndpointID string
	Managed    bool
	Credential domain.PrincipalCredential
}

func (h *server) provisionPublishedTransit(ir *domain.ServerDeploymentIR, route domain.PublishedRoute, endpoints []domain.ManagedEndpoint, principal domain.ServerPrincipal, action domain.ActionRef) (domain.ActionRef, []TransitCredentialBinding, []issuedTransitCredential, error) {
	if len(endpoints) != len(route.EndpointIDs) || len(endpoints) < 2 || endpoints[0].ID != route.Path.Entry || endpoints[len(endpoints)-1].ID != route.Path.Exit {
		return action, nil, nil, fmt.Errorf("per-user transit bindings require a complete managed listener path")
	}
	programs := make([]*domain.ServerProgram, len(endpoints))
	for i, endpoint := range endpoints {
		for j := range ir.Programs {
			if ir.Programs[j].Listener.ID == endpoint.ID {
				programs[i] = &ir.Programs[j]
				break
			}
		}
		if programs[i] == nil || programs[i].Listener.InstanceID != endpoint.InstanceID {
			return action, nil, nil, fmt.Errorf("route listener program is missing or belongs to another core")
		}
	}
	// A credential rotation reuses the stable subject ID. Remove that subject's
	// old transit principals before replacing connectors with the same stable
	// IDs, so path validation never observes an old principal against a new dial.
	for i := 1; i < len(programs); i++ {
		principals := programs[i].Principals[:0]
		for _, existing := range programs[i].Principals {
			if existing.SubjectID == principal.SubjectID && existing.RouteID == route.ID {
				continue
			}
			principals = append(principals, existing)
		}
		programs[i].Principals = principals
	}

	bindings := []TransitCredentialBinding{}
	issued := []issuedTransitCredential{}
	bindingIndex := map[string]int{}
	for i := 0; i < len(endpoints)-1; i++ {
		source, target := endpoints[i], endpoints[i+1]
		sourceProgram := programs[i]
		sourceAuthenticated := i == 0 || source.Authentication == "principals"
		if target.Authentication != "principals" {
			if sourceAuthenticated {
				selected := action
				if i > 0 {
					var err error
					selected, err = routeActionAtEndpoint(*ir, endpoints, i, principal.SubjectID)
					if err != nil {
						return action, nil, nil, err
					}
				}
				if i == 0 {
					action = selected
					principal.Action = selected
				} else if !setRoutePrincipalAction(sourceProgram, principal, selected) {
					return action, nil, nil, fmt.Errorf("authenticated intermediate listener has no principal for this route")
				}
			}
			continue
		}
		if !sourceAuthenticated {
			return action, nil, nil, fmt.Errorf("each authenticated transit listener needs an authenticated preceding hop")
		}
		selected := action
		if i > 0 {
			var err error
			selected, err = routeActionAtEndpoint(*ir, endpoints, i, principal.SubjectID)
			if err != nil {
				return action, nil, nil, err
			}
		}
		pair := route
		pair.EndpointIDs = []string{source.ID, target.ID}
		pair.Path = domain.RoutePath{ID: route.ID, Entry: source.ID, Exit: target.ID}
		connectorAction, binding, credential, err := provisionTransitBinding(ir, pair, []domain.ManagedEndpoint{source, target}, principal, selected)
		if err != nil {
			return action, nil, nil, err
		}
		if binding == nil || credential == nil {
			return action, nil, nil, fmt.Errorf("authenticated transit listener did not receive a user binding")
		}
		bindings = append(bindings, *binding)
		bindingIndex[target.ID] = len(bindings) - 1
		issued = append(issued, *credential)
		if i == 0 {
			action = connectorAction
			principal.Action = connectorAction
		} else if !setRoutePrincipalAction(sourceProgram, principal, connectorAction) {
			return action, nil, nil, fmt.Errorf("authenticated intermediate listener has no principal for this route")
		}
	}
	for i := 1; i < len(endpoints)-1; i++ {
		if endpoints[i].Authentication != "principals" {
			continue
		}
		selected, err := routeActionAtEndpoint(*ir, endpoints, i, principal.SubjectID)
		if err != nil {
			return action, nil, nil, err
		}
		if !setRoutePrincipalAction(programs[i], principal, selected) {
			return action, nil, nil, fmt.Errorf("authenticated intermediate listener has no principal for this route")
		}
		if index, ok := bindingIndex[endpoints[i].ID]; ok {
			bindings[index].Action = selected
		}
	}
	return action, bindings, issued, nil
}

func setRoutePrincipalAction(program *domain.ServerProgram, identity domain.ServerPrincipal, action domain.ActionRef) bool {
	for i := range program.Principals {
		principal := &program.Principals[i]
		if principal.SubjectID == identity.SubjectID && principal.AccountID == identity.AccountID && principal.RouteID == identity.RouteID && principal.CredentialVersion == identity.CredentialVersion {
			principal.Action = action
			return true
		}
	}
	return false
}

func routeActionAtEndpoint(ir domain.ServerDeploymentIR, endpoints []domain.ManagedEndpoint, index int, subjectID string) (domain.ActionRef, error) {
	if index < 0 || index >= len(endpoints)-1 {
		return domain.ActionRef{}, fmt.Errorf("route hop index is outside the selected path")
	}
	var program *domain.ServerProgram
	for i := range ir.Programs {
		if ir.Programs[i].Listener.ID == endpoints[index].ID {
			program = &ir.Programs[i]
			break
		}
	}
	if program == nil {
		return domain.ActionRef{}, fmt.Errorf("route hop has no deployment program")
	}
	connectors := program.Connectors
	if len(program.Egress) > 0 {
		if len(program.Egress) != 1 || len(connectors) != 0 {
			return domain.ActionRef{}, fmt.Errorf("route hop needs one unambiguous next-hop connector")
		}
		connectors = []domain.ServerConnector{{ID: "egress-1", Connection: program.Egress[0]}}
	}
	if index == 0 && domain.IsManagedServerAdapter(program.Instance.AdapterID) || program.Listener.Authentication == "principals" && domain.IsManagedServerAdapter(program.Instance.AdapterID) {
		shared, isolated := []domain.ServerConnector{}, []domain.ServerConnector{}
		for _, connector := range connectors {
			if !sameTransitEndpointOrIngress(connector.Connection, endpoints[index+1]) && !isHopConnectorForEndpoint(connector.ID, endpoints[index+1].ID) {
				continue
			}
			if transitConnector(connector.ID) {
				isolated = append(isolated, connector)
			} else {
				shared = append(shared, connector)
			}
		}
		preferredID := transitConnectorID(subjectID, endpoints[index+1].ID)
		for _, connector := range isolated {
			if connector.ID == preferredID {
				return domain.ActionRef{Kind: "forward", Ref: connector.ID}, nil
			}
		}
		if len(shared) == 1 {
			return domain.ActionRef{Kind: "forward", Ref: shared[0].ID}, nil
		}
		if len(isolated) > 0 {
			sort.Slice(isolated, func(i, j int) bool { return isolated[i].ID < isolated[j].ID })
			return domain.ActionRef{Kind: "forward", Ref: isolated[0].ID}, nil
		}
		return domain.ActionRef{}, fmt.Errorf("route hop does not have one unambiguous next connector")
	}
	action := program.DefaultAction
	if action.Kind == "" {
		if len(connectors) == 0 {
			return domain.ActionRef{Kind: "direct"}, nil
		}
		return domain.ActionRef{}, fmt.Errorf("route hop has connectors but no selected next action")
	}
	return action, nil
}

func resolveForwardingPathTransitEntryAction(ir domain.ServerDeploymentIR, endpoints []domain.ManagedEndpoint, subjectID string, defaultAction domain.ActionRef) (domain.ActionRef, error) {
	if defaultAction.Kind == "forward" && defaultAction.Ref != "" {
		return defaultAction, nil
	}
	return routeActionAtEndpoint(ir, endpoints, 0, subjectID)
}

func transitConnectorID(subjectID, endpointID string) string {
	return "transit_" + auth.Digest(subjectID + "\x00" + endpointID)[:32]
}

func transitConnector(id string) bool { return strings.HasPrefix(id, "transit_") }

func sameTransitListenerNetwork(dial, listener domain.Connection) bool {
	if listener.Host == "0.0.0.0" || listener.Host == "::" {
		if dial.Host == "" || dial.Host == "0.0.0.0" || dial.Host == "::" {
			return false
		}
		listener.Host = dial.Host
	}
	return sameListenerNetwork(dial, listener)
}

func sameTransitEndpointOrIngress(dial domain.Connection, target domain.ManagedEndpoint) bool {
	if sameTransitListenerNetwork(dial, target.Connection) {
		return true
	}
	for _, ing := range target.Ingresses {
		host := strings.TrimSpace(ing.Host)
		if host == "" {
			if domain.IsWildcardListenHost(target.Connection.Host) || domain.IsLoopbackListenHost(target.Connection.Host) {
				host = "0.0.0.0"
			} else {
				host = target.Connection.Host
			}
		}
		port := ing.Port
		if port == 0 {
			port = target.Connection.Port
		}
		mode := ing.TLSMode
		if mode == "" {
			mode = domain.IngressTLSModeInherit
		}
		projected := domain.ApplyEndpointIngressToConnection(target.Connection, domain.ResolvedEndpointIngress{
			ID:            ing.ID,
			Name:          ing.Name,
			Host:          host,
			Port:          port,
			TLSMode:       mode,
			ServerName:    ing.ServerName,
			TransportHost: ing.TransportHost,
		})
		if sameTransitListenerNetwork(dial, projected) {
			return true
		}
	}
	return false
}

func issueTransitCredential(endpoint domain.ManagedEndpoint) (domain.PrincipalCredential, error) {
	needsUUID, needsPassword := domain.PrincipalCredentialFields(endpoint.Connection.Protocol)
	if endpoint.Authentication != "principals" || (!needsUUID && !needsPassword) {
		return domain.PrincipalCredential{}, fmt.Errorf("transit listener does not use supported per-user authentication")
	}
	var credential domain.PrincipalCredential
	if needsUUID {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return credential, err
		}
		b[6] = (b[6] & 0x0f) | 0x40
		b[8] = (b[8] & 0x3f) | 0x80
		credential.UUID = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	}
	if needsPassword {
		if size := domain.ShadowsocksUserKeySize(endpoint.Connection.Method); endpoint.Connection.Protocol == "shadowsocks" && size > 0 {
			key := make([]byte, size)
			if _, err := rand.Read(key); err != nil {
				return credential, err
			}
			credential.Password = base64.StdEncoding.EncodeToString(key)
		} else {
			password, err := auth.Token()
			if err != nil {
				return credential, err
			}
			credential.Password = password
		}
	}
	if domain.PrincipalUsesUsername(endpoint.Connection.Protocol) {
		username, err := auth.Token()
		if err != nil {
			return credential, err
		}
		credential.Username = "sub_" + username
	}
	return credential, nil
}

// provisionTransitBinding binds one authenticated edge of a published path.
func provisionTransitBinding(ir *domain.ServerDeploymentIR, route domain.PublishedRoute, endpoints []domain.ManagedEndpoint, principal domain.ServerPrincipal, entryAction domain.ActionRef) (domain.ActionRef, *TransitCredentialBinding, *issuedTransitCredential, error) {
	if len(endpoints) != 2 || len(route.EndpointIDs) != 2 {
		return entryAction, nil, nil, fmt.Errorf("per-user transit binding currently requires a direct two-listener path")
	}
	entryIndex, targetIndex := -1, -1
	for i := range ir.Programs {
		switch ir.Programs[i].Listener.ID {
		case route.Path.Entry:
			entryIndex = i
		case route.Path.Exit:
			targetIndex = i
		}
	}
	if entryIndex < 0 || targetIndex < 0 || entryIndex == targetIndex {
		return entryAction, nil, nil, fmt.Errorf("transit binding requires both route listener programs")
	}
	target := endpoints[1]
	targetProgram := &ir.Programs[targetIndex]
	if targetProgram.Listener.InstanceID != target.InstanceID || targetProgram.Listener.Authentication != "principals" {
		return entryAction, nil, nil, fmt.Errorf("transit listener is not configured for per-user authentication")
	}
	if entryAction.Kind != "forward" || entryAction.Ref == "" {
		return entryAction, nil, nil, fmt.Errorf("entry route does not select a transit connector")
	}
	entry := &ir.Programs[entryIndex]
	if len(entry.Egress) > 0 {
		if len(entry.Egress) != 1 || len(entry.Connectors) != 0 || entryAction.Ref != "egress-1" {
			return entryAction, nil, nil, fmt.Errorf("transit path requires one unambiguous entry connector")
		}
		entry.Connectors = []domain.ServerConnector{{ID: "egress-1", Connection: entry.Egress[0]}}
		entry.Egress = nil
		if entry.DefaultAction.Kind == "" {
			entry.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "egress-1"}
		}
	}
	connectorIndex := -1
	for i := range entry.Connectors {
		if entry.Connectors[i].ID == entryAction.Ref {
			connectorIndex = i
			break
		}
	}
	if connectorIndex < 0 {
		return entryAction, nil, nil, fmt.Errorf("selected transit connector is missing")
	}
	// A caller may hold a principal-specific action from the previous grant.
	// Never repurpose that connector as the shared route template: locate the
	// immutable shared connector for the same listener instead.
	if transitConnector(entry.Connectors[connectorIndex].ID) {
		sharedIndex := -1
		for i := range entry.Connectors {
			if !transitConnector(entry.Connectors[i].ID) && (sameTransitEndpointOrIngress(entry.Connectors[i].Connection, target) || isHopConnectorForEndpoint(entry.Connectors[i].ID, target.ID)) {
				if sharedIndex >= 0 {
					return entryAction, nil, nil, fmt.Errorf("transit path has ambiguous shared connector templates")
				}
				sharedIndex = i
			}
		}
		if sharedIndex < 0 {
			return entryAction, nil, nil, fmt.Errorf("transit path has no shared connector template")
		}
		connectorIndex = sharedIndex
	}
	base := entry.Connectors[connectorIndex]
	if !sameTransitEndpointOrIngress(base.Connection, target) {
		return entryAction, nil, nil, fmt.Errorf("selected connector does not dial the published transit listener")
	}
	endpointBase := base.Connection
	base.Connection.UUID = ""
	base.Connection.Flow = ""
	base.Connection.Username = ""
	if base.Connection.Protocol == "shadowsocks" && domain.ShadowsocksUserKeySize(base.Connection.Method) > 0 {
		if sharedKey, _, ok := strings.Cut(base.Connection.Password, ":"); ok {
			base.Connection.Password = sharedKey
		}
		endpointBase.Password = base.Connection.Password
	} else if base.Connection.Protocol != "shadowsocks" && base.Connection.Protocol != "snell" {
		base.Connection.Password = ""
		endpointBase.Password = ""
	}
	if endpointBase.Snell != nil {
		options := *endpointBase.Snell
		options.UserKey = ""
		endpointBase.Snell = &options
	}
	// Keep the shared connector identity as the immutable published-route
	// template. Its credential is deliberately not provisioned on the target,
	// so only the account-scoped transit connector can authenticate.
	templateCredential, err := issueTransitCredential(targetProgram.Listener)
	if err != nil {
		return entryAction, nil, nil, err
	}
	templateConnection, err := domain.ConnectionWithPrincipalCredential(base.Connection, templateCredential)
	if err != nil {
		return entryAction, nil, nil, err
	}
	base.Connection = templateConnection
	credential, err := issueTransitCredential(targetProgram.Listener)
	if err != nil {
		return entryAction, nil, nil, err
	}
	if domain.PrincipalUsesUsername(targetProgram.Listener.Connection.Protocol) && domain.IsManagedServerAdapter(targetProgram.Instance.AdapterID) {
		credential.Username = principal.SubjectID
	}
	// Each user dial is derived from the endpoint's shared listener key. The
	// published template above also contains a generated user credential, so it
	// cannot serve as the base for projecting a second credential.
	dial, err := domain.ConnectionWithPrincipalCredential(endpointBase, credential)
	if err != nil {
		return entryAction, nil, nil, err
	}
	entry.Connectors[connectorIndex] = base
	connector := base
	connector.ID = transitConnectorID(principal.SubjectID, target.ID)
	connector.Connection = dial
	existingTransitIndex := -1
	for i := range entry.Connectors {
		if entry.Connectors[i].ID == connector.ID {
			existingTransitIndex = i
			break
		}
	}
	if !transitConnector(entry.Connectors[connectorIndex].ID) {
		selectedID := entry.Connectors[connectorIndex].ID
		for _, rule := range entry.Rules {
			if rule.Action.Ref == selectedID {
				return entryAction, nil, nil, fmt.Errorf("transit template connector is also selected by a policy rule")
			}
		}
		for _, other := range entry.Connectors {
			if other.ID != selectedID && other.Via == selectedID {
				return entryAction, nil, nil, fmt.Errorf("transit template connector is used by another connector")
			}
		}
		for _, balancer := range entry.Balancers {
			for _, id := range balancer.ConnectorIDs {
				if id == selectedID {
					return entryAction, nil, nil, fmt.Errorf("transit template connector is used by a balancer")
				}
			}
		}
		if entry.DefaultAction.Ref == selectedID {
			entry.DefaultAction = domain.ActionRef{Kind: "reject"}
		}
	}
	if existingTransitIndex >= 0 {
		entry.Connectors[existingTransitIndex] = connector
	} else {
		entry.Connectors = append(entry.Connectors, connector)
	}
	entryAction = domain.ActionRef{Kind: "forward", Ref: connector.ID}
	principal.Credential = credential
	targetAction := targetProgram.DefaultAction
	if targetAction.Kind == "" {
		if len(targetProgram.Egress) > 0 {
			targetAction = domain.ActionRef{Kind: "forward", Ref: fmt.Sprintf("egress-%d", len(targetProgram.Egress))}
		} else {
			targetAction = domain.ActionRef{Kind: "direct"}
		}
	}
	principal.Action = targetAction
	principal.TransitRelay = true
	targetProgram.Principals = append(targetProgram.Principals, principal)
	binding := &TransitCredentialBinding{EndpointID: target.ID, Credential: credential, Action: principal.Action}
	return entryAction, binding, &issuedTransitCredential{
		InstanceID: targetProgram.Instance.ID,
		EndpointID: target.ID,
		Managed:    domain.IsManagedServerAdapter(targetProgram.Instance.AdapterID),
		Credential: credential,
	}, nil
}

func removeTransitBindings(ir *domain.ServerDeploymentIR, subjectID string, bindings []TransitCredentialBinding) {
	if ir == nil || subjectID == "" {
		return
	}
	byEndpoint := make(map[string]bool, len(bindings))
	for _, binding := range bindings {
		byEndpoint[binding.EndpointID] = true
	}
	for i := range ir.Programs {
		program := &ir.Programs[i]
		if byEndpoint[program.Listener.ID] {
			principals := program.Principals[:0]
			for _, principal := range program.Principals {
				remove := principal.SubjectID == subjectID
				if remove {
					remove = false
					for _, binding := range bindings {
						if binding.EndpointID == program.Listener.ID && principal.Credential == binding.Credential {
							remove = true
							break
						}
					}
				}
				if !remove {
					principals = append(principals, principal)
				}
			}
			program.Principals = principals
		}
		connectors := program.Connectors[:0]
		for _, connector := range program.Connectors {
			remove := false
			for _, binding := range bindings {
				remove = remove || connector.ID == transitConnectorID(subjectID, binding.EndpointID) && transitDialHasCredential(connector.Connection, binding.Credential)
			}
			if !remove {
				connectors = append(connectors, connector)
			}
		}
		program.Connectors = connectors
	}
}

func transitDialHasCredential(connection domain.Connection, credential domain.PrincipalCredential) bool {
	if credential.UUID != "" && connection.UUID != credential.UUID {
		return false
	}
	if credential.Username != "" && connection.Username != credential.Username {
		return false
	}
	if credential.Password != "" {
		if connection.Protocol == "shadowsocks" && domain.ShadowsocksUserKeySize(connection.Method) > 0 {
			return strings.HasSuffix(connection.Password, ":"+credential.Password)
		}
		if connection.Password != credential.Password {
			return false
		}
	}
	return true
}
