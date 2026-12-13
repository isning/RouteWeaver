package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	ForwardingPathExposurePublic   = "public"
	ForwardingPathExposureInternal = "internal"
	PublishedHopManaged            = "managed"
	PublishedHopConnector          = "connector"
)

// ForwardingPath is a high-level, user-consumable (or internal) forwarding route
// decoupled from runtime ServerDeployment units. Multiple forwarding paths may
// share the same CoreInstance as long as their enabled ManagedEndpoint IDs are
// disjoint.
type ForwardingPath struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Enabled    bool                `json:"enabled"`
	Exposure   string              `json:"exposure"`
	PublicHost string              `json:"publicHost,omitempty"`
	PublicPort int                 `json:"publicPort,omitempty"`
	Hops       []ForwardingPathHop `json:"hops"`
	UpdatedAt  time.Time           `json:"updatedAt,omitempty"`
}

// ForwardingPathHop describes one ordered step in a ForwardingPath. Managed hops
// reference a ManagedEndpoint by stable ID rather than duplicating CoreInstance
// or raw listen settings; optional per-hop policy fields allow advanced overrides
// without leaking low-level runtime boilerplate into ordinary configuration.
type ForwardingPathHop struct {
	Kind              string              `json:"kind"`
	EndpointID        string              `json:"endpointId,omitempty"`
	IngressID         string              `json:"ingressId,omitempty"`
	ConnectorID       string              `json:"connectorId,omitempty"`
	Connection        *Connection         `json:"connection,omitempty"`
	DefaultAction     ActionRef           `json:"defaultAction,omitempty"`
	Rules             []PolicyRule        `json:"rules,omitempty"`
	Resources         []RuleResource      `json:"resources,omitempty"`
	Connectors        []ServerConnector   `json:"connectors,omitempty"`
	Balancers         []ServerBalancer    `json:"balancers,omitempty"`
	TLS               *ServerTLSOptions   `json:"tls,omitempty"`
	DestinationPolicy *DestinationPolicy  `json:"destinationPolicy,omitempty"`
	XrayFreedom       *XrayFreedomOptions `json:"xrayFreedom,omitempty"`
	Principals        []ServerPrincipal   `json:"principals,omitempty"`
}

// ManagedEndpointIDs returns the ordered list of managed listener IDs along the path.
func (p ForwardingPath) ManagedEndpointIDs() []string {
	ids := make([]string, 0, len(p.Hops))
	for _, hop := range p.Hops {
		if hop.Kind == PublishedHopManaged && hop.EndpointID != "" {
			ids = append(ids, hop.EndpointID)
		}
	}
	return ids
}

// PublishedRouteHops projects the forwarding path into explicit PublishedRouteHops
// when any external connector hop or non-default transit ingress is present.
func (p ForwardingPath) PublishedRouteHops() []PublishedRouteHop {
	needsExplicitHops := false
	for i, hop := range p.Hops {
		if hop.Kind == PublishedHopConnector || (i > 0 && hop.IngressID != "" && hop.IngressID != DefaultEndpointIngressID) {
			needsExplicitHops = true
			break
		}
	}
	if !needsExplicitHops {
		return nil
	}
	out := make([]PublishedRouteHop, 0, len(p.Hops))
	for _, hop := range p.Hops {
		if hop.Kind == PublishedHopManaged {
			out = append(out, PublishedRouteHop{Kind: PublishedHopManaged, EndpointID: hop.EndpointID, IngressID: hop.IngressID})
		} else {
			out = append(out, PublishedRouteHop{Kind: PublishedHopConnector, ConnectorID: hop.ConnectorID})
		}
	}
	return out
}

// PathDeploymentID returns a valid, bounded deployment marker for a path-managed route.
func PathDeploymentID(pathID string) string {
	candidate := "path_" + pathID
	if len(candidate) <= 64 {
		return candidate
	}
	sum := sha256.Sum256([]byte(pathID))
	return "path_" + hex.EncodeToString(sum[:16])
}

// InstanceDeploymentID returns a valid, bounded compiled deployment ID for one CoreInstance.
func InstanceDeploymentID(instanceID string) string {
	candidate := "instdeploy_" + instanceID
	if len(candidate) <= 64 {
		return candidate
	}
	sum := sha256.Sum256([]byte(instanceID))
	return "instdeploy_" + hex.EncodeToString(sum[:16])
}

// ToPublishedRoute projects a public ForwardingPath into a PublishedRoute record
// so entitlements, rates, metering, and client subscriptions resolve it uniformly.
func (p ForwardingPath) ToPublishedRoute() PublishedRoute {
	ids := p.ManagedEndpointIDs()
	entryIngressID := ""
	if len(p.Hops) > 0 && p.Hops[0].Kind == PublishedHopManaged && p.Hops[0].IngressID != "" && p.Hops[0].IngressID != DefaultEndpointIngressID {
		entryIngressID = p.Hops[0].IngressID
	}
	route := PublishedRoute{
		ID:             p.ID,
		Name:           p.Name,
		DeploymentID:   PathDeploymentID(p.ID),
		EndpointIDs:    ids,
		Hops:           p.PublishedRouteHops(),
		EntryIngressID: entryIngressID,
		PublicHost:     p.PublicHost,
		PublicPort:     p.PublicPort,
	}
	if len(ids) > 0 {
		links := make([]string, 0, max(0, len(ids)-1))
		for i := 1; i < len(ids); i++ {
			sum := sha256.Sum256([]byte(ids[i-1] + "\x00" + ids[i]))
			links = append(links, "path_"+hex.EncodeToString(sum[:16]))
		}
		route.Path = RoutePath{ID: p.ID, Entry: ids[0], Exit: ids[len(ids)-1], Links: links}
	}
	return route
}

// ValidateForwardingPath validates structural invariants of a ForwardingPath.
func ValidateForwardingPath(p ForwardingPath) error {
	if !ValidID(p.ID) || strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("valid path id and name required")
	}
	exposure := p.Exposure
	if exposure == "" {
		exposure = ForwardingPathExposurePublic
	}
	if exposure != ForwardingPathExposurePublic && exposure != ForwardingPathExposureInternal {
		return fmt.Errorf("unsupported forwarding path exposure %q", p.Exposure)
	}
	if len(p.Hops) == 0 || len(p.Hops) > 32 {
		return fmt.Errorf("forwarding path requires between 1 and 32 hops")
	}
	if p.Hops[0].Kind != PublishedHopManaged {
		return fmt.Errorf("forwarding path must start with a managed endpoint hop")
	}
	seenEndpoints := map[string]bool{}
	seenConnectors := map[string]bool{}
	for i, hop := range p.Hops {
		switch hop.Kind {
		case PublishedHopManaged:
			if !ValidID(hop.EndpointID) || hop.ConnectorID != "" {
				return fmt.Errorf("hops[%d]: managed hop requires a valid endpointId", i)
			}
			if hop.IngressID != "" && !ValidID(hop.IngressID) {
				return fmt.Errorf("hops[%d]: invalid ingressId %q", i, hop.IngressID)
			}
			if seenEndpoints[hop.EndpointID] {
				return fmt.Errorf("hops[%d]: duplicate managed endpoint %q in path", i, hop.EndpointID)
			}
			seenEndpoints[hop.EndpointID] = true
			if hop.Connection != nil {
				return fmt.Errorf("hops[%d]: managed hop must not carry an external connection", i)
			}
		case PublishedHopConnector:
			if !ValidID(hop.ConnectorID) || hop.EndpointID != "" || hop.IngressID != "" {
				return fmt.Errorf("hops[%d]: connector hop requires a valid connectorId", i)
			}
			if i == 0 || p.Hops[i-1].Kind != PublishedHopManaged && p.Hops[i-1].Kind != PublishedHopConnector {
				return fmt.Errorf("hops[%d]: connector hop requires a preceding hop", i)
			}
			if seenConnectors[hop.ConnectorID] {
				return fmt.Errorf("hops[%d]: duplicate connector hop %q", i, hop.ConnectorID)
			}
			seenConnectors[hop.ConnectorID] = true
			if hop.Connection != nil {
				if err := ValidateConnection(*hop.Connection); err != nil {
					return fmt.Errorf("hops[%d]: invalid connector connection: %w", i, err)
				}
			}
			if len(hop.Rules) > 0 || len(hop.Principals) > 0 || len(hop.Resources) > 0 || len(hop.Connectors) > 0 || len(hop.Balancers) > 0 ||
				hop.TLS != nil || hop.DestinationPolicy != nil || hop.XrayFreedom != nil || hop.DefaultAction != (ActionRef{}) {
				return fmt.Errorf("hops[%d]: connector hop cannot hold managed listener policy", i)
			}
		default:
			return fmt.Errorf("hops[%d]: unsupported hop kind %q", i, hop.Kind)
		}
	}
	if exposure == ForwardingPathExposurePublic {
		if strings.TrimSpace(p.PublicHost) == "" || p.PublicPort < 1 || p.PublicPort > 65535 {
			return fmt.Errorf("public forwarding path requires a valid publicHost and publicPort")
		}
		if err := ValidateConnection(Connection{Protocol: "socks", Host: p.PublicHost, Port: p.PublicPort}); err != nil {
			return fmt.Errorf("invalid public address: %w", err)
		}
	}
	return nil
}

// ForwardingPathRevision returns a deterministic hash representing the exact
// compiled intent of a ForwardingPath together with its resolved endpoints.
// Two core instances compiling different hops of the same path compute the same
// revision hash, allowing cross-instance AppliedManifest proof without forcing
// both cores into one monolithic ServerDeployment.
func ForwardingPathRevision(p ForwardingPath, endpoints map[string]ManagedEndpoint) string {
	type resolvedHop struct {
		Hop      ForwardingPathHop `json:"hop"`
		Endpoint *ManagedEndpoint  `json:"endpoint,omitempty"`
	}
	canonical := struct {
		ID         string        `json:"id"`
		Name       string        `json:"name"`
		Enabled    bool          `json:"enabled"`
		Exposure   string        `json:"exposure"`
		PublicHost string        `json:"publicHost,omitempty"`
		PublicPort int           `json:"publicPort,omitempty"`
		Hops       []resolvedHop `json:"hops"`
	}{
		ID:         p.ID,
		Name:       p.Name,
		Enabled:    p.Enabled,
		Exposure:   p.Exposure,
		PublicHost: p.PublicHost,
		PublicPort: p.PublicPort,
		Hops:       make([]resolvedHop, 0, len(p.Hops)),
	}
	for _, hop := range p.Hops {
		rh := resolvedHop{Hop: hop}
		if rh.Hop.IngressID == DefaultEndpointIngressID {
			rh.Hop.IngressID = ""
		}
		if hop.Kind == PublishedHopManaged {
			if ep, ok := endpoints[hop.EndpointID]; ok {
				copyEP := ep
				rh.Endpoint = &copyEP
			}
		}
		canonical.Hops = append(canonical.Hops, rh)
	}
	b, _ := json.Marshal(canonical)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
