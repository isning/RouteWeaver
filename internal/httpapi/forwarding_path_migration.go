package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/store"
)

const forwardingPathMigrationKind = "forwarding-path-migrations"

// MigrateLegacyForwardingPaths decomposes legacy monolithic (ServerDeployment +
// PublishedRoute) pairs into standalone declarative ForwardingPath records (and
// promotes any non-transit external exit connectors to global Nodes).
//
// Each legacy PublishedRoute ID is recorded under "forwarding-path-migrations"
// so migration is strictly idempotent and deleting a migrated ForwardingPath
// later will not resurrect it on restart.
func MigrateLegacyForwardingPaths(s *store.Store) (int, error) {
	routeRaws, err := s.List("published-routes")
	if err != nil {
		return 0, err
	}
	if len(routeRaws) == 0 {
		return 0, nil
	}

	existingPaths := map[string]bool{}
	if pathRaws, err := s.List("forwarding-paths"); err == nil {
		for _, raw := range pathRaws {
			var idOnly struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &idOnly) == nil && idOnly.ID != "" {
				existingPaths[idOnly.ID] = true
			}
		}
	}

	migratedMarkers := map[string]bool{}
	if markerRaws, err := s.List(forwardingPathMigrationKind); err == nil {
		for _, raw := range markerRaws {
			var idOnly struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &idOnly) == nil && idOnly.ID != "" {
				migratedMarkers[idOnly.ID] = true
			}
		}
	}

	depRaws, err := s.List("server-deployments")
	if err != nil {
		return 0, err
	}
	deployments := map[string]ServerDeployment{}
	for _, raw := range depRaws {
		var dep ServerDeployment
		if json.Unmarshal(raw, &dep) == nil && dep.ID != "" && !strings.HasPrefix(dep.ID, "instdeploy_") {
			deployments[dep.ID] = dep
		}
	}
	if len(deployments) == 0 {
		return 0, nil
	}

	endpoints := map[string]domain.ManagedEndpoint{}
	if epRaws, err := s.List("managed-endpoints"); err == nil {
		for _, raw := range epRaws {
			var ep domain.ManagedEndpoint
			if json.Unmarshal(raw, &ep) == nil && ep.ID != "" {
				endpoints[ep.ID] = ep
			}
		}
	}

	existingNodes := map[string]bool{}
	if nodeRaws, err := s.List("nodes"); err == nil {
		for _, raw := range nodeRaws {
			var n domain.Node
			if json.Unmarshal(raw, &n) == nil && n.ID != "" {
				existingNodes[n.ID] = true
			}
		}
	}

	routes := make([]domain.PublishedRoute, 0, len(routeRaws))
	for _, raw := range routeRaws {
		var pr domain.PublishedRoute
		if json.Unmarshal(raw, &pr) == nil && pr.ID != "" {
			routes = append(routes, pr)
		}
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].ID < routes[j].ID })

	now := time.Now().UTC()
	migratedCount := 0

	for _, route := range routes {
		if existingPaths[route.ID] {
			if !migratedMarkers[route.ID] {
				_ = s.Put(forwardingPathMigrationKind, route.ID, map[string]any{
					"id":                 route.ID,
					"migratedAt":         now,
					"sourceDeploymentId": route.DeploymentID,
				})
				migratedMarkers[route.ID] = true
			}
			continue
		}
		if migratedMarkers[route.ID] || strings.HasPrefix(route.DeploymentID, "path_") {
			continue
		}
		dep, ok := deployments[route.DeploymentID]
		if !ok {
			continue
		}

		progByListener := map[string]domain.ServerProgram{}
		connByID := map[string]domain.ServerConnector{}
		for _, prog := range dep.IR.Programs {
			if prog.Listener.ID != "" {
				progByListener[prog.Listener.ID] = prog
			}
			for _, c := range prog.Connectors {
				if c.ID != "" && !transitConnector(c.ID) {
					connByID[c.ID] = c
				}
			}
		}

		var orderedHops []domain.PublishedRouteHop
		if len(route.Hops) > 0 {
			orderedHops = route.Hops
		} else {
			for _, epID := range route.EndpointIDs {
				orderedHops = append(orderedHops, domain.PublishedRouteHop{
					Kind:       domain.PublishedHopManaged,
					EndpointID: epID,
				})
			}
		}
		if len(orderedHops) == 0 {
			continue
		}

		fpHops := make([]domain.ForwardingPathHop, 0, len(orderedHops))
		validHops := true
		for idx, rh := range orderedHops {
			switch rh.Kind {
			case domain.PublishedHopConnector:
				hop := domain.ForwardingPathHop{
					Kind:        domain.PublishedHopConnector,
					ConnectorID: rh.ConnectorID,
				}
				if sc, found := connByID[rh.ConnectorID]; found {
					connCopy := sc.Connection
					hop.Connection = &connCopy
					promoteConnectorToGlobalNode(s, sc, endpoints, existingNodes)
				}
				fpHops = append(fpHops, hop)

			case domain.PublishedHopManaged:
				prog, found := progByListener[rh.EndpointID]
				if !found {
					if _, epExists := endpoints[rh.EndpointID]; !epExists {
						validHops = false
						break
					}
					fpHops = append(fpHops, domain.ForwardingPathHop{
						Kind:       domain.PublishedHopManaged,
						EndpointID: rh.EndpointID,
					})
					continue
				}

				keptPrincipals := make([]domain.ServerPrincipal, 0, len(prog.Principals))
				usedTransitIDs := map[string]bool{}
				for _, pr := range prog.Principals {
					if pr.RouteID != "" && pr.RouteID != route.ID {
						continue
					}
					keptPrincipals = append(keptPrincipals, pr)
					if pr.Action.Kind == "forward" && transitConnector(pr.Action.Ref) {
						usedTransitIDs[pr.Action.Ref] = true
					}
				}

				nextManagedID := ""
				if idx+1 < len(orderedHops) && orderedHops[idx+1].Kind == domain.PublishedHopManaged {
					nextManagedID = orderedHops[idx+1].EndpointID
				}
				keptConnectors := make([]domain.ServerConnector, 0, len(prog.Connectors))
				for _, c := range prog.Connectors {
					if transitConnector(c.ID) {
						if usedTransitIDs[c.ID] {
							keptConnectors = append(keptConnectors, c)
						}
						continue
					}
					keptConnectors = append(keptConnectors, c)
					// If this is not a managed transit template to the next managed hop,
					// promote it into global external outbound targets (/api/nodes).
					isManagedTransitTemplate := strings.HasPrefix(c.Name, "Transit template to ")
					if !isManagedTransitTemplate && nextManagedID != "" {
						if nextEP, ok := endpoints[nextManagedID]; ok && c.Connection.Protocol == nextEP.Connection.Protocol && c.Connection.Port == nextEP.Connection.Port {
							isManagedTransitTemplate = true
						}
					}
					if !isManagedTransitTemplate {
						promoteConnectorToGlobalNode(s, c, endpoints, existingNodes)
					}
				}

				var tlsCopy *domain.ServerTLSOptions
				if prog.TLS != nil {
					copied := *prog.TLS
					tlsCopy = &copied
				}
				fpHops = append(fpHops, domain.ForwardingPathHop{
					Kind:              domain.PublishedHopManaged,
					EndpointID:        rh.EndpointID,
					DefaultAction:     prog.DefaultAction,
					Rules:             cloneServerProgramSlice(prog.Rules),
					Resources:         cloneServerProgramSlice(prog.Resources),
					Connectors:        keptConnectors,
					Balancers:         cloneServerProgramSlice(prog.Balancers),
					TLS:               tlsCopy,
					DestinationPolicy: prog.DestinationPolicy,
					XrayFreedom:       prog.XrayFreedom,
					Principals:        keptPrincipals,
				})
			default:
				validHops = false
			}
			if !validHops {
				break
			}
		}
		if !validHops || len(fpHops) == 0 {
			continue
		}

		updatedAt := dep.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = now
		}
		fp := domain.ForwardingPath{
			ID:         route.ID,
			Name:       route.Name,
			Enabled:    true,
			Exposure:   domain.ForwardingPathExposurePublic,
			PublicHost: route.PublicHost,
			PublicPort: route.PublicPort,
			Hops:       fpHops,
			UpdatedAt:  updatedAt,
		}
		if err := domain.ValidateForwardingPath(fp); err != nil {
			continue
		}

		var check domain.ForwardingPath
		if err := s.Get("forwarding-paths", fp.ID, &check); err != nil && !errors.Is(err, store.ErrNotFound) {
			return migratedCount, err
		}
		if err := s.Put("forwarding-paths", fp.ID, fp); err != nil {
			return migratedCount, err
		}
		_ = s.Put(forwardingPathMigrationKind, fp.ID, map[string]any{
			"id":                 fp.ID,
			"migratedAt":         now,
			"sourceDeploymentId": dep.ID,
		})
		existingPaths[fp.ID] = true
		migratedMarkers[fp.ID] = true
		migratedCount++
	}

	return migratedCount, nil
}

func promoteConnectorToGlobalNode(
	s *store.Store,
	sc domain.ServerConnector,
	endpoints map[string]domain.ManagedEndpoint,
	existingNodes map[string]bool,
) {
	if sc.ID == "" || existingNodes[sc.ID] || transitConnector(sc.ID) || strings.HasPrefix(sc.ID, "hop_") {
		return
	}
	for _, ep := range endpoints {
		if sameTransitListenerNetwork(sc.Connection, ep.Connection) {
			return
		}
	}
	name := strings.TrimSpace(sc.Name)
	if name == "" {
		name = sc.ID
	}
	hasSpecialKind := sc.WireGuard != nil || sc.OpenVPN != nil || sc.OpenConnect != nil || sc.Tailscale != nil
	if !hasSpecialKind && sc.Connection.Protocol == "" {
		return
	}
	scCopy := sc
	node := domain.Node{
		ID:             sc.ID,
		Name:           name,
		Host:           sc.Connection.Host,
		Port:           sc.Connection.Port,
		Protocol:       sc.Connection.Protocol,
		Username:       sc.Connection.Username,
		Password:       sc.Connection.Password,
		Method:         sc.Connection.Method,
		UUID:           sc.Connection.UUID,
		Flow:           sc.Connection.Flow,
		VMessSecurity:  sc.Connection.VMessSecurity,
		PacketEncoding: sc.Connection.PacketEncoding,
		TLS:            sc.Connection.TLS,
		Transport:      sc.Connection.Transport,
		TUIC:           sc.Connection.TUIC,
		Hysteria2:      sc.Connection.Hysteria2,
		Outbound:       &scCopy,
	}
	if s.Put("nodes", node.ID, node) == nil {
		existingNodes[node.ID] = true
	}
}

func deriveMigratedIngressID(host string, port int, defaultPort int, existing []domain.EndpointIngress) string {
	var slug strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(host)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			slug.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			slug.WriteByte('-')
			lastDash = true
		}
	}
	cleaned := strings.Trim(slug.String(), "-")
	if cleaned == "" {
		cleaned = "custom"
	}
	if len(cleaned) > 36 {
		cleaned = strings.Trim(cleaned[:36], "-")
	}
	base := "ing-" + cleaned
	if port > 0 && port != defaultPort {
		base = fmt.Sprintf("%s-%d", base, port)
	}
	if !domain.ValidID(base) || base == domain.DefaultEndpointIngressID {
		base = "ing-custom"
	}
	taken := make(map[string]bool, len(existing))
	for _, ing := range existing {
		taken[ing.ID] = true
	}
	if !taken[base] {
		return base
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s-%d", base, n)
		if !taken[cand] && domain.ValidID(cand) {
			return cand
		}
	}
}

func matchOrCreateMigratedEndpointIngress(
	ep *domain.ManagedEndpoint,
	serverAddr string,
	wantHost string,
	wantPort int,
) (string, bool) {
	defaultHost := domain.DefaultEndpointDialHost(ep.Connection.Host, serverAddr)
	defaultPort := ep.Connection.Port
	hasDefault := domain.EndpointHasDefaultIngressWithServer(*ep, serverAddr)
	if hasDefault && strings.EqualFold(wantHost, defaultHost) && wantPort == defaultPort {
		return domain.DefaultEndpointIngressID, false
	}
	for _, item := range domain.ListEffectiveEndpointIngresses(*ep, serverAddr) {
		if !item.Builtin &&
			(item.TLSMode == "" || item.TLSMode == domain.IngressTLSModeInherit) &&
			item.ServerName == "" &&
			item.TransportHost == "" &&
			strings.EqualFold(item.Host, wantHost) &&
			item.Port == wantPort {
			return item.ID, false
		}
	}
	ingPort := 0
	if wantPort != defaultPort {
		ingPort = wantPort
	}
	ingName := wantHost
	if ingPort != 0 {
		ingName = fmt.Sprintf("%s:%d", wantHost, wantPort)
	}
	newIng := domain.EndpointIngress{
		ID:   deriveMigratedIngressID(wantHost, wantPort, defaultPort, ep.Ingresses),
		Name: ingName,
		Host: wantHost,
		Port: ingPort,
	}
	candidate := *ep
	candidate.Ingresses = append(append([]domain.EndpointIngress(nil), ep.Ingresses...), newIng)
	if domain.ValidateManagedEndpoint(candidate) != nil {
		return "", false
	}
	ep.Ingresses = candidate.Ingresses
	return newIng.ID, true
}

// MigrateForwardingPathIngresses upgrades existing ForwardingPath hops onto the
// unified (endpointId, ingressId) 2-tuple model. Any path whose PublicHost/PublicPort
// (or transit connector target) differs from its endpoint's default server address
// automatically materializes a named EndpointIngress on that ManagedEndpoint.
func MigrateForwardingPathIngresses(s *store.Store) (int, error) {
	pathRaws, err := s.List("forwarding-paths")
	if err != nil || len(pathRaws) == 0 {
		return 0, err
	}
	hosts := map[string]domain.Host{}
	if raws, hErr := s.List("hosts"); hErr == nil {
		for _, raw := range raws {
			var ho domain.Host
			if json.Unmarshal(raw, &ho) == nil && ho.ID != "" {
				hosts[ho.ID] = ho
			}
		}
	}
	instances := map[string]domain.CoreInstance{}
	if raws, iErr := s.List("core-instances"); iErr == nil {
		for _, raw := range raws {
			var ci domain.CoreInstance
			if json.Unmarshal(raw, &ci) == nil && ci.ID != "" {
				instances[ci.ID] = ci
			}
		}
	}
	endpoints := map[string]domain.ManagedEndpoint{}
	if raws, eErr := s.List("managed-endpoints"); eErr == nil {
		for _, raw := range raws {
			var ep domain.ManagedEndpoint
			if json.Unmarshal(raw, &ep) == nil && ep.ID != "" {
				endpoints[ep.ID] = ep
			}
		}
	}

	paths := make([]domain.ForwardingPath, 0, len(pathRaws))
	for _, raw := range pathRaws {
		var fp domain.ForwardingPath
		if json.Unmarshal(raw, &fp) == nil && fp.ID != "" {
			paths = append(paths, fp)
		}
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i].ID < paths[j].ID })

	dirtyEndpoints := map[string]bool{}
	updatedPaths := make([]domain.ForwardingPath, 0)

	for _, fp := range paths {
		pathChanged := false
		exposure := fp.Exposure
		if exposure == "" {
			exposure = domain.ForwardingPathExposurePublic
		}
		for i := range fp.Hops {
			hop := &fp.Hops[i]
			if hop.Kind != domain.PublishedHopManaged || hop.IngressID != "" {
				continue
			}
			ep, ok := endpoints[hop.EndpointID]
			if !ok {
				continue
			}
			var serverAddr string
			if ci, ok := instances[ep.InstanceID]; ok {
				if ho, ok := hosts[ci.HostID]; ok {
					serverAddr = ho.Address
				}
			}
			hasDefault := domain.EndpointHasDefaultIngressWithServer(ep, serverAddr)

			if i == 0 {
				if exposure != domain.ForwardingPathExposurePublic {
					if hasDefault {
						hop.IngressID = domain.DefaultEndpointIngressID
						pathChanged = true
					}
					continue
				}
				wantHost := strings.TrimSpace(fp.PublicHost)
				wantPort := fp.PublicPort
				if wantHost == "" || wantPort <= 0 {
					if hasDefault {
						hop.IngressID = domain.DefaultEndpointIngressID
						pathChanged = true
					}
					continue
				}
				ingID, epUpdated := matchOrCreateMigratedEndpointIngress(&ep, serverAddr, wantHost, wantPort)
				if ingID != "" {
					if epUpdated {
						endpoints[ep.ID] = ep
						dirtyEndpoints[ep.ID] = true
					}
					hop.IngressID = ingID
					pathChanged = true
				}
				continue
			}

			// Hop i >= 1 (transit / exit managed hop): check preceding hop's transit dial address.
			dialHost := ""
			dialPort := 0
			if fp.Hops[i-1].Kind == domain.PublishedHopManaged {
				for _, c := range fp.Hops[i-1].Connectors {
					if (c.ID == boundedHopConnectorID(ep.ID) || transitConnector(c.ID)) &&
						c.Connection.Protocol == ep.Connection.Protocol &&
						strings.TrimSpace(c.Connection.Host) != "" &&
						c.Connection.Port > 0 {
						dialHost = strings.TrimSpace(c.Connection.Host)
						dialPort = c.Connection.Port
						break
					}
				}
			}
			if dialHost != "" && dialPort > 0 {
				ingID, epUpdated := matchOrCreateMigratedEndpointIngress(&ep, serverAddr, dialHost, dialPort)
				if ingID != "" {
					if epUpdated {
						endpoints[ep.ID] = ep
						dirtyEndpoints[ep.ID] = true
					}
					hop.IngressID = ingID
					pathChanged = true
					continue
				}
			}
			if hasDefault {
				hop.IngressID = domain.DefaultEndpointIngressID
				pathChanged = true
			}
		}
		if pathChanged {
			updatedPaths = append(updatedPaths, fp)
		}
	}

	if len(dirtyEndpoints) == 0 && len(updatedPaths) == 0 {
		return 0, nil
	}

	dirtyIDs := make([]string, 0, len(dirtyEndpoints))
	for eid := range dirtyEndpoints {
		dirtyIDs = append(dirtyIDs, eid)
	}
	sort.Strings(dirtyIDs)
	for _, eid := range dirtyIDs {
		if err := s.Put("managed-endpoints", eid, endpoints[eid]); err != nil {
			return 0, err
		}
	}
	for _, fp := range updatedPaths {
		if err := s.Put("forwarding-paths", fp.ID, fp); err != nil {
			return 0, err
		}
		if fp.Exposure == "" || fp.Exposure == domain.ForwardingPathExposurePublic {
			var existingPR domain.PublishedRoute
			if s.Get("published-routes", fp.ID, &existingPR) == nil && existingPR.DeploymentID == domain.PathDeploymentID(fp.ID) {
				_ = s.Put("published-routes", fp.ID, fp.ToPublishedRoute())
			}
		}
	}
	return len(updatedPaths), nil
}
