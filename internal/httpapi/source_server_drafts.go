package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

// syncFollowedSourceDrafts updates only saved drafts that explicitly reference
// this owner's source with FollowUpdates enabled. The source record and all
// affected drafts commit under one membership/value compare transaction. No
// publication or agent operation is created here.
func (h *server) syncFollowedSourceDrafts(before, after Source, inputs *templateInputs) ([]store.RecordWrite, error) {
	if before.Snapshot == nil || after.Snapshot == nil || before.ID != after.ID || before.OwnerID != after.OwnerID || before.Snapshot.SnapshotID == after.Snapshot.SnapshotID {
		return nil, nil
	}
	raws, err := h.s.List("server-deployments")
	if err != nil {
		return nil, err
	}
	if len(raws) > 2000 {
		return nil, fmt.Errorf("too many server deployments to synchronize followed subscription sources")
	}
	set := store.RecordSetCompare{Kind: "server-deployments", IDs: make([]string, 0, len(raws))}
	writes := make([]store.RecordWrite, 0)
	for _, raw := range raws {
		var deployment ServerDeployment
		if err := json.Unmarshal(raw, &deployment); err != nil || deployment.ID == "" {
			return nil, fmt.Errorf("cannot read server deployment while synchronizing followed subscription sources")
		}
		set.IDs = append(set.IDs, deployment.ID)
		if strings.HasPrefix(deployment.ID, "instdeploy_") {
			continue
		}
		inputs.records["server-deployments\x00"+deployment.ID] = store.RecordCompare{Kind: "server-deployments", ID: deployment.ID, Expected: raw}
		updated, changed, err := synchronizeDeploymentSource(raw, &deployment, before, after)
		if err != nil {
			return nil, fmt.Errorf("cannot synchronize followed source in deployment %s: %w", deployment.ID, err)
		}
		if changed {
			writes = append(writes, store.RecordWrite{Kind: "server-deployments", ID: deployment.ID, Value: json.RawMessage(updated)})
		}
	}
	inputs.sets = append(inputs.sets, set)

	fpRaws, err := h.s.List("forwarding-paths")
	if err != nil {
		return nil, err
	}
	if len(fpRaws) > 2000 {
		return nil, fmt.Errorf("too many forwarding paths to synchronize followed subscription sources")
	}
	fpSet := store.RecordSetCompare{Kind: "forwarding-paths", IDs: make([]string, 0, len(fpRaws))}
	for _, raw := range fpRaws {
		var fp domain.ForwardingPath
		if err := json.Unmarshal(raw, &fp); err != nil || fp.ID == "" {
			return nil, fmt.Errorf("cannot read forwarding path while synchronizing followed subscription sources")
		}
		fpSet.IDs = append(fpSet.IDs, fp.ID)
		inputs.records["forwarding-paths\x00"+fp.ID] = store.RecordCompare{Kind: "forwarding-paths", ID: fp.ID, Expected: raw}
		changed, err := synchronizeForwardingPathSource(&fp, before, after)
		if err != nil {
			return nil, fmt.Errorf("cannot synchronize followed source in forwarding path %s: %w", fp.ID, err)
		}
		if changed {
			fp.UpdatedAt = time.Now().UTC()
			writes = append(writes, store.RecordWrite{Kind: "forwarding-paths", ID: fp.ID, Value: fp})
		}
	}
	inputs.sets = append(inputs.sets, fpSet)
	return writes, nil
}

func synchronizeForwardingPathSource(fp *domain.ForwardingPath, before, after Source) (bool, error) {
	changed := false
	for hopIndex := range fp.Hops {
		hop := &fp.Hops[hopIndex]
		if len(hop.Balancers) == 0 {
			continue
		}
		synthetic := domain.ServerProgram{
			DefaultAction: hop.DefaultAction,
			Rules:         hop.Rules,
			Connectors:    hop.Connectors,
			Balancers:     hop.Balancers,
			Principals:    hop.Principals,
		}
		hopChanged := false
		removedIDs := map[string]bool{}
		newConnectors := make([]domain.ServerConnector, 0)
		for groupIndex := range synthetic.Balancers {
			group := &synthetic.Balancers[groupIndex]
			sourceIndex := -1
			for i, source := range group.Sources {
				if source.OwnerID == after.OwnerID && source.SourceID == after.ID && source.FollowUpdates {
					if sourceIndex >= 0 {
						return false, fmt.Errorf("duplicate followed source reference in health group %s", group.ID)
					}
					sourceIndex = i
				}
			}
			if sourceIndex < 0 {
				continue
			}
			source := group.Sources[sourceIndex]
			connectors, err := sourceSnapshotConnectors(after, group.ID, source.Filter, sourceLabelRedactor(before.Snapshot, after.Snapshot))
			if err != nil {
				return false, err
			}
			oldIDs := make(map[string]bool, len(source.ConnectorIDs))
			for _, id := range source.ConnectorIDs {
				oldIDs[id] = true
			}
			merged := make([]string, 0, len(group.ConnectorIDs)+len(connectors))
			seen := make(map[string]bool)
			for _, id := range group.ConnectorIDs {
				if !oldIDs[id] && !seen[id] {
					merged = append(merged, id)
					seen[id] = true
				}
			}
			for _, connector := range connectors {
				if seen[connector.ID] {
					return false, fmt.Errorf("imported connector identity collides with an existing group member")
				}
				merged = append(merged, connector.ID)
				seen[connector.ID] = true
			}
			if len(merged) < 2 {
				return false, fmt.Errorf("accepted source update would leave health group %s with fewer than two nodes; add another connector or disable automatic follow", group.ID)
			}
			outside := serverGroupExternalConnectorReferences(synthetic, groupIndex, after.OwnerID, after.ID)
			for id := range oldIDs {
				if !outside[id] {
					removedIDs[id] = true
				}
			}
			for _, connector := range connectors {
				if seenConnectorID(synthetic.Connectors, connector.ID) && !oldIDs[connector.ID] {
					return false, fmt.Errorf("imported connector identity collides with a connector retained elsewhere")
				}
			}
			source.SnapshotID = after.Snapshot.SnapshotID
			source.ConnectorIDs = make([]string, len(connectors))
			for i, connector := range connectors {
				source.ConnectorIDs[i] = connector.ID
			}
			group.ConnectorIDs = merged
			group.Sources[sourceIndex] = source
			newConnectors = append(newConnectors, connectors...)
			hopChanged = true
			changed = true
		}
		if !hopChanged {
			continue
		}
		kept := make([]domain.ServerConnector, 0, len(synthetic.Connectors)+len(newConnectors))
		for _, connector := range synthetic.Connectors {
			if !removedIDs[connector.ID] {
				kept = append(kept, connector)
			}
		}
		kept = append(kept, newConnectors...)
		hop.Connectors = kept
		hop.Balancers = synthetic.Balancers
	}
	return changed, nil
}

func synchronizeDeploymentSource(raw json.RawMessage, deployment *ServerDeployment, before, after Source) ([]byte, bool, error) {
	var root map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&root); err != nil {
		return nil, false, err
	}
	ir, ok := root["ir"].(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("deployment IR is malformed")
	}
	programValues, ok := ir["programs"].([]any)
	if !ok || len(programValues) != len(deployment.IR.Programs) {
		return nil, false, fmt.Errorf("deployment program list is malformed")
	}
	changed := false
	for programIndex := range deployment.IR.Programs {
		programChanged := false
		program := &deployment.IR.Programs[programIndex]
		var removedIDs = map[string]bool{}
		newConnectors := make([]domain.ServerConnector, 0)
		updatedSources := make(map[string]domain.ServerBalancerSource)
		for groupIndex := range program.Balancers {
			group := &program.Balancers[groupIndex]
			sourceIndex := -1
			for i, source := range group.Sources {
				if source.OwnerID == after.OwnerID && source.SourceID == after.ID && source.FollowUpdates {
					if sourceIndex >= 0 {
						return nil, false, fmt.Errorf("duplicate followed source reference in health group %s", group.ID)
					}
					sourceIndex = i
				}
			}
			if sourceIndex < 0 {
				continue
			}
			source := group.Sources[sourceIndex]
			connectors, err := sourceSnapshotConnectors(after, group.ID, source.Filter, sourceLabelRedactor(before.Snapshot, after.Snapshot))
			if err != nil {
				return nil, false, err
			}
			oldIDs := make(map[string]bool, len(source.ConnectorIDs))
			for _, id := range source.ConnectorIDs {
				oldIDs[id] = true
			}
			merged := make([]string, 0, len(group.ConnectorIDs)+len(connectors))
			seen := make(map[string]bool)
			for _, id := range group.ConnectorIDs {
				if !oldIDs[id] && !seen[id] {
					merged = append(merged, id)
					seen[id] = true
				}
			}
			for _, connector := range connectors {
				if seen[connector.ID] {
					return nil, false, fmt.Errorf("imported connector identity collides with an existing group member")
				}
				merged = append(merged, connector.ID)
				seen[connector.ID] = true
			}
			if len(merged) < 2 {
				return nil, false, fmt.Errorf("accepted source update would leave health group %s with fewer than two nodes; add another connector or disable automatic follow", group.ID)
			}
			outside := serverGroupExternalConnectorReferences(*program, groupIndex, after.OwnerID, after.ID)
			for id := range oldIDs {
				if !outside[id] {
					removedIDs[id] = true
				}
			}
			for _, connector := range connectors {
				if seenConnectorID(program.Connectors, connector.ID) && !oldIDs[connector.ID] {
					return nil, false, fmt.Errorf("imported connector identity collides with a connector retained elsewhere")
				}
			}
			source.SnapshotID = after.Snapshot.SnapshotID
			source.ConnectorIDs = make([]string, len(connectors))
			for i, connector := range connectors {
				source.ConnectorIDs[i] = connector.ID
			}
			group.ConnectorIDs = merged
			group.Sources[sourceIndex] = source
			newConnectors = append(newConnectors, connectors...)
			updatedSources[group.ID] = source
			changed = true
			programChanged = true
		}
		if !programChanged {
			continue
		}
		kept := make([]domain.ServerConnector, 0, len(program.Connectors)+len(newConnectors))
		for _, connector := range program.Connectors {
			if !removedIDs[connector.ID] {
				kept = append(kept, connector)
			}
		}
		for _, connector := range newConnectors {
			kept = append(kept, connector)
		}
		program.Connectors = kept
		programMap, ok := programValues[programIndex].(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("deployment program is malformed")
		}
		if err := patchDeploymentProgram(programMap, program, removedIDs, newConnectors, updatedSources); err != nil {
			return nil, false, err
		}
	}
	if !changed {
		return nil, false, nil
	}
	root["status"] = "draft"
	root["updatedAt"] = time.Now().UTC()
	updatedRaw, err := json.Marshal(root)
	if err != nil {
		return nil, false, err
	}
	var updated ServerDeployment
	if err := json.Unmarshal(updatedRaw, &updated); err != nil {
		return nil, false, err
	}
	updated.Diagnostics = []string{}
	if err := serverTLSPlatformDiagnostic(updated.IR); err != nil {
		updated.Diagnostics = append(updated.Diagnostics, err.Error())
	} else if _, err := render.DefaultServers().Render(updated.IR); err != nil {
		updated.Diagnostics = append(updated.Diagnostics, err.Error())
	}
	root["diagnostics"] = updated.Diagnostics
	final, err := json.Marshal(root)
	return final, true, err
}

func patchDeploymentProgram(programMap map[string]any, program *domain.ServerProgram, removedIDs map[string]bool, newConnectors []domain.ServerConnector, updatedSources map[string]domain.ServerBalancerSource) error {
	rawConnectors, ok := programMap["connectors"].([]any)
	if !ok {
		rawConnectors = []any{}
	}
	kept := make([]any, 0, len(rawConnectors)+len(newConnectors))
	for _, value := range rawConnectors {
		connector, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("deployment connector is malformed")
		}
		id, _ := connector["id"].(string)
		if !removedIDs[id] {
			kept = append(kept, connector)
		}
	}
	for _, connector := range newConnectors {
		encoded, err := json.Marshal(connector)
		if err != nil {
			return err
		}
		var value map[string]any
		if err := json.Unmarshal(encoded, &value); err != nil {
			return err
		}
		kept = append(kept, value)
	}
	programMap["connectors"] = kept
	rawGroups, ok := programMap["balancers"].([]any)
	if !ok || len(rawGroups) != len(program.Balancers) {
		return fmt.Errorf("deployment balancers are malformed")
	}
	for i, value := range rawGroups {
		groupMap, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("deployment health group is malformed")
		}
		groupID, _ := groupMap["id"].(string)
		source, ok := updatedSources[groupID]
		if !ok {
			continue
		}
		groupMap["connectorIds"] = program.Balancers[i].ConnectorIDs
		rawSources, ok := groupMap["sources"].([]any)
		if !ok {
			return fmt.Errorf("deployment health group sources are malformed")
		}
		matched := false
		for _, rawSource := range rawSources {
			sourceMap, ok := rawSource.(map[string]any)
			if !ok {
				return fmt.Errorf("deployment health group source is malformed")
			}
			ownerID, _ := sourceMap["ownerId"].(string)
			sourceID, _ := sourceMap["sourceId"].(string)
			if ownerID != source.OwnerID || sourceID != source.SourceID {
				continue
			}
			sourceMap["snapshotId"] = source.SnapshotID
			sourceMap["connectorIds"] = source.ConnectorIDs
			if source.Filter == nil {
				delete(sourceMap, "filter")
			} else {
				sourceMap["filter"] = source.Filter
			}
			matched = true
		}
		if !matched {
			return fmt.Errorf("followed source reference disappeared while synchronizing")
		}
	}
	return nil
}

func sourceSnapshotConnectors(source Source, balancerID string, filter *domain.EndpointFilter, redact func(string) string) ([]domain.ServerConnector, error) {
	connectors := make([]domain.ServerConnector, 0, len(source.Snapshot.Endpoints))
	seen := map[string]bool{}
	for _, endpoint := range source.Snapshot.Endpoints {
		if endpoint.OwnerID != "" && endpoint.OwnerID != source.OwnerID {
			return nil, fmt.Errorf("source snapshot contains an endpoint owned by another account")
		}
		if filter != nil && !domain.MatchesEndpoint(endpoint, *filter) {
			continue
		}
		protocol := endpoint.Connection.Protocol
		if endpoint.OpenVPN != nil || endpoint.OpenVPNDNS != nil || protocol == "shadowtls" || protocol == "wireguard" || protocol == "tailscale" || protocol == "openvpn" || protocol == "openconnect" {
			continue
		}
		id := importedServerConnectorID(source.OwnerID, source.ID, source.Snapshot.SnapshotID, balancerID, endpoint.ID)
		if seen[id] {
			return nil, fmt.Errorf("source connector identity collision")
		}
		seen[id] = true
		name := endpoint.Name
		if name == "" {
			name = endpoint.Connection.Host
		}
		connectors = append(connectors, domain.ServerConnector{ID: id, Name: redact(name), Connection: endpoint.Connection})
	}
	if len(connectors) == 0 {
		return nil, fmt.Errorf("accepted source snapshot has no connector supported by server health groups")
	}
	return connectors, nil
}

func importedServerConnectorID(ownerID, sourceID, snapshotID, balancerID, endpointID string) string {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(strings.Join([]string{ownerID, sourceID, snapshotID, balancerID, endpointID}, "\x00")))
	return fmt.Sprintf("src-%016x", hash.Sum64())
}

func serverGroupExternalConnectorReferences(program domain.ServerProgram, target int, ownerID, sourceID string) map[string]bool {
	used := map[string]bool{}
	addAction := func(action domain.ActionRef) {
		if action.Kind == "forward" && action.Ref != "" {
			used[action.Ref] = true
		}
	}
	if group := program.Balancers[target]; group.FallbackID != "" {
		used[group.FallbackID] = true
	}
	for i, other := range program.Balancers {
		for _, id := range other.ConnectorIDs {
			if i != target {
				used[id] = true
			}
		}
		if i != target && other.FallbackID != "" {
			used[other.FallbackID] = true
		}
		for _, source := range other.Sources {
			if i == target && source.OwnerID == ownerID && source.SourceID == sourceID {
				continue
			}
			for _, id := range source.ConnectorIDs {
				used[id] = true
			}
		}
	}
	addAction(program.DefaultAction)
	for _, rule := range program.Rules {
		addAction(rule.Action)
	}
	for _, principal := range program.Principals {
		addAction(principal.Action)
	}
	for _, connector := range program.Connectors {
		if connector.Via != "" {
			used[connector.Via] = true
		}
	}
	return used
}

func seenConnectorID(connectors []domain.ServerConnector, id string) bool {
	for _, connector := range connectors {
		if connector.ID == id {
			return true
		}
	}
	return false
}
