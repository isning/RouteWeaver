package render

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
)

// ScopedOutboundTag is the native tag for a zero-based listener position in a multi-listener configuration.
func ScopedOutboundTag(listenerIndex int, tag string) string {
	return fmt.Sprintf("rw-%d-%s", listenerIndex+1, tag)
}

func (r *ServerRegistry) renderInstanceListeners(ir domain.ServerDeploymentIR) ([]domain.Artifact, error) {
	instance := ir.Programs[0].Instance
	if !IsSingBoxServerAdapter(instance.AdapterID) && !IsXrayServerAdapter(instance.AdapterID) {
		return nil, fmt.Errorf("multiple listeners are unsupported by adapter %s", instance.AdapterID)
	}
	singbox := IsSingBoxServerAdapter(instance.AdapterID)
	var descriptor entrypolicy.Descriptor
	subjects := map[string]bool{}
	entryPolicies := map[string]entrypolicy.DestinationPolicy{}
	distinctPolicies := false
	var principalRules []any
	policyPath := instance.ID + "/entry-policy.json"
	path := instance.ID + "/config.json"
	merged := map[string]any{"log": xrayLogConfig(instance)}
	inbounds := []any{}
	var outbounds, endpoints, rules []any
	var xrayBalancers []any
	var xrayDomainStrategy string
	xrayObsSelectors := map[string]bool{}
	var xrayObsURL, xrayObsInterval string
	var xrayNeedsBurst bool
	var xrayBurstPingConfig map[string]any
	sharedWireGuard := map[string]map[string]any{}
	sharedOpenVPN := map[string]map[string]any{}
	sharedOpenConnect := map[string]map[string]any{}
	sharedTailscale := map[string]map[string]any{}
	var resources []domain.Artifact
	var ruleSets []map[string]any
	listeners := map[string]bool{}
	addresses := map[int][]listenerBinding{}
	files := map[string]string{}
	for _, source := range ir.Programs {
		program, err := resolveListenerFallbackTargets(source, ir.Programs)
		if err != nil {
			return nil, err
		}
		listener := program.Listener
		if !reflect.DeepEqual(program.Instance, instance) {
			return nil, fmt.Errorf("listener %q has different settings for core %q; synchronize the core settings before publishing", listener.ID, instance.ID)
		}
		if listeners[listener.ID] {
			return nil, fmt.Errorf("listener %q appears more than once on core %q", listener.ID, instance.ID)
		}
		listeners[listener.ID] = true

		// A provisioned sibling may keep running while this listener has no
		// active credentials. Preserve its TLS material for publication review.
		if len(program.Principals) == 0 {
			inactiveSupported := false
			if renderer, ok := r.adapters[instance.AdapterID]; ok {
				inactiveSupported = has(renderer.ServerCapability().Protocols, listener.Connection.Protocol)
			}
			if !domain.ValidID(listener.ID) || listener.InstanceID != instance.ID || !inactiveSupported {
				return nil, fmt.Errorf("invalid inactive managed listener")
			}
			if err := domain.ValidateServerListener(program); err != nil {
				return nil, err
			}
			if err := validateServerTLS(program); err != nil {
				return nil, err
			}
			if program.TLS != nil && program.TLS.CertificatePEM != "" {
				resources = append(resources,
					domain.Artifact{Path: instance.ID + "/" + ListenerTLSArtifactPath(listener.ID, program.TLS.CertificatePath, true), Content: program.TLS.CertificatePEM},
					domain.Artifact{Path: instance.ID + "/" + ListenerTLSArtifactPath(listener.ID, program.TLS.KeyPath, true), Content: program.TLS.PrivateKeyPEM})
			}
			continue
		}
		address, err := netip.ParseAddr(listener.Connection.Host)
		if err != nil {
			return nil, fmt.Errorf("listener %s must bind an explicit IP address", listener.ID)
		}
		port := listener.Connection.Port
		binding := listenerBinding{id: listener.ID, address: address.Unmap(), ipv6Only: listener.IPv6Only, network: listenerNetworks(instance.AdapterID, listener)}
		for _, existing := range addresses[port] {
			if binding.overlaps(existing) {
				return nil, fmt.Errorf("listeners %s and %s have overlapping bindings on port %d", existing.id, listener.ID, port)
			}
		}
		addresses[port] = append(addresses[port], binding)
		if program.TLS != nil && program.TLS.Reality == nil {
			if err := validateServerTLS(program); err != nil {
				return nil, err
			}
			tls := *program.TLS
			tls.CertificatePath = ListenerTLSArtifactPath(listener.ID, tls.CertificatePath, true)
			tls.KeyPath = ListenerTLSArtifactPath(listener.ID, tls.KeyPath, true)
			program.TLS = &tls
		}
		single := ir
		single.Programs = []domain.ServerProgram{program}
		single.Programs[0].Instance.NativeOverride = nil
		artifacts, err := r.renderDeployment(single, false)
		if err != nil {
			return nil, err
		}
		for _, artifact := range artifacts {
			if artifact.Path == policyPath {
				var next entrypolicy.Descriptor
				if err := json.Unmarshal([]byte(artifact.Content), &next); err != nil {
					return nil, err
				}
				slices.Sort(next.DestinationPolicy.AllowCIDRs)
				if len(descriptor.Bindings) == 0 {
					descriptor = next
					descriptor.Bindings = nil
				} else if !slices.Equal(descriptor.DestinationPolicy.AllowCIDRs, next.DestinationPolicy.AllowCIDRs) {
					distinctPolicies = true
				}
				entryPolicies[listener.ID] = next.DestinationPolicy
				for _, binding := range next.Bindings {
					if subjects[binding.SubjectID] {
						return nil, fmt.Errorf("managed principal subject is duplicated across listeners")
					}
					subjects[binding.SubjectID] = true
				}
				descriptor.Bindings = append(descriptor.Bindings, next.Bindings...)
				continue
			}
			if artifact.Path != path {
				if prior, exists := files[artifact.Path]; exists {
					if prior != artifact.Content {
						return nil, fmt.Errorf("conflicting listener resource path %q", artifact.Path)
					}
					continue
				}
				files[artifact.Path] = artifact.Content
				resources = append(resources, artifact)
			}
		}
		var config struct {
			Inbounds  []any
			Outbounds []map[string]any
			Endpoints []map[string]any
			Routing   struct {
				DomainStrategy string           `json:"domainStrategy"`
				Rules          []map[string]any `json:"rules"`
				Balancers      []map[string]any `json:"balancers"`
			} `json:"routing"`
			Route struct {
				Rules    []map[string]any
				Final    string
				RuleSets []map[string]any `json:"rule_set"`
			}
			Observatory                 map[string]any `json:"observatory"`
			BurstObservatory            map[string]any `json:"burstObservatory"`
			DNS, Experimental, NTP, Log map[string]any
		}
		if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
			return nil, err
		}
		prefix := ScopedOutboundTag(len(listeners)-1, "")
		sharedTags := map[string]string{}
		addWireGuard := func(tunnel map[string]any, destination *[]any) error {
			tag, ok := tunnel["tag"].(string)
			if !ok || tag == "" {
				return fmt.Errorf("multi-listener WireGuard endpoint is missing its tag")
			}
			nativeTag := "rw-wireguard-" + tag
			sharedTags[tag] = nativeTag
			tunnel["tag"] = nativeTag
			if prior, exists := sharedWireGuard[tag]; exists {
				if !reflect.DeepEqual(prior, tunnel) {
					return fmt.Errorf("conflicting WireGuard connector %q", tag)
				}
				return nil
			}
			sharedWireGuard[tag] = tunnel
			*destination = append(*destination, tunnel)
			return nil
		}
		for _, endpoint := range config.Endpoints {
			switch endpoint["type"] {
			case "wireguard":
				if err := addWireGuard(endpoint, &endpoints); err != nil {
					return nil, err
				}
			case "openvpn-client":
				tag, ok := endpoint["tag"].(string)
				if !ok || tag == "" {
					return nil, fmt.Errorf("multi-listener OpenVPN endpoint is missing its tag")
				}
				nativeTag := "rw-openvpn-" + tag
				sharedTags[tag] = nativeTag
				endpoint["tag"] = nativeTag
				if prior, exists := sharedOpenVPN[tag]; exists {
					if !reflect.DeepEqual(prior, endpoint) {
						return nil, fmt.Errorf("conflicting OpenVPN connector %q", tag)
					}
				} else {
					sharedOpenVPN[tag] = endpoint
					endpoints = append(endpoints, endpoint)
				}
			case "openconnect":
				tag, ok := endpoint["tag"].(string)
				if !ok || tag == "" {
					return nil, fmt.Errorf("multi-listener OpenConnect endpoint is missing its tag")
				}
				nativeTag := "rw-openconnect-" + tag
				sharedTags[tag] = nativeTag
				endpoint["tag"] = nativeTag
				if prior, exists := sharedOpenConnect[tag]; exists {
					if !reflect.DeepEqual(prior, endpoint) {
						return nil, fmt.Errorf("conflicting OpenConnect connector %q", tag)
					}
				} else {
					sharedOpenConnect[tag] = endpoint
					endpoints = append(endpoints, endpoint)
				}
			case "tailscale":
				tag, ok := endpoint["tag"].(string)
				if !ok || tag == "" {
					return nil, fmt.Errorf("multi-listener Tailscale endpoint is missing its tag")
				}
				nativeTag := "rw-tailscale-" + tag
				sharedTags[tag] = nativeTag
				endpoint["tag"] = nativeTag
				if prior, exists := sharedTailscale[tag]; exists {
					if !reflect.DeepEqual(prior, endpoint) {
						return nil, fmt.Errorf("conflicting Tailscale connector %q", tag)
					}
				} else {
					sharedTailscale[tag] = endpoint
					endpoints = append(endpoints, endpoint)
				}
			default:
				return nil, fmt.Errorf("multi-listener endpoint type %q is unsupported", endpoint["type"])
			}
		}
		scopeTag := func(tag string) string {
			if shared, exists := sharedTags[tag]; exists {
				return shared
			}
			return prefix + tag
		}
		if singbox {
			merged["log"] = config.Log
			priorDNS, _ := merged["dns"].(map[string]any)
			dns, err := mergeOpenVPNDNS(priorDNS, config.DNS, sharedTags)
			if err != nil {
				return nil, err
			}
			merged["dns"] = dns
			if config.NTP != nil {
				merged["ntp"] = config.NTP
			}
			if config.Experimental != nil {
				merged["experimental"] = config.Experimental
			}
			scopedRuleSets := make(map[string]bool, len(config.Route.RuleSets))
			for _, set := range config.Route.RuleSets {
				origTag, ok := set["tag"].(string)
				if !ok || origTag == "" {
					return nil, fmt.Errorf("multi-listener rule_set is missing its tag")
				}
				scopedRuleSets[origTag] = true
				set["tag"] = prefix + origTag
				if client, ok := set["http_client"].(map[string]any); ok {
					if detour, ok := client["detour"].(string); ok {
						client["detour"] = scopeTag(detour)
					}
				}
				ruleSets = append(ruleSets, set)
			}
			for _, rule := range config.Route.Rules {
				scopeSingBoxRuleSets(rule, prefix)
				if rule["type"] == "logical" || rule["invert"] == true {
					scoped := map[string]any{"type": "logical", "mode": "and", "rules": []any{map[string]any{"inbound": []string{listener.ID}}, rule}}
					for _, key := range []string{"action", "outbound"} {
						if value, ok := rule[key]; ok {
							scoped[key] = value
							delete(rule, key)
						}
					}
					rule = scoped
				} else {
					rule["inbound"] = []string{listener.ID}
				}
				if tag, ok := rule["outbound"].(string); ok {
					rule["outbound"] = scopeTag(tag)
				}
				rules = append(rules, rule)
			}
			rules = append(rules, map[string]any{"inbound": []string{listener.ID}, "action": "route", "outbound": scopeTag(config.Route.Final)})
		}
		tags := sharedTags
		var listenerOutbounds []map[string]any
		var listenerOrigTags []string
		if !singbox && len(config.Outbounds) > 999999 {
			return nil, fmt.Errorf("multi-listener Xray outbound count exceeds limit")
		}
		for index, outbound := range config.Outbounds {
			tag, ok := outbound["tag"].(string)
			if !ok || tag == "" {
				return nil, fmt.Errorf("multi-listener outbound is missing its tag")
			}
			if outbound["protocol"] == "wireguard" {
				if err := addWireGuard(outbound, &outbounds); err != nil {
					return nil, err
				}
				continue
			}
			listenerOutbounds = append(listenerOutbounds, outbound)
			listenerOrigTags = append(listenerOrigTags, tag)
			tags[tag] = prefix + tag
			if !singbox {
				tags[tag] = fmt.Sprintf("%s%06d", prefix, index+1)
			}
		}
		for _, outbound := range listenerOutbounds {
			outbound["tag"] = tags[outbound["tag"].(string)]
			if via, ok := outbound["detour"].(string); ok {
				outbound["detour"] = tags[via]
			}
			if members, ok := outbound["outbounds"].([]any); ok {
				for i, member := range members {
					if m, ok := member.(string); ok {
						members[i] = scopeTag(m)
					}
				}
			}
			if def, ok := outbound["default"].(string); ok && def != "" {
				outbound["default"] = scopeTag(def)
			}
			if stream, ok := outbound["streamSettings"].(map[string]any); ok {
				if socket, ok := stream["sockopt"].(map[string]any); ok {
					if via, ok := socket["dialerProxy"].(string); ok {
						socket["dialerProxy"] = tags[via]
					}
				}
			}
			outbounds = append(outbounds, outbound)
		}
		balancerTags := map[string]string{}
		if !singbox {
			if ds := config.Routing.DomainStrategy; ds != "" {
				if xrayDomainStrategy == "" || xrayDomainStrategy == "AsIs" {
					xrayDomainStrategy = ds
				} else if ds != "AsIs" && ds != xrayDomainStrategy {
					return nil, fmt.Errorf("core %q has conflicting Xray routing domainStrategy across listeners (%q vs %q)", instance.ID, xrayDomainStrategy, ds)
				}
			}
			for _, bal := range config.Routing.Balancers {
				bTag, ok := bal["tag"].(string)
				if !ok || bTag == "" {
					return nil, fmt.Errorf("multi-listener balancer is missing its tag")
				}
				scopedBal := prefix + bTag
				balancerTags[bTag] = scopedBal
				bal["tag"] = scopedBal
				if rawSel, ok := bal["selector"].([]any); ok {
					for i, item := range rawSel {
						if s, ok := item.(string); ok {
							if scoped, exists := tags[s]; exists {
								rawSel[i] = scoped
							} else {
								rawSel[i] = prefix + s
							}
						}
					}
				}
				if fb, ok := bal["fallbackTag"].(string); ok && fb != "" {
					if scoped, exists := tags[fb]; exists {
						bal["fallbackTag"] = scoped
					} else {
						bal["fallbackTag"] = prefix + fb
					}
				}
				if strat, ok := bal["strategy"].(map[string]any); ok {
					if settings, ok := strat["settings"].(map[string]any); ok {
						if rawCosts, ok := settings["costs"].([]any); ok && len(rawCosts) > 0 {
							rewrittenCosts := make([]any, 0, len(rawCosts))
							for _, item := range rawCosts {
								costMap, ok := item.(map[string]any)
								if !ok {
									continue
								}
								match, _ := costMap["match"].(string)
								isRe, _ := costMap["regexp"].(bool)
								val := costMap["value"]
								if !isRe {
									if scoped, exact := tags[match]; exact {
										rewrittenCosts = append(rewrittenCosts, map[string]any{"match": scoped, "regexp": false, "value": val})
										continue
									}
									for _, origTag := range listenerOrigTags {
										if strings.Contains(origTag, match) {
											rewrittenCosts = append(rewrittenCosts, map[string]any{"match": tags[origTag], "regexp": false, "value": val})
										}
									}
								} else if re, err := regexp.Compile(match); err == nil {
									for _, origTag := range listenerOrigTags {
										if re.MatchString(origTag) {
											rewrittenCosts = append(rewrittenCosts, map[string]any{"match": tags[origTag], "regexp": false, "value": val})
										}
									}
								}
							}
							if len(rewrittenCosts) > 0 {
								settings["costs"] = rewrittenCosts
							} else {
								delete(settings, "costs")
							}
						}
					}
				}
				xrayBalancers = append(xrayBalancers, bal)
			}
			collectObsSelectors := func(obs map[string]any) {
				if rawSel, ok := obs["subjectSelector"].([]any); ok {
					for _, item := range rawSel {
						if s, ok := item.(string); ok {
							if scoped, exists := tags[s]; exists {
								xrayObsSelectors[scoped] = true
							} else {
								xrayObsSelectors[prefix+s] = true
							}
						}
					}
				}
			}
			if config.BurstObservatory != nil {
				collectObsSelectors(config.BurstObservatory)
				xrayNeedsBurst = true
				if pc, ok := config.BurstObservatory["pingConfig"].(map[string]any); ok {
					if xrayBurstPingConfig == nil {
						xrayBurstPingConfig = pc
					} else if !reflect.DeepEqual(xrayBurstPingConfig, pc) {
						return nil, fmt.Errorf("core %q has conflicting Xray burstObservatory pingConfig across listeners", instance.ID)
					}
				}
			}
			if config.Observatory != nil {
				collectObsSelectors(config.Observatory)
				if u, ok := config.Observatory["probeUrl"].(string); ok && u != "" {
					if xrayObsURL == "" {
						xrayObsURL = u
					} else if u != xrayObsURL {
						return nil, fmt.Errorf("core %q has conflicting Xray observatory probeUrl across listeners (%q vs %q)", instance.ID, xrayObsURL, u)
					}
				}
				if iv, ok := config.Observatory["probeInterval"].(string); ok && iv != "" {
					if xrayObsInterval == "" {
						xrayObsInterval = iv
					} else if iv != xrayObsInterval {
						return nil, fmt.Errorf("core %q has conflicting Xray observatory probeInterval across listeners (%q vs %q)", instance.ID, xrayObsInterval, iv)
					}
				}
			}
		}
		for _, rule := range config.Routing.Rules {
			if bTag, ok := rule["balancerTag"].(string); ok && bTag != "" {
				scoped, exists := balancerTags[bTag]
				if !exists {
					return nil, fmt.Errorf("multi-listener routing rule references missing balancer %q", bTag)
				}
				rule["balancerTag"] = scoped
			} else {
				tag, ok := rule["outboundTag"].(string)
				if !ok || tag == "" {
					return nil, fmt.Errorf("multi-listener routing rule is missing its outbound tag")
				}
				rule["outboundTag"] = tags[tag]
			}
			if rule["user"] != nil {
				principalRules = append(principalRules, rule)
			} else {
				rules = append(rules, rule)
			}
		}
		inbounds = append(inbounds, config.Inbounds...)
	}
	// A connection without a matching inbound route must not inherit another
	// listener's default exit. Xray otherwise falls back to the first outbound.
	if singbox {
		rules = append(rules, map[string]any{"action": "reject"})
		defaultResolver := "rw-system-dns"
		if dns, ok := merged["dns"].(map[string]any); ok {
			if final, ok := dns["final"].(string); ok && final != "" {
				defaultResolver = final
			}
		}
		route := map[string]any{"rules": rules, "default_domain_resolver": defaultResolver}
		if len(ruleSets) > 0 {
			route["rule_set"] = ruleSets
		}
		merged["route"] = route
	} else {
		outbounds = append([]any{map[string]any{"tag": "rw-unmatched", "protocol": "blackhole"}}, outbounds...)
		routing := map[string]any{"rules": append(principalRules, rules...)}
		if xrayDomainStrategy != "" {
			routing["domainStrategy"] = xrayDomainStrategy
		}
		if len(xrayBalancers) > 0 {
			routing["balancers"] = xrayBalancers
		}
		merged["routing"] = routing
		if len(xrayObsSelectors) > 0 {
			subjectSelector := make([]string, 0, len(xrayObsSelectors))
			for s := range xrayObsSelectors {
				subjectSelector = append(subjectSelector, s)
			}
			slices.Sort(subjectSelector)
			if xrayNeedsBurst {
				if xrayBurstPingConfig != nil {
					if dest, _ := xrayBurstPingConfig["destination"].(string); xrayObsURL != "" && dest != "" && dest != xrayObsURL {
						return nil, fmt.Errorf("core %q has conflicting Xray observatory probeUrl and burstObservatory destination across listeners (%q vs %q)", instance.ID, xrayObsURL, dest)
					}
					if iv, _ := xrayBurstPingConfig["interval"].(string); xrayObsInterval != "" && iv != "" && iv != xrayObsInterval {
						return nil, fmt.Errorf("core %q has conflicting Xray observatory probeInterval and burstObservatory interval across listeners (%q vs %q)", instance.ID, xrayObsInterval, iv)
					}
				}
				merged["burstObservatory"] = map[string]any{
					"subjectSelector": subjectSelector,
					"pingConfig":      xrayBurstPingConfig,
				}
			} else {
				merged["observatory"] = map[string]any{
					"subjectSelector": subjectSelector,
					"probeUrl":        xrayObsURL,
					"probeInterval":   xrayObsInterval,
				}
			}
		}
	}
	if len(descriptor.Bindings) == 0 {
		return nil, fmt.Errorf("MANAGED_PRINCIPALS_REQUIRED: authenticated managed principals required")
	}
	if len(descriptor.Bindings) > 1000 {
		return nil, fmt.Errorf("combined managed binding count exceeds 1000")
	}
	restrictionOnly := false
	switch typed := r.adapters[instance.AdapterID].(type) {
	case ManagedXrayServer:
		restrictionOnly = typed.restrictionOnly
	case ManagedSingBoxServer:
		restrictionOnly = typed.restrictionOnly
	}
	if !restrictionOnly {
		if err := entrypolicy.ValidateTerminalCapacity(descriptor.Bindings); err != nil {
			return nil, err
		}
	}
	if distinctPolicies {
		descriptor.EntryDestinationPolicies = entryPolicies
		descriptor.DestinationPolicy = entrypolicy.DestinationPolicy{}
	}
	policy, err := json.MarshalIndent(descriptor, "", "  ")
	if err != nil {
		return nil, err
	}
	resources = append(resources, domain.Artifact{Path: policyPath, Content: string(policy) + "\n"})
	merged["inbounds"], merged["outbounds"] = inbounds, outbounds
	if len(endpoints) != 0 {
		merged["endpoints"] = endpoints
	}
	if IsXrayServerAdapter(instance.AdapterID) && instance.DNSUpstream.Address != "" {
		addXrayDNSUpstream(merged, instance.DNSUpstream, instance.DNSClientSubnet, instance.DNSCacheDisabled, instance.DNSCacheRefresh)
	}
	if !singbox {
		if len(instance.DNSRoutes) > 0 {
			addXrayDNSRoutes(merged, instance.DNSRoutes)
		}
		if len(instance.DNSHosts) > 0 {
			addXrayDNSHostMappings(merged, instance.DNSHosts)
		}
	}
	if singbox && instance.NativeOverride != nil {
		if err := applyServerSingBoxNative(merged, ir.Programs); err != nil {
			return nil, err
		}
	} else if instance.AdapterID == ServerAdapterManagedXray && instance.NativeOverride != nil {
		if err := applyServerXrayNative(merged, ir.Programs); err != nil {
			return nil, err
		}
	}
	content, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]domain.Artifact{{Path: path, Content: string(content) + "\n"}}, resources...), nil
}

func resolveListenerFallbackTargets(program domain.ServerProgram, programs []domain.ServerProgram) (domain.ServerProgram, error) {
	// The resolver clears stable IDs after replacing them with the concrete
	// address for this render. Keep that projection local to the returned copy.
	program.Listener.Fallbacks = slices.Clone(program.Listener.Fallbacks)
	resolve := func(id string, current domain.ManagedEndpoint) (string, int, error) {
		if id == "" {
			return current.Connection.Host, current.Connection.Port, nil
		}
		for _, candidate := range programs {
			if candidate.Listener.ID != id {
				continue
			}
			target := candidate.Listener
			if target.ID == current.ID || target.InstanceID != current.InstanceID || candidate.Instance.HostID != program.Instance.HostID {
				return "", 0, fmt.Errorf("fallback target listener %q must be a different listener on the same core and server", id)
			}
			if target.Connection.Port < 1 || target.Connection.Port > 65535 || target.Connection.Protocol == "cloudflared" || target.Connection.Protocol == "tun" || target.Connection.Transport != nil && (target.Connection.Transport.Type == "quic" || target.Connection.Transport.Type == "mkcp") {
				return "", 0, fmt.Errorf("fallback target listener %q must accept TCP connections", id)
			}
			host := target.Connection.Host
			if host == "0.0.0.0" {
				host = "127.0.0.1"
			} else if host == "::" {
				host = "::1"
			}
			if strings.TrimSpace(host) == "" {
				return "", 0, fmt.Errorf("fallback target listener %q has no local address", id)
			}
			return host, target.Connection.Port, nil
		}
		return "", 0, fmt.Errorf("fallback target listener %q is not in this core configuration", id)
	}
	if id := program.Listener.FallbackListenerID; id != "" {
		if program.Listener.FallbackHost != "" || program.Listener.FallbackPort != 0 {
			return program, fmt.Errorf("choose either a fallback listener or a manual fallback address")
		}
		host, port, err := resolve(id, program.Listener)
		if err != nil {
			return program, err
		}
		program.Listener.FallbackHost, program.Listener.FallbackPort = host, port
		program.Listener.FallbackListenerID = ""
	}
	for i := range program.Listener.Fallbacks {
		if id := program.Listener.Fallbacks[i].TargetListenerID; id != "" {
			if program.Listener.Fallbacks[i].Host != "" || program.Listener.Fallbacks[i].Port != 0 {
				return program, fmt.Errorf("fallbacks[%d]: choose either a target listener or a manual fallback address", i)
			}
			host, port, err := resolve(id, program.Listener)
			if err != nil {
				return program, fmt.Errorf("fallbacks[%d]: %w", i, err)
			}
			program.Listener.Fallbacks[i].Host, program.Listener.Fallbacks[i].Port = host, port
			program.Listener.Fallbacks[i].TargetListenerID = ""
		}
	}
	return program, nil
}

func hasServerBalancers(programs []domain.ServerProgram) bool {
	for _, program := range programs {
		if len(program.Balancers) != 0 {
			return true
		}
	}
	return false
}

func mergeOpenVPNDNS(target, source map[string]any, endpointTags map[string]string) (map[string]any, error) {
	if target == nil {
		copy := make(map[string]any, len(source))
		for key, value := range source {
			copy[key] = value
		}
		target = copy
	}
	targetServers, _ := target["servers"].([]any)
	sourceServers, _ := source["servers"].([]any)
	byTag := map[string]map[string]any{}
	for _, raw := range targetServers {
		if server, ok := raw.(map[string]any); ok {
			if tag, ok := server["tag"].(string); ok {
				byTag[tag] = server
			}
		}
	}
	for _, raw := range sourceServers {
		server, ok := raw.(map[string]any)
		if !ok || server["type"] != "openvpn" {
			continue
		}
		endpoint, ok := server["endpoint"].(string)
		nativeEndpoint, exists := endpointTags[endpoint]
		if !ok || !exists {
			return nil, fmt.Errorf("OpenVPN DNS server references missing endpoint %q", endpoint)
		}
		server["endpoint"] = nativeEndpoint
		tag, ok := server["tag"].(string)
		if !ok || tag == "" {
			return nil, fmt.Errorf("OpenVPN DNS server is missing its tag")
		}
		if prior, exists := byTag[tag]; exists {
			if !reflect.DeepEqual(prior, server) {
				return nil, fmt.Errorf("conflicting OpenVPN DNS server %q", tag)
			}
			continue
		}
		byTag[tag] = server
		targetServers = append(targetServers, server)
	}
	target["servers"] = targetServers
	sourceFinal, _ := source["final"].(string)
	targetFinal, _ := target["final"].(string)
	if strings.HasPrefix(sourceFinal, "rw-openvpn-dns-") {
		if strings.HasPrefix(targetFinal, "rw-openvpn-dns-") && targetFinal != sourceFinal {
			return nil, fmt.Errorf("multiple OpenVPN DNS endpoints are selected as the core default")
		}
		target["final"] = sourceFinal
	}
	return target, nil
}

func scopeSingBoxRuleSets(rule map[string]any, prefix string) {
	if sets, ok := rule["rule_set"].([]any); ok {
		for i, tag := range sets {
			sets[i] = prefix + tag.(string)
		}
	}
	if children, ok := rule["rules"].([]any); ok {
		for _, child := range children {
			scopeSingBoxRuleSets(child.(map[string]any), prefix)
		}
	}
}

// ListenerTLSArtifactPath returns the TLS path relative to a process package.
func ListenerTLSArtifactPath(listenerID, path string, sharedInstance bool) string {
	if sharedInstance {
		return "listeners/" + listenerID + "/" + path
	}
	return path
}

type listenerNetwork uint8

const (
	listenerTCP listenerNetwork = 1 << iota
	listenerUDP
)

type listenerBinding struct {
	id       string
	address  netip.Addr
	network  listenerNetwork
	ipv6Only bool
}

func (b listenerBinding) overlaps(other listenerBinding) bool {
	if b.network&other.network == 0 {
		return false
	}
	if b.address == other.address {
		return true
	}
	// An IPv6 wildcard may also claim IPv4 sockets on a dual-stack host.
	return b.wildcardCovers(other.address) || other.wildcardCovers(b.address)
}

func (b listenerBinding) wildcardCovers(address netip.Addr) bool {
	if !b.address.IsUnspecified() {
		return false
	}
	return b.address.Is6() && !b.ipv6Only || b.address.Is6() == address.Is6()
}

// Separate processes on the same host still share the socket namespace.
func validateCrossCoreBindings(programs []domain.ServerProgram) error {
	type hostPort struct {
		host string
		port int
	}
	bySocket := map[hostPort][]domain.ServerProgram{}
	for _, program := range programs {
		if IsManagedServerAdapter(program.Instance.AdapterID) && len(program.Principals) == 0 {
			continue
		}
		key := hostPort{host: program.Instance.HostID, port: program.Listener.Connection.Port}
		for _, prior := range bySocket[key] {
			if prior.Instance.ID != program.Instance.ID && ServerListenerBindingsOverlap(prior, program) {
				return fmt.Errorf("listeners %s and %s on different cores have overlapping bindings on host %s port %d",
					prior.Listener.ID, program.Listener.ID, key.host, key.port)
			}
		}
		bySocket[key] = append(bySocket[key], program)
	}
	return nil
}

// ServerListenerBindingsOverlap compares declared sockets on the same host.
func ServerListenerBindingsOverlap(a domain.ServerProgram, b domain.ServerProgram) bool {
	if a.Listener.Connection.Port != b.Listener.Connection.Port {
		return false
	}
	first, errA := netip.ParseAddr(a.Listener.Connection.Host)
	second, errB := netip.ParseAddr(b.Listener.Connection.Host)
	if errA != nil || errB != nil {
		return false
	}
	return (listenerBinding{address: first.Unmap(), ipv6Only: a.Listener.IPv6Only, network: listenerNetworks(a.Instance.AdapterID, a.Listener)}).
		overlaps(listenerBinding{address: second.Unmap(), ipv6Only: b.Listener.IPv6Only, network: listenerNetworks(b.Instance.AdapterID, b.Listener)})
}

func listenerNetworks(adapter string, endpoint domain.ManagedEndpoint) listenerNetwork {
	if endpoint.ShadowTLS != nil {
		return listenerTCP
	}
	connection := endpoint.Connection
	if connection.Transport != nil {
		switch connection.Transport.Type {
		case "quic", "mkcp":
			return listenerUDP
		case "xhttp":
			return listenerTCP | listenerUDP
		}
	}
	switch connection.Protocol {
	case "hysteria", "hysteria2", "tuic":
		return listenerUDP
	case "shadowsocks":
		return listenerTCP | listenerUDP
	case "socks", "mixed":
		if IsSingBoxServerAdapter(adapter) {
			return listenerTCP | listenerUDP
		}
	}
	return listenerTCP
}
