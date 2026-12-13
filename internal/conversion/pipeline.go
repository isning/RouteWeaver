// Package conversion processes frozen, tenant-owned source snapshots. It never
// fetches URLs, mutates inventory, creates server deployments or logs credentials.
package conversion

import (
	"encoding/json"
	"fmt"
	"maps"
	"routeweaver/internal/domain"
	"sort"
	"strings"
)

type Stage struct {
	// Snapshot stages are views, not comparisons against an empty input.
	Comparison string                  `json:"comparison"`
	AddedIDs   []string                `json:"addedIds"`
	Scope      string                  `json:"scope"`
	SourceID   string                  `json:"sourceId,omitempty"`
	StepID     string                  `json:"stepId,omitempty"`
	Endpoints  []domain.ClientEndpoint `json:"endpoints"` // redacted copies only
	RemovedIDs []string                `json:"removedIds"`
	ChangedIDs []string                `json:"changedIds"`
}
type CollectionResult struct {
	Endpoints []domain.ClientEndpoint `json:"endpoints"`
	Stages    []Stage                 `json:"stages"`
	Warnings  []string                `json:"warnings,omitempty"`
}

func ProcessCollection(c domain.Collection, snapshots []domain.SourceSnapshot) (CollectionResult, error) {
	result := CollectionResult{Endpoints: []domain.ClientEndpoint{}, Stages: []Stage{}}
	if !domain.ValidID(c.ID) || !domain.ValidID(c.OwnerID) || strings.TrimSpace(c.Name) == "" {
		return result, fmt.Errorf("collection identity, name and owner required")
	}
	index := map[string]domain.SourceSnapshot{}
	for _, s := range snapshots {
		if _, ok := index[s.SourceID]; ok {
			return result, fmt.Errorf("duplicate source snapshot")
		}
		index[s.SourceID] = s
	}
	selected := map[string]bool{}
	identities := map[string]bool{}
	for i, source := range c.Sources {
		s, ok := index[source.SourceID]
		if !ok || s.OwnerID != c.OwnerID {
			return CollectionResult{}, fmt.Errorf("sources[%d]: source missing or not owned", i)
		}
		if selected[s.SourceID] {
			return CollectionResult{}, fmt.Errorf("sources[%d]: source selected twice", i)
		}
		selected[s.SourceID] = true
		if !domain.ValidID(s.SourceID) || !domain.ValidID(s.SnapshotID) {
			return CollectionResult{}, fmt.Errorf("sources[%d]: invalid snapshot identity", i)
		}
		rawNodes := clone(s.Endpoints)
		nodes := make([]domain.ClientEndpoint, 0, len(rawNodes))
		for j := range rawNodes {
			e := rawNodes[j]
			if e.OwnerID != c.OwnerID || e.Origin != "imported" || !domain.ValidID(e.ID) || identities[e.ID] {
				result.Warnings = append(result.Warnings, fmt.Sprintf("sources[%d].endpoints[%d]: skipped invalid identity, owner or origin", i, j))
				continue
			}
			if err := domain.ValidateClientEndpointConnection(e); err != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("sources[%d].endpoints[%d]: skipped invalid endpoint: %v", i, j, err))
				continue
			}
			identities[e.ID] = true
			e.Provenance = appendUniqueProvenance(e.Provenance, domain.SourceRef{SourceID: s.SourceID, SourceName: s.SourceName, SnapshotID: s.SnapshotID, EndpointID: e.ID})
			nodes = append(nodes, e)
		}
		result.Stages = append(result.Stages, stage("raw", s.SourceID, "", nil, nodes))
		var err error
		nodes, err = applySteps(nodes, source.Steps, "source", s.SourceID, &result.Stages)
		if err != nil {
			return CollectionResult{}, err
		}
		result.Stages = append(result.Stages, stage("source-result", s.SourceID, "", nil, nodes))
		result.Endpoints = append(result.Endpoints, nodes...)
	}
	result.Stages = append(result.Stages, stage("merged", "", "", nil, result.Endpoints))
	var err error
	result.Endpoints, err = applySteps(result.Endpoints, c.Steps, "aggregate", "", &result.Stages)
	if err != nil {
		return CollectionResult{}, err
	}
	return result, nil
}
func applySteps(nodes []domain.ClientEndpoint, steps []domain.ProcessingStep, scope, sourceID string, stages *[]Stage) ([]domain.ClientEndpoint, error) {
	seen := map[string]bool{}
	for i, s := range steps {
		if !domain.ValidID(s.ID) || seen[s.ID] {
			return nil, fmt.Errorf("%s.steps[%d]: invalid or duplicate step identity", scope, i)
		}
		seen[s.ID] = true
		if !s.Enabled {
			continue
		}
		if err := domain.ValidateFilter(s.Filter); err != nil {
			return nil, fmt.Errorf("%s.steps[%d]: %w", scope, i, err)
		}
		before := clone(nodes)
		var err error
		nodes, err = apply(nodes, s)
		if err != nil {
			return nil, fmt.Errorf("%s.steps[%d](%s): %w", scope, i, s.ID, err)
		}
		*stages = append(*stages, stage(scope, sourceID, s.ID, before, nodes))
	}
	return nodes, nil
}
func apply(nodes []domain.ClientEndpoint, s domain.ProcessingStep) ([]domain.ClientEndpoint, error) {
	switch s.Kind {
	case "keep", "drop":
		out := []domain.ClientEndpoint{}
		for _, e := range nodes {
			matches := domain.MatchesEndpoint(e, s.Filter)
			if matches == (s.Kind == "keep") {
				out = append(out, e)
			}
		}
		return out, nil
	case "rename":
		for i := range nodes {
			e := &nodes[i]
			if !domain.MatchesEndpoint(*e, s.Filter) {
				continue
			}
			source := ""
			if len(e.Provenance) > 0 {
				source = e.Provenance[0].SourceName
				if source == "" {
					source = e.Provenance[0].SourceID
				}
			}
			name := strings.NewReplacer("{name}", e.Name, "{region}", e.Region, "{id}", e.ID, "{source}", source).Replace(s.Template)
			if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "{}\r\n") || len(name) > 160 {
				return nil, fmt.Errorf("rename template is empty, too long or has unknown placeholders")
			}
			e.Name = name
		}
	case "sort":
		key := func(e domain.ClientEndpoint) string {
			switch s.SortBy {
			case "name":
				return e.Name
			case "region":
				return e.Region
			case "protocol":
				return e.Connection.Protocol
			default:
				return ""
			}
		}
		if s.SortBy != "name" && s.SortBy != "region" && s.SortBy != "protocol" {
			return nil, fmt.Errorf("unknown sort field")
		}
		sort.SliceStable(nodes, func(i, j int) bool {
			a, b := key(nodes[i]), key(nodes[j])
			if a == b {
				return false
			}
			if s.Descending {
				return a > b
			}
			return a < b
		})
	case "deduplicate":
		out := []domain.ClientEndpoint{}
		seen := map[string]int{}
		for _, e := range nodes {
			if !domain.MatchesEndpoint(e, s.Filter) {
				out = append(out, e)
				continue
			}
			key := connectionKey(e)
			if i, ok := seen[key]; ok {
				for _, p := range e.Provenance {
					out[i].Provenance = appendUniqueProvenance(out[i].Provenance, p)
				}
			} else {
				seen[key] = len(out)
				out = append(out, e)
			}
		}
		return out, nil
	case "override":
		for i := range nodes {
			e := &nodes[i]
			if !domain.MatchesEndpoint(*e, s.Filter) {
				continue
			}
			if s.Override.Region != nil {
				e.Region = *s.Override.Region
			}
			if s.Override.Tags != nil {
				e.Tags = append([]string{}, (*s.Override.Tags)...)
			}
			if s.Override.Host != nil {
				e.Connection.Host = *s.Override.Host
			}
			if s.Override.Port != nil {
				e.Connection.Port = *s.Override.Port
			}
			if err := domain.ValidateClientEndpointConnection(*e); err != nil {
				return nil, fmt.Errorf("invalid connection override: %w", err)
			}
		}
	default:
		return nil, fmt.Errorf("unknown processing kind")
	}
	return nodes, nil
}

// Equality includes credentials but is never returned, persisted or hashed into a
// public ID. Two equal names alone are not duplicate connections.
func connectionKey(e domain.ClientEndpoint) string {
	b, _ := json.Marshal(struct {
		Connection domain.Connection
		WireGuard  *domain.WireGuardOptions
		OpenVPN    *domain.OpenVPNClientOptions
		OpenVPNDNS *domain.OpenVPNDNSOptions
	}{e.Connection, e.WireGuard, e.OpenVPN, e.OpenVPNDNS})
	return string(b)
}
func clone(nodes []domain.ClientEndpoint) []domain.ClientEndpoint {
	out := append([]domain.ClientEndpoint{}, nodes...)
	for i := range out {
		out[i].Tags = append([]string{}, out[i].Tags...)
		out[i].Provenance = append([]domain.SourceRef{}, out[i].Provenance...)
		if out[i].Connection.TUIC != nil {
			o := *out[i].Connection.TUIC
			out[i].Connection.TUIC = &o
		}
		if out[i].Connection.Hysteria2 != nil {
			h := *out[i].Connection.Hysteria2
			h.ServerPorts = append([]string(nil), h.ServerPorts...)
			if h.Obfs != nil {
				obfs := *h.Obfs
				h.Obfs = &obfs
			}
			out[i].Connection.Hysteria2 = &h
		}
		if out[i].Connection.Hysteria != nil {
			h := *out[i].Connection.Hysteria
			h.Network = append([]string(nil), h.Network...)
			h.ServerPorts = append([]string(nil), h.ServerPorts...)
			out[i].Connection.Hysteria = &h
		}
		if out[i].Connection.Snell != nil {
			snell := *out[i].Connection.Snell
			out[i].Connection.Snell = &snell
		}
		if out[i].Connection.Masque != nil {
			m := *out[i].Connection.Masque
			m.RemoteDNS = append([]string(nil), m.RemoteDNS...)
			m.Headers = maps.Clone(m.Headers)
			out[i].Connection.Masque = &m
		}
		if wg := out[i].WireGuard; wg != nil {
			copied := *wg
			copied.Addresses = append([]string(nil), wg.Addresses...)
			if len(wg.Peers) > 0 {
				copied.Peers = make([]domain.WireGuardPeer, len(wg.Peers))
				for j, peer := range wg.Peers {
					peer.AllowedIPs = append([]string(nil), peer.AllowedIPs...)
					peer.Reserved = append([]int(nil), peer.Reserved...)
					copied.Peers[j] = peer
				}
			} else if wg.Peers != nil {
				copied.Peers = []domain.WireGuardPeer{}
			}
			out[i].WireGuard = &copied
		}
		if out[i].Connection.TLS != nil {
			tls := *out[i].Connection.TLS
			tls.ALPN = append([]string{}, tls.ALPN...)
			if tls.Reality != nil {
				reality := *tls.Reality
				tls.Reality = &reality
			}
			out[i].Connection.TLS = &tls
		}
		if shadow := out[i].Connection.ShadowTLS; shadow != nil {
			copy := *shadow
			out[i].Connection.ShadowTLS = &copy
		}
		out[i].Connection.NaiveHeaders = maps.Clone(out[i].Connection.NaiveHeaders)
		if out[i].Connection.Transport != nil {
			transport := *out[i].Connection.Transport
			transport.Headers = maps.Clone(transport.Headers)
			transport.TCPHTTPRequestHeaderValues = cloneHeaderValues(transport.TCPHTTPRequestHeaderValues)
			transport.TCPHTTPResponseHeaderValues = cloneHeaderValues(transport.TCPHTTPResponseHeaderValues)
			transport.TCPHTTPResponseHeaders = maps.Clone(transport.TCPHTTPResponseHeaders)
			transport.FinalMask = cloneFinalMask(transport.FinalMask)
			out[i].Connection.Transport = &transport
		}
		if options := out[i].OpenVPN; options != nil {
			encoded, err := json.Marshal(options)
			if err == nil {
				var copied domain.OpenVPNClientOptions
				if json.Unmarshal(encoded, &copied) == nil {
					out[i].OpenVPN = &copied
				}
			}
		}
		if dns := out[i].OpenVPNDNS; dns != nil {
			copied := *dns
			if dns.AcceptDefaultResolvers != nil {
				value := *dns.AcceptDefaultResolvers
				copied.AcceptDefaultResolvers = &value
			}
			if dns.AcceptSearchDomain != nil {
				value := *dns.AcceptSearchDomain
				copied.AcceptSearchDomain = &value
			}
			out[i].OpenVPNDNS = &copied
		}
	}
	return out
}
func cloneHeaderValues(headers map[string][]string) map[string][]string {
	copy := maps.Clone(headers)
	for name, values := range copy {
		copy[name] = append([]string(nil), values...)
	}
	return copy
}

func cloneFinalMask(fm *domain.FinalMaskOptions) *domain.FinalMaskOptions {
	if fm == nil {
		return nil
	}
	copied := *fm
	if fm.TCP != nil {
		copied.TCP = make([]domain.FinalMaskMask, len(fm.TCP))
		for i, mask := range fm.TCP {
			mask.Settings = cloneAnyMap(mask.Settings)
			copied.TCP[i] = mask
		}
	}
	if fm.UDP != nil {
		copied.UDP = make([]domain.FinalMaskMask, len(fm.UDP))
		for i, mask := range fm.UDP {
			mask.Settings = cloneAnyMap(mask.Settings)
			copied.UDP[i] = mask
		}
	}
	copied.QUICParams = cloneAnyMap(fm.QUICParams)
	return &copied
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	copied := make(map[string]any, len(m))
	for k, v := range m {
		copied[k] = cloneAnyValue(v)
	}
	return copied
}

func cloneAnyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneAnyMap(val)
	case []any:
		copied := make([]any, len(val))
		for i, item := range val {
			copied[i] = cloneAnyValue(item)
		}
		return copied
	default:
		return v
	}
}

func appendUniqueProvenance(in []domain.SourceRef, p domain.SourceRef) []domain.SourceRef {
	for _, v := range in {
		if v == p {
			return in
		}
	}
	return append(in, p)
}
func stage(scope, sourceID, stepID string, before, after []domain.ClientEndpoint) Stage {
	s := Stage{Comparison: "snapshot", AddedIDs: []string{}, Scope: scope, SourceID: sourceID, StepID: stepID, Endpoints: clone(after), RemovedIDs: []string{}, ChangedIDs: []string{}}
	if scope == "source" || scope == "aggregate" {
		s.Comparison = "step-input"
		beforeIDs := map[string]bool{}
		for _, e := range before {
			beforeIDs[e.ID] = true
		}
		for _, e := range after {
			if !beforeIDs[e.ID] {
				s.AddedIDs = append(s.AddedIDs, e.ID)
			}
		}
	}
	index := map[string]domain.ClientEndpoint{}
	for _, e := range after {
		index[e.ID] = e
	}
	for _, old := range before {
		next, ok := index[old.ID]
		if !ok {
			s.RemovedIDs = append(s.RemovedIDs, old.ID)
		} else {
			a, _ := json.Marshal(old)
			b, _ := json.Marshal(next)
			if string(a) != string(b) {
				s.ChangedIDs = append(s.ChangedIDs, old.ID)
			}
		}
	}
	for i := range s.Endpoints {
		if shadow := s.Endpoints[i].Connection.ShadowTLS; shadow != nil {
			shadow.Password = ""
		}
		s.Endpoints[i].Connection.NaiveHeaders = nil
		s.Endpoints[i].Connection.UUID = ""
		if s.Endpoints[i].Connection.Transport != nil {
			transport := s.Endpoints[i].Connection.Transport
			transport.Headers = nil
			transport.TCPHTTPRequestHeaderValues = nil
			transport.TCPHTTPResponseHeaderValues = nil
			transport.TCPHTTPResponseHeaders = nil
			if transport.FinalMask != nil {
				for j := range transport.FinalMask.TCP {
					transport.FinalMask.TCP[j].Settings = nil
				}
				for j := range transport.FinalMask.UDP {
					transport.FinalMask.UDP[j].Settings = nil
				}
				transport.FinalMask.QUICParams = nil
			}
		}
		if s.Endpoints[i].Connection.TLS != nil && s.Endpoints[i].Connection.TLS.Reality != nil {
			s.Endpoints[i].Connection.TLS.Reality.ShortID = ""
		}
		s.Endpoints[i].Connection.Username = ""
		s.Endpoints[i].Connection.Password = ""
		if h := s.Endpoints[i].Connection.Hysteria2; h != nil && h.Obfs != nil {
			h.Obfs.Password = ""
		}
		if h := s.Endpoints[i].Connection.Hysteria; h != nil {
			h.Obfs = ""
		}
		if snell := s.Endpoints[i].Connection.Snell; snell != nil {
			snell.UserKey = ""
		}
		if m := s.Endpoints[i].Connection.Masque; m != nil {
			m.Headers = nil
		}
		s.Endpoints[i].Connection.SSHPrivateKey = ""
		s.Endpoints[i].Connection.SSHPrivateKeyPassphrase = ""
		if wg := s.Endpoints[i].WireGuard; wg != nil {
			wg.PrivateKey = ""
			for j := range wg.Peers {
				wg.Peers[j].PreSharedKey = ""
			}
		}
		if options := s.Endpoints[i].OpenVPN; options != nil {
			options.StaticKey = nil
			options.StaticKeyPath = ""
			if options.TLS != nil {
				options.TLS.ClientKey = nil
				options.TLS.ClientKeyPath = ""
				if options.TLS.ControlWrap != nil {
					options.TLS.ControlWrap.Key = nil
					options.TLS.ControlWrap.KeyPath = ""
				}
			}
		}
	}
	return s
}
