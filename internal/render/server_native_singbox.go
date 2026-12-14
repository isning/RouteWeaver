package render

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"routeweaver/internal/domain"
)

var singBoxNativeTopLevelSections = []string{
	"certificate",
	"certificate_providers",
	"dns",
	"endpoints",
	"experimental",
	"http_clients",
	"inbounds",
	"log",
	"network_namespaces",
	"ntp",
	"outbounds",
	"route",
	"services",
}

var singBoxAdditiveTopLevelArrays = []string{
	"certificate_providers",
	"endpoints",
	"http_clients",
	"inbounds",
	"network_namespaces",
	"outbounds",
	"services",
}

type singBoxTagCatalog struct {
	inbounds             map[string]bool
	outbounds            map[string]bool
	endpoints            map[string]bool
	outboundOrEndpoint   map[string]bool
	services             map[string]bool
	certificateProviders map[string]bool
	httpClients          map[string]bool
	networkNamespaces    map[string]bool
	dnsServers           map[string]bool
	ruleSets             map[string]bool
}

func serverNativeError(code, path, message string) error {
	return fmt.Errorf("SERVER_NATIVE_%s: %s: %s", code, path, message)
}

// validateServerSingBoxNativeCore validates CoreInstance.NativeOverride on core save
// before deployment listeners, connectors, and resources are attached.
func validateServerSingBoxNativeCore(instance domain.CoreInstance) error {
	o := instance.NativeOverride
	if o == nil {
		return nil
	}
	if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return serverNativeError("UNSUPPORTED", "/nativeOverride", "server native sing-box overrides require a supported managed sing-box core version")
	}
	if o.Redacted && o.Content == "" {
		return serverNativeError("REDACTED", "/nativeOverride/content", "reveal redacted native configuration before saving changes")
	}
	ruleMode, err := normalizeServerNativeEnvelope(o)
	if err != nil {
		return err
	}
	patch, err := decodeBoundedNative(o.Content, "json", "/nativeOverride/content", 256*1024, serverNativeError)
	if err != nil {
		return err
	}
	if err := validateSingBoxServerPatchScope(patch, false); err != nil {
		return err
	}
	base := minimalServerSingBoxBase(instance)
	if err := composeSingBoxServerPatch(base, patch, ruleMode); err != nil {
		return err
	}
	merged, err := mergeSingBoxObjects(base, patch, "/nativeOverride/content", serverNativeError)
	if err != nil {
		return err
	}
	if err := validateSingBoxSelfReferencesAndCycles(merged, false, serverNativeError); err != nil {
		return err
	}
	return validateSingBoxNativeSchemaForServer(merged, instance.Version)
}

func applyServerSingBoxNative(config map[string]any, programs []domain.ServerProgram) error {
	if len(programs) == 0 {
		return nil
	}
	instance := programs[0].Instance
	o := instance.NativeOverride
	if o == nil {
		return nil
	}
	if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return serverNativeError("UNSUPPORTED", "/nativeOverride", "server native sing-box overrides require a supported managed sing-box core version")
	}
	if o.Redacted && o.Content == "" {
		return serverNativeError("REDACTED", "/nativeOverride/content", "cannot render redacted native configuration without full stored content")
	}
	ruleMode, err := normalizeServerNativeEnvelope(o)
	if err != nil {
		return err
	}
	patch, err := decodeBoundedNative(o.Content, "json", "/nativeOverride/content", 256*1024, serverNativeError)
	if err != nil {
		return err
	}
	hasBalancers := hasServerBalancers(programs)
	if err := validateSingBoxServerPatchScope(patch, hasBalancers); err != nil {
		return err
	}
	if err := composeSingBoxServerPatch(config, patch, ruleMode); err != nil {
		return err
	}
	merged, err := mergeSingBoxObjects(config, patch, "/nativeOverride/content", serverNativeError)
	if err != nil {
		return err
	}
	catalog := collectSingBoxCatalog(merged)
	if err := validateSingBoxFullTreeReferences(merged, "", catalog, true, serverNativeError); err != nil {
		return err
	}
	if err := validateSingBoxSelfReferencesAndCycles(merged, true, serverNativeError); err != nil {
		return err
	}
	if err := validateSingBoxNativeSchemaForServer(merged, instance.Version); err != nil {
		return err
	}
	for key := range config {
		delete(config, key)
	}
	for key, value := range merged {
		config[key] = value
	}
	return nil
}

func normalizeServerNativeEnvelope(o *domain.NativeServerOverride) (string, error) {
	if o.SchemaVersion != "1" {
		return "", serverNativeError("ENVELOPE", "/nativeOverride/schemaVersion", "unsupported server native schema version")
	}
	ruleMode := o.RuleMode
	if ruleMode == "" {
		ruleMode = "prepend"
	}
	if ruleMode != "prepend" && ruleMode != "append" && ruleMode != "replace" {
		return "", serverNativeError("RULE_MODE", "/nativeOverride/ruleMode", "select prepend, append or replace")
	}
	return ruleMode, nil
}

func validateSingBoxNativeSchemaForServer(final map[string]any, version string) error {
	if err := validateSingBoxNativeVersion(final, version); err != nil {
		msg := strings.TrimPrefix(err.Error(), "NATIVE_")
		return fmt.Errorf("SERVER_NATIVE_%s", msg)
	}
	return nil
}

func minimalServerSingBoxBase(instance domain.CoreInstance) map[string]any {
	dnsServers := []any{map[string]any{"type": "local", "tag": "rw-system-dns"}}
	if len(instance.DNSHosts) > 0 {
		dnsServers = append(dnsServers, map[string]any{"type": "hosts", "tag": "rw-host-overrides", "predefined": map[string]any{}})
	}
	return map[string]any{
		"log":       map[string]any{"level": "warn"},
		"inbounds":  []any{},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
		"dns":       map[string]any{"servers": dnsServers, "final": "rw-system-dns"},
		"route":     map[string]any{"final": "rw-direct", "rules": []any{}, "default_domain_resolver": "rw-system-dns"},
	}
}

func validateSingBoxServerPatchScope(patch map[string]any, hasBalancers bool) error {
	for key := range patch {
		if !has(singBoxNativeTopLevelSections, key) {
			return serverNativeError("PROTECTED_FIELD", "/"+safeField(key), "unknown or protected top-level sing-box field")
		}
	}
	if _, exists := patch["inbounds"]; exists {
		return serverNativeError("PROTECTED_FIELD", "/inbounds", "managed sing-box listeners must be declared as RouteWeaver endpoints so all traffic passes admission")
	}
	if _, exists := patch["services"]; exists {
		return serverNativeError("PROTECTED_FIELD", "/services", "managed sing-box services cannot be declared in server native overrides so all traffic passes admission")
	}
	if rawEndpoints, exists := patch["endpoints"]; exists {
		endpoints, ok := rawEndpoints.([]any)
		if !ok {
			return serverNativeError("SCHEMA", "/endpoints", "endpoints must be a JSON array")
		}
		for i, item := range endpoints {
			if err := validateManagedSingBoxEndpointSafety(item, fmt.Sprintf("/endpoints/%d", i)); err != nil {
				return err
			}
		}
	}
	_ = hasBalancers
	if experimental, ok := patch["experimental"].(map[string]any); ok {
		if experimental["v2ray_api"] != nil {
			return serverNativeError("PROTECTED_FIELD", "/experimental/v2ray_api", "v2ray_api is reserved for RouteWeaver runtime enforcement and user statistics")
		}
		if experimental["clash_api"] != nil {
			return serverNativeError("PROTECTED_FIELD", "/experimental/clash_api", "clash_api is reserved for RouteWeaver core statistics and health groups")
		}
	}
	if rawOutbounds, ok := patch["outbounds"].([]any); ok {
		for i, item := range rawOutbounds {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if typ, _ := obj["type"].(string); typ == "direct" {
				if addr, ok := obj["override_address"].(string); ok && addr != "" {
					return serverNativeError("PROTECTED_FIELD", fmt.Sprintf("/outbounds/%d/override_address", i), "managed sing-box disallows direct outbound override_address")
				}
				if port, exists := obj["override_port"]; exists {
					if n, ok := jsonNumberInt(port); !ok || n != 0 {
						return serverNativeError("PROTECTED_FIELD", fmt.Sprintf("/outbounds/%d/override_port", i), "managed sing-box disallows direct outbound override_port")
					}
				}
			}
		}
	}
	if err := walkSingBoxSafetyTree(patch, "", true, true, serverNativeError); err != nil {
		return err
	}
	if route, ok := patch["route"].(map[string]any); ok {
		if rules, ok := route["rules"].([]any); ok {
			for i, item := range rules {
				if err := validateManagedSingBoxRuleSafety(item, fmt.Sprintf("/route/rules/%d", i)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateManagedSingBoxEndpointSafety(item any, path string) error {
	obj, ok := item.(map[string]any)
	if !ok {
		return serverNativeError("SCHEMA", path, "endpoint entry must be an object")
	}
	epType, _ := obj["type"].(string)
	switch epType {
	case "wireguard", "openvpn-client", "openconnect":
	default:
		return serverNativeError("PROTECTED_FIELD", path+"/type", "server native overrides only allow outbound-only endpoints without inbound listening")
	}
	if listen, ok := obj["listen"].(string); ok && listen != "" {
		return serverNativeError("PROTECTED_FIELD", path+"/listen", "server native override endpoints cannot bind inbound listeners")
	}
	if port, ok := obj["listen_port"]; ok {
		if n, ok := jsonNumberInt(port); !ok || n != 0 {
			return serverNativeError("PROTECTED_FIELD", path+"/listen_port", "server native override endpoints cannot bind inbound listen_port")
		}
	}
	if sys, ok := obj["system"].(bool); ok && sys {
		return serverNativeError("PROTECTED_FIELD", path+"/system", "server native override endpoints cannot create system interfaces")
	}
	if sysIf, ok := obj["system_interface"].(bool); ok && sysIf {
		return serverNativeError("PROTECTED_FIELD", path+"/system_interface", "server native override endpoints cannot create system interfaces")
	}
	if advExit, ok := obj["advertise_exit_node"].(bool); ok && advExit {
		return serverNativeError("PROTECTED_FIELD", path+"/advertise_exit_node", "server native override endpoints cannot advertise exit nodes")
	}
	if routes, ok := obj["advertise_routes"].([]any); ok && len(routes) > 0 {
		return serverNativeError("PROTECTED_FIELD", path+"/advertise_routes", "server native override endpoints cannot advertise routes")
	}
	if relayPort, ok := obj["relay_server_port"]; ok {
		if n, ok := jsonNumberInt(relayPort); !ok || n != 0 {
			return serverNativeError("PROTECTED_FIELD", path+"/relay_server_port", "server native override endpoints cannot bind relay_server_port")
		}
	}
	return nil
}

func jsonNumberInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case json.Number:
		parsed, err := n.Int64()
		return parsed, err == nil
	case int:
		return int64(n), true
	case int64:
		return n, true
	default:
		return 0, false
	}
}

func validateManagedSingBoxRuleSafety(rule any, path string) error {
	obj, ok := rule.(map[string]any)
	if !ok {
		return nil
	}
	if action, _ := obj["action"].(string); action == "resolve" {
		return serverNativeError("PROTECTED_FIELD", path+"/action", "managed sing-box disallows post-admission resolve rules")
	}
	if override, _ := obj["override_destination"].(bool); override {
		return serverNativeError("PROTECTED_FIELD", path+"/override_destination", "managed sing-box cannot override pinned destination addresses during sniffing")
	}
	if addr, ok := obj["override_address"].(string); ok && addr != "" {
		return serverNativeError("PROTECTED_FIELD", path+"/override_address", "managed sing-box disallows post-admission override_address rules")
	}
	if port, exists := obj["override_port"]; exists {
		if n, ok := jsonNumberInt(port); !ok || n != 0 {
			return serverNativeError("PROTECTED_FIELD", path+"/override_port", "managed sing-box disallows post-admission override_port rules")
		}
	}
	if nested, ok := obj["rules"].([]any); ok {
		for i, child := range nested {
			if err := validateManagedSingBoxRuleSafety(child, fmt.Sprintf("%s/rules/%d", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func isSingBoxForbiddenHostPath(path, key, objType string) bool {
	if key != "tcp_multi_path" && (strings.HasSuffix(key, "_path") || strings.HasSuffix(key, "_directory") || strings.HasSuffix(key, "_file")) {
		return true
	}
	next := path + "/" + safeField(key)
	switch next {
	case "/log/output", "/experimental/cache_file/path", "/route/dhcp_lease_files":
		return true
	}
	if key == "path" {
		if strings.HasPrefix(path, "/network_namespaces/") {
			return true
		}
		if objType == "local" && strings.HasPrefix(path, "/route/rule_set/") {
			return true
		}
		if objType == "hosts" && strings.HasPrefix(path, "/dns/servers/") {
			return true
		}
	}
	return false
}

func walkSingBoxSafetyTree(tree any, path string, forbidMPTCP, forbidHostPaths bool, errFn func(code, path, msg string) error) error {
	return walkSingBoxSafetyNode(tree, path, forbidMPTCP, forbidHostPaths, false, errFn)
}

func walkSingBoxSafetyNode(tree any, path string, forbidMPTCP, forbidHostPaths, inTLS bool, errFn func(code, path, msg string) error) error {
	switch v := tree.(type) {
	case nil:
		return errFn("DELETE_CONFLICT", path, "null deletion is not supported; omit the field instead")
	case map[string]any:
		objType, _ := v["type"].(string)
		for key, value := range v {
			next := path + "/" + safeField(key)
			if forbidMPTCP && key == "tcp_multi_path" {
				if enabled, ok := value.(bool); ok && enabled {
					return errFn("PROTECTED_FIELD", next, "tcp_multi_path is unsupported")
				}
			}
			if forbidHostPaths && isSingBoxForbiddenHostPath(path, key, objType) {
				return errFn("PROTECTED_FIELD", next, "node-local file and executable paths are unsupported in server native overrides")
			}
			if inTLS && key == "insecure" {
				if enabled, ok := value.(bool); ok && enabled {
					return errFn("PROTECTED_FIELD", next, "insecure TLS is unsupported")
				}
			}
			if key == "allow_insecure_crypto" {
				if enabled, ok := value.(bool); ok && enabled {
					return errFn("PROTECTED_FIELD", next, "allow_insecure_crypto is unsupported")
				}
			}
			if err := walkSingBoxSafetyNode(value, next, forbidMPTCP, forbidHostPaths, key == "tls", errFn); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range v {
			if err := walkSingBoxSafetyNode(item, path+"/"+strconv.Itoa(i), forbidMPTCP, forbidHostPaths, false, errFn); err != nil {
				return err
			}
		}
	}
	return nil
}

func composeSingBoxServerPatch(base, patch map[string]any, ruleMode string) error {
	catalog := collectSingBoxCatalog(base)
	for _, key := range singBoxAdditiveTopLevelArrays {
		extraOccupied := map[string]bool{}
		if key == "outbounds" || key == "endpoints" {
			for tag := range catalog.outboundOrEndpoint {
				extraOccupied[tag] = true
			}
		}
		if err := composeSingBoxTaggedArray(base, patch, key, key, extraOccupied, key == "inbounds" || key == "services", serverNativeError); err != nil {
			return err
		}
		if key == "outbounds" || key == "endpoints" {
			catalog = collectSingBoxCatalog(base)
		}
	}
	if err := composeSingBoxDNSBase(base, patch, serverNativeError); err != nil {
		return err
	}
	return composeSingBoxRouteSection(base, patch, ruleMode, true, serverNativeError)
}

func composeSingBoxTaggedArray(base, patch map[string]any, patchKey, baseKey string, extraOccupied map[string]bool, forbid bool, errFn func(code, path, msg string) error) error {
	raw, exists := patch[patchKey]
	if !exists {
		return nil
	}
	if forbid {
		return errFn("PROTECTED_FIELD", "/"+patchKey, "section cannot be extended here")
	}
	items, ok := raw.([]any)
	if !ok {
		return errFn("SCHEMA", "/"+patchKey, "expected an array of objects")
	}
	occupied := map[string]bool{}
	for tag := range extraOccupied {
		occupied[tag] = true
	}
	existing, _ := base[baseKey].([]any)
	for _, item := range existing {
		if m, ok := item.(map[string]any); ok {
			if tag, ok := m["tag"].(string); ok && tag != "" {
				occupied[tag] = true
			}
		}
	}
	for i, item := range items {
		path := fmt.Sprintf("/%s/%d", patchKey, i)
		obj, ok := item.(map[string]any)
		if !ok {
			return errFn("SCHEMA", path, "expected an object")
		}
		tag, ok := obj["tag"].(string)
		if !ok || strings.TrimSpace(tag) == "" || len(tag) > 200 || strings.ContainsAny(tag, "\r\n,") {
			return errFn("IDENTITY_CONFLICT", path+"/tag", "entry requires a nonempty unique tag without commas or newlines")
		}
		if occupied[tag] {
			return errFn("IDENTITY_CONFLICT", path+"/tag", "native tag collides with a generated or existing entry")
		}
		occupied[tag] = true
	}
	base[baseKey] = append(append([]any{}, existing...), items...)
	delete(patch, patchKey)
	return nil
}

func composeSingBoxDNSBase(base, patch map[string]any, errFn func(code, path, msg string) error) error {
	rawPatchDNS, exists := patch["dns"]
	if !exists {
		return nil
	}
	patchDNS, ok := rawPatchDNS.(map[string]any)
	if !ok {
		return errFn("SCHEMA", "/dns", "expected dns object")
	}
	baseDNS, _ := base["dns"].(map[string]any)
	if baseDNS == nil {
		baseDNS = map[string]any{}
		base["dns"] = baseDNS
	}
	if err := composeSingBoxTaggedArray(baseDNS, patchDNS, "servers", "servers", nil, false, func(code, p, msg string) error {
		return errFn(code, "/dns"+p, msg)
	}); err != nil {
		return err
	}
	if rawRules, exists := patchDNS["rules"]; exists {
		rules, ok := rawRules.([]any)
		if !ok {
			return errFn("SCHEMA", "/dns/rules", "expected DNS rule array")
		}
		generated, _ := baseDNS["rules"].([]any)
		baseDNS["rules"] = append(append([]any{}, rules...), generated...)
		delete(patchDNS, "rules")
	}
	return nil
}

func composeSingBoxRouteSection(base, patch map[string]any, ruleMode string, server bool, errFn func(code, path, msg string) error) error {
	rawPatchRoute, exists := patch["route"]
	if !exists {
		return nil
	}
	patchRoute, ok := rawPatchRoute.(map[string]any)
	if !ok {
		return errFn("SCHEMA", "/route", "expected route object")
	}
	baseRoute, _ := base["route"].(map[string]any)
	if baseRoute == nil {
		baseRoute = map[string]any{}
		base["route"] = baseRoute
	}
	if err := composeSingBoxTaggedArray(baseRoute, patchRoute, "rule_set", "rule_set", nil, false, func(code, p, msg string) error {
		return errFn(code, "/route"+p, msg)
	}); err != nil {
		return err
	}
	if rawRules, exists := patchRoute["rules"]; exists {
		rules, ok := rawRules.([]any)
		if !ok {
			return errFn("SCHEMA", "/route/rules", "expected rule array")
		}
		generated, _ := baseRoute["rules"].([]any)
		var combined []any
		if server {
			combined = combineServerSingBoxRules(generated, rules, ruleMode)
		} else {
			combined = combineClientSingBoxRules(generated, rules, ruleMode)
		}
		baseRoute["rules"] = combined
		delete(patchRoute, "rules")
	}
	return nil
}

func combineClientSingBoxRules(generated, userRules []any, ruleMode string) []any {
	var before, after []any
	if len(generated) > 0 {
		if first, ok := generated[0].(map[string]any); ok && first["action"] == "sniff" {
			before = append(before, generated[0])
			generated = generated[1:]
		}
	}
	if len(generated) > 0 {
		if last, ok := generated[len(generated)-1].(map[string]any); ok && len(last) == 1 && last["action"] == "reject" {
			after = append(after, generated[len(generated)-1])
			generated = generated[:len(generated)-1]
		}
	}
	out := append([]any{}, before...)
	switch ruleMode {
	case "prepend":
		out = append(out, userRules...)
		out = append(out, generated...)
	case "append":
		out = append(out, generated...)
		out = append(out, userRules...)
	case "replace":
		out = append(out, userRules...)
	}
	return append(out, after...)
}

func singBoxRuleHasAuthUser(item any) bool {
	m, ok := item.(map[string]any)
	if !ok {
		return false
	}
	if m["auth_user"] != nil {
		return true
	}
	switch nested := m["rules"].(type) {
	case []any:
		for _, child := range nested {
			if singBoxRuleHasAuthUser(child) {
				return true
			}
		}
	case []map[string]any:
		for _, child := range nested {
			if singBoxRuleHasAuthUser(child) {
				return true
			}
		}
	}
	return false
}

func isSingBoxCatchAllPrincipalRule(item any) bool {
	m, ok := item.(map[string]any)
	if !ok || m["action"] == "reject" || m["type"] == "logical" {
		return false
	}
	hasUser := false
	switch u := m["auth_user"].(type) {
	case []string:
		hasUser = len(u) > 0
	case []any:
		hasUser = len(u) > 0
	}
	if !hasUser {
		return false
	}
	for key := range m {
		switch key {
		case "inbound", "auth_user", "action", "outbound":
		default:
			return false
		}
	}
	return true
}

func combineServerSingBoxRules(generated, userRules []any, ruleMode string) []any {
	var head, body, tail, mandatoryGuards, principalCatchAll []any
	work := append([]any{}, generated...)
	if len(work) > 0 {
		if last, ok := work[len(work)-1].(map[string]any); ok && len(last) == 1 && last["action"] == "reject" {
			tail = append(tail, work[len(work)-1])
			work = work[:len(work)-1]
		}
	}
	for _, item := range work {
		if m, ok := item.(map[string]any); ok && m["action"] == "sniff" {
			head = append(head, item)
			continue
		}
		if singBoxRuleHasAuthUser(item) {
			if isSingBoxCatchAllPrincipalRule(item) {
				principalCatchAll = append(principalCatchAll, item)
			} else {
				mandatoryGuards = append(mandatoryGuards, item)
			}
			continue
		}
		body = append(body, item)
	}
	out := append([]any{}, head...)
	out = append(out, mandatoryGuards...)
	switch ruleMode {
	case "prepend":
		out = append(out, userRules...)
		out = append(out, principalCatchAll...)
		out = append(out, body...)
	case "append":
		out = append(out, principalCatchAll...)
		out = append(out, body...)
		out = append(out, userRules...)
	case "replace":
		out = append(out, principalCatchAll...)
		out = append(out, userRules...)
	}
	return append(out, tail...)
}

func mergeSingBoxObjects(base, patch map[string]any, errPath string, errFn func(code, path, msg string) error) (map[string]any, error) {
	original, err := json.Marshal(base)
	if err != nil {
		return nil, errFn("MERGE", errPath, "invalid base configuration")
	}
	patchBytes, err := json.Marshal(patch)
	if err != nil {
		return nil, errFn("MERGE", errPath, "invalid patch configuration")
	}
	mergedBytes, err := jsonpatch.MergePatch(original, patchBytes)
	if err != nil {
		return nil, errFn("MERGE", errPath, "invalid object merge")
	}
	var merged map[string]any
	if json.Unmarshal(mergedBytes, &merged) != nil || merged == nil {
		return nil, errFn("MERGE", errPath, "invalid merged configuration")
	}
	return merged, nil
}

func collectSingBoxCatalog(doc map[string]any) singBoxTagCatalog {
	cat := singBoxTagCatalog{
		inbounds:             map[string]bool{},
		outbounds:            map[string]bool{},
		endpoints:            map[string]bool{},
		outboundOrEndpoint:   map[string]bool{},
		services:             map[string]bool{},
		certificateProviders: map[string]bool{},
		httpClients:          map[string]bool{},
		networkNamespaces:    map[string]bool{},
		dnsServers:           map[string]bool{},
		ruleSets:             map[string]bool{},
	}
	collectTags := func(arr any, into ...map[string]bool) {
		items, _ := arr.([]any)
		for _, item := range items {
			m, _ := item.(map[string]any)
			tag, _ := m["tag"].(string)
			if tag == "" {
				continue
			}
			for _, dst := range into {
				dst[tag] = true
			}
		}
	}
	collectTags(doc["inbounds"], cat.inbounds)
	collectTags(doc["outbounds"], cat.outbounds, cat.outboundOrEndpoint)
	collectTags(doc["endpoints"], cat.endpoints, cat.outboundOrEndpoint)
	collectTags(doc["services"], cat.services)
	collectTags(doc["certificate_providers"], cat.certificateProviders)
	collectTags(doc["http_clients"], cat.httpClients)
	collectTags(doc["network_namespaces"], cat.networkNamespaces)
	if dns, ok := doc["dns"].(map[string]any); ok {
		collectTags(dns["servers"], cat.dnsServers)
	}
	if route, ok := doc["route"].(map[string]any); ok {
		collectTags(route["rule_set"], cat.ruleSets)
	}
	return cat
}

func validateSingBoxFullTreeReferences(value any, path string, tags singBoxTagCatalog, checkDeployedRefs bool, errFn func(code, path, msg string) error) error {
	switch v := value.(type) {
	case map[string]any:
		isTopInbound := strings.HasPrefix(path, "/inbounds/") && strings.Count(path, "/") == 2
		isRoute := path == "/route"
		isDNS := path == "/dns"
		isDNSRule := strings.HasPrefix(path, "/dns/rules/")
		for key, child := range v {
			next := path + "/" + safeField(key)
			switch key {
			case "outbound":
				if s, ok := child.(string); !ok || !tags.outboundOrEndpoint[s] {
					return errFn("REFERENCE", next, "outbound must reference an outbound or endpoint in this configuration")
				}
			case "detour":
				if isTopInbound {
					if s, ok := child.(string); !ok || !tags.inbounds[s] {
						return errFn("REFERENCE", next, "inbound detour must reference an inbound in this configuration")
					}
				} else if s, ok := child.(string); !ok || !tags.outboundOrEndpoint[s] {
					return errFn("REFERENCE", next, "detour must reference an outbound or endpoint in this configuration")
				}
			case "endpoint":
				if s, ok := child.(string); !ok || !tags.endpoints[s] {
					return errFn("REFERENCE", next, "endpoint reference must name a configured endpoint")
				}
			case "service":
				if s, ok := child.(string); ok && !tags.services[s] {
					return errFn("REFERENCE", next, "service reference must name a configured service")
				}
			case "netns":
				if s, ok := child.(string); !ok || !tags.networkNamespaces[s] {
					return errFn("REFERENCE", next, "network namespace must reference a configured netns")
				}
			case "certificate_provider":
				if s, ok := child.(string); ok && !tags.certificateProviders[s] {
					return errFn("REFERENCE", next, "certificate provider must reference a configured certificate_provider")
				}
			case "http_client":
				if s, ok := child.(string); ok && !tags.httpClients[s] {
					return errFn("REFERENCE", next, "http_client must reference a configured http_client")
				}
			case "domain_resolver", "default_domain_resolver":
				if err := checkSingBoxDNSRef(child, next, tags.dnsServers, errFn); err != nil {
					return err
				}
			case "final":
				if isDNS {
					if err := checkSingBoxDNSRef(child, next, tags.dnsServers, errFn); err != nil {
						return err
					}
				} else if isRoute {
					if s, ok := child.(string); !ok || !tags.outboundOrEndpoint[s] {
						return errFn("REFERENCE", next, "route.final must reference an outbound or endpoint in this configuration")
					}
				}
			case "server":
				if isDNSRule {
					if err := checkSingBoxDNSRef(child, next, tags.dnsServers, errFn); err != nil {
						return err
					}
				}
			case "inbound":
				if checkDeployedRefs {
					refs, ok := child.([]any)
					if !ok {
						refs = []any{child}
					}
					for _, ref := range refs {
						s, ok := ref.(string)
						if !ok || (!tags.inbounds[s] && !tags.endpoints[s]) {
							return errFn("REFERENCE", next, "inbound must name a listener or endpoint in this configuration")
						}
					}
				}
			case "rule_set":
				if checkDeployedRefs {
					refs, ok := child.([]any)
					if !ok {
						refs = []any{child}
					}
					for _, ref := range refs {
						s, ok := ref.(string)
						if !ok || !tags.ruleSets[s] {
							return errFn("REFERENCE", next, "rule_set must reference a configured rule set")
						}
					}
				}
			}
			if err := validateSingBoxFullTreeReferences(child, next, tags, checkDeployedRefs, errFn); err != nil {
				return err
			}
		}
	case []any:
		for i, child := range v {
			if err := validateSingBoxFullTreeReferences(child, path+"/"+strconv.Itoa(i), tags, checkDeployedRefs, errFn); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkSingBoxDNSRef(value any, path string, dnsServers map[string]bool, errFn func(code, path, msg string) error) error {
	if object, ok := value.(map[string]any); ok {
		value = object["server"]
	}
	tag, ok := value.(string)
	if !ok || !dnsServers[tag] {
		return errFn("REFERENCE", path, "DNS resolver must name a configured DNS server")
	}
	return nil
}

func validateSingBoxSelfReferencesAndCycles(doc map[string]any, checkMemberPresence bool, errFn func(code, path, msg string) error) error {
	catalog := collectSingBoxCatalog(doc)
	if outbounds, ok := doc["outbounds"].([]any); ok {
		groupEdges := map[string][]string{}
		for i, item := range outbounds {
			obj, _ := item.(map[string]any)
			tag, _ := obj["tag"].(string)
			kind, _ := obj["type"].(string)
			if kind == "selector" || kind == "urltest" {
				membersRaw, ok := obj["outbounds"].([]any)
				if !ok || len(membersRaw) == 0 {
					return errFn("GROUP_MEMBERS", fmt.Sprintf("/outbounds/%d/outbounds", i), "policy group must list explicit members")
				}
				for _, m := range membersRaw {
					s, ok := m.(string)
					if !ok || (checkMemberPresence && !catalog.outboundOrEndpoint[s]) {
						return errFn("REFERENCE", fmt.Sprintf("/outbounds/%d/outbounds", i), "policy group member is not an outbound or endpoint in this configuration")
					}
					groupEdges[tag] = append(groupEdges[tag], s)
				}
				if def, ok := obj["default"].(string); ok && def != "" && !has(groupEdges[tag], def) {
					return errFn("REFERENCE", fmt.Sprintf("/outbounds/%d/default", i), "default must name a member of this group")
				}
			}
		}
		if nativeReferenceCycle(groupEdges) {
			return errFn("GROUP_CYCLE", "/outbounds", "policy groups form a reference cycle")
		}
	}
	if dns, ok := doc["dns"].(map[string]any); ok {
		deps := map[string][]string{}
		if servers, ok := dns["servers"].([]any); ok {
			for _, item := range servers {
				server, _ := item.(map[string]any)
				tag, _ := server["tag"].(string)
				resolver := server["domain_resolver"]
				if object, ok := resolver.(map[string]any); ok {
					resolver = object["server"]
				}
				if ref, ok := resolver.(string); ok {
					deps[tag] = append(deps[tag], ref)
				}
			}
		}
		if nativeReferenceCycle(deps) {
			return errFn("DNS_CYCLE", "/dns/servers", "DNS resolver dependencies form a cycle")
		}
	}
	return nil
}
