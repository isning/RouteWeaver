package render

import (
	"encoding/json"
	"fmt"

	"routeweaver/internal/domain"
)

const maxXrayNodesBytes = 1 << 20

// XrayClient publishes node subscriptions and complete Xray configurations.
type XrayClient struct{}

func (XrayClient) ClientCapability() ClientCapability {
	return ClientCapability{AdapterID: "xray", Versions: []string{ClientXrayVersion, HistoricalClientXrayVersion},
		Protocols: []string{"http", "socks", "shadowsocks", "vless", "vmess", "trojan", "masque"},
		Groups:    []string{"manual", "url-test", "load-balance"}, MatchOps: []string{"domain", "domain-suffix", "domain-keyword", "domain-regex", "ip-cidr", "geoip", "geosite", "source-ip-cidr", "destination-port", "source-port", "network", "application-protocol", "http-header", "and", "or", "not"},
		Runtime: []string{"dns", "sniff"}}
}

func (XrayClient) NormalizeName(name string) string { return name }

func (a XrayClient) RenderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string) (ClientResult, error) {
	return a.renderClient(p, target, mode, names, nil)
}

func (XrayClient) renderClient(p domain.ClientProfileIR, target Target, mode OutputMode, names map[string]string, budget *renderBudget) (ClientResult, error) {
	filtered := make([]domain.ClientEndpoint, 0, len(p.Endpoints))
	var firstErr error
	for i, endpoint := range p.Endpoints {
		if target.Version != ClientXrayVersion && endpoint.Connection.Protocol == "masque" {
			if firstErr == nil {
				firstErr = fmt.Errorf("endpoints[%d]: MASQUE_TARGET_UNSUPPORTED: select Xray %s", i, ClientXrayVersion)
			}
			continue
		}
		if target.Version == HistoricalClientXrayVersion {
			if transport := endpoint.Connection.Transport; transport != nil {
				if transport.FinalMask != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("endpoints[%d]: FINALMASK_TARGET_UNSUPPORTED: select Xray %s", i, ClientXrayVersion)
					}
					continue
				}
				if transport.Type == "mkcp" {
					if firstErr == nil {
						firstErr = fmt.Errorf("endpoints[%d]: MKCP_TRANSPORT_TARGET_UNSUPPORTED: select Xray %s", i, ClientXrayVersion)
					}
					continue
				}
				if transport.XHTTPMultiplex != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("endpoints[%d]: XHTTP_MULTIPLEX_TARGET_UNSUPPORTED: select Xray %s", i, ClientXrayVersion)
					}
					continue
				}
			}
		}
		if !supportsXrayClientOutbound(endpoint.Connection) {
			if firstErr == nil {
				firstErr = fmt.Errorf("endpoints[%d]: XRAY_ENDPOINT_UNSUPPORTED: endpoint cannot be exported", i)
			}
			continue
		}
		filtered = append(filtered, endpoint)
	}
	if len(p.Endpoints) > 0 && len(filtered) == 0 {
		if firstErr != nil {
			return ClientResult{}, firstErr
		}
		return ClientResult{}, fmt.Errorf("XRAY_CONFIGURATION_UNSUPPORTED: no compatible endpoints for Xray")
	}
	p.Endpoints = filtered
	var filename, body string
	if mode == NodesOnly {
		filename, body = "xray-nodes.json", XrayNodeConfigs(p, names)
	} else {
		filename = "xray.json"
		var err error
		body, err = compileXrayFullConfig(p, names)
		if err != nil {
			return ClientResult{}, err
		}
	}
	if body == "" {
		return ClientResult{}, fmt.Errorf("XRAY_CONFIGURATION_UNSUPPORTED: this target cannot preserve the selected configuration")
	}
	if err := budget.artifact(body, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	return ClientResult{
		Artifacts: []domain.Artifact{{Path: filename, Content: body}},
		Names:     names, NameAllocations: p.NameAllocations,
	}, nil
}

// XrayNodeConfigs produces individually runnable Xray configurations for a
// nodes-only publication. Each configuration has one local SOCKS listener and
// one outbound; no routing policy or fallback is inferred.
func XrayNodeConfigs(profile domain.ClientProfileIR, names map[string]string) string {
	if profile.NativeOverride != nil || len(profile.Endpoints) == 0 {
		return ""
	}
	inbound := map[string]any{
		"listen": "127.0.0.1", "port": 10808, "protocol": "socks",
		"settings": map[string]any{"auth": "noauth", "udp": true},
	}
	configs := make([]json.RawMessage, 0, len(profile.Endpoints))
	size := 2
	for _, endpoint := range profile.Endpoints {
		connection := endpoint.Connection
		name := names[endpoint.ID]
		if name == "" || !supportsXrayClientOutbound(connection) {
			continue
		}
		doc := map[string]any{
			"remarks":   name,
			"log":       map[string]any{"loglevel": "warning"},
			"inbounds":  []any{inbound},
			"outbounds": []any{xrayConnection(connection, "proxy")},
		}
		encoded, err := marshalCompactJSONNoHTMLEscape(doc)
		if err != nil || size+len(encoded)+1 > maxXrayNodesBytes {
			continue
		}
		configs = append(configs, encoded)
		size += len(encoded) + 1
	}
	if len(configs) == 0 {
		return ""
	}
	body, err := marshalCompactJSONNoHTMLEscape(configs)
	if err != nil {
		return ""
	}
	return string(body)
}

func supportsXrayClientOutbound(connection domain.Connection) bool {
	if validateOutboundTarget(connection, "xray") != nil {
		return false
	}
	switch connection.Protocol {
	case "socks", "shadowsocks":
		return connection.TLS == nil && connection.Transport == nil && connection.ShadowsocksPlugin == nil
	case "http":
		return connection.Transport == nil
	default:
		return true
	}
}
