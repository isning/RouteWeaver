package managedsingbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"

	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"

	"routeweaver/internal/entrypolicy"
)

const (
	Version        = entrypolicy.TerminalManagedSingBoxRuntime
	AdapterID      = entrypolicy.TerminalManagedSingBoxAdapter
	CoreVersion    = "1.14.4"
	maxConfigBytes = 8 << 20
	maxJSONDepth   = 128
)

var (
	identifier   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	shadowtlsTag = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)
)

// allowedMultiPrincipalInbounds lists every sing-box protocol that carries an
// authenticated per-principal metadata.User identity directly over a physical
// peer socket or transport without proxy-header IP rewriting.
var allowedMultiPrincipalInbounds = map[string]bool{
	"vless":       true,
	"vmess":       true,
	"trojan":      true,
	"shadowsocks": true,
	"hysteria":    true,
	"hysteria2":   true,
	"anytls":      true,
	"tuic":        true,
	"socks":       true,
	"http":        true,
	"mixed":       true,
	"snell":       true,
}

func usernameFieldForInbound(inboundType string) string {
	switch inboundType {
	case "socks", "http", "mixed":
		return "username"
	default:
		return "name"
	}
}

type parsedConfig struct {
	bindings             map[string]entrypolicy.Binding
	detours              map[string]string // shadowtls inbound tag -> target authenticated inbound tag
	httpHeaderTransports map[string]bool   // inbound tags using ws/httpupgrade where metadata.Source trusts X-Forwarded-For
	routeOutbounds       map[string]string // entryId + "\x00" + routeId -> unique outbound tag
	routeConflicts       map[string]bool
	defaultPolicy        entrypolicy.DestinationPolicy
	entryPolicies        map[string]entrypolicy.DestinationPolicy
	dns                  entrypolicy.DestinationDNS
}

func DecodeDescriptor(r io.Reader) (entrypolicy.Descriptor, error) {
	var d entrypolicy.Descriptor
	b, err := io.ReadAll(io.LimitReader(r, maxConfigBytes+1))
	if err != nil {
		return d, err
	}
	if len(b) > maxConfigBytes {
		return d, errors.New("policy exceeds input bound")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&d); err != nil {
		return d, errors.New("invalid entry policy JSON")
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return d, errors.New("trailing entry policy JSON")
	}
	return d, nil
}

// Validate checks a native sing-box JSON document against entry-policy.json fail-closed.
func Validate(raw []byte, d entrypolicy.Descriptor) error {
	if _, err := parseAndValidate(raw, d); err != nil {
		return err
	}
	sbOptions, err := sjson.UnmarshalExtendedContext[option.Options](include.Context(context.Background()), raw)
	if err != nil {
		return fmt.Errorf("decode sing-box config: %w", err)
	}
	return validateCompiledOptions(sbOptions)
}

func parseAndValidate(raw []byte, d entrypolicy.Descriptor) (*parsedConfig, error) {
	if len(raw) == 0 || len(raw) > maxConfigBytes {
		return nil, errors.New("config empty or exceeds bound")
	}
	if d.SchemaVersion != entrypolicy.SchemaVersion || d.AdapterID != AdapterID || d.RuntimeVersion != Version || d.CoreVersion != CoreVersion {
		return nil, errors.New("entry policy runtime metadata mismatch")
	}
	if err := entrypolicy.ValidateTerminalCapacity(d.Bindings); err != nil {
		return nil, err
	}
	if _, err := compileDestinationPolicy(d.DestinationPolicy); err != nil {
		return nil, err
	}
	for entryID, ep := range d.EntryDestinationPolicies {
		if !identifier.MatchString(entryID) {
			return nil, errors.New("invalid entry destination policy identity")
		}
		if _, err := compileDestinationPolicy(ep); err != nil {
			return nil, err
		}
	}
	if err := d.DestinationDNS.Validate(); err != nil {
		return nil, err
	}

	if err := validateNoDuplicateOrCaseVariantJSONKeys(raw); err != nil {
		return nil, err
	}

	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("invalid sing-box JSON: %w", err)
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return nil, errors.New("trailing sing-box JSON content")
	}
	if doc == nil {
		return nil, errors.New("empty sing-box JSON object")
	}
	doc = normalizeJSONValue(doc).(map[string]any)

	if err := validateNativeSafety(doc); err != nil {
		return nil, err
	}

	authUsers, detours, httpHeaderTransports, err := validateInbounds(doc)
	if err != nil {
		return nil, err
	}

	bindings := make(map[string]entrypolicy.Binding, len(d.Bindings))
	seenUsers := make(map[string]bool, len(d.Bindings))
	for _, b := range d.Bindings {
		if b.SubjectID == "" || b.AccountID == "" || b.RouteID == "" || b.EntryID == "" || b.InboundTag == "" || b.CredentialVersion == "" || b.PolicyRevision == "" || b.CycleID == "" {
			return nil, errors.New("incomplete principal binding")
		}
		if !identifier.MatchString(b.SubjectID) || !identifier.MatchString(b.AccountID) || !identifier.MatchString(b.RouteID) || !identifier.MatchString(b.EntryID) || !identifier.MatchString(b.InboundTag) || !identifier.MatchString(b.CredentialVersion) || !identifier.MatchString(b.PolicyRevision) || !identifier.MatchString(b.CycleID) {
			return nil, errors.New("invalid binding identifier")
		}
		key := b.InboundTag + "\x00" + b.SubjectID
		if _, dup := bindings[key]; dup {
			return nil, errors.New("duplicate binding")
		}
		inboundUsers, ok := authUsers[b.InboundTag]
		if !ok || !inboundUsers[b.SubjectID] {
			return nil, fmt.Errorf("binding %s/%s not present in sing-box inbound users", b.InboundTag, b.SubjectID)
		}
		bindings[key] = b
		seenUsers[key] = true
	}
	for inboundTag, users := range authUsers {
		for user := range users {
			if !seenUsers[inboundTag+"\x00"+user] {
				return nil, fmt.Errorf("sing-box inbound %s user %s missing from entry policy bindings", inboundTag, user)
			}
		}
	}

	routeOutbounds, routeConflicts, err := validateRouteRules(doc, bindings)
	if err != nil {
		return nil, err
	}

	return &parsedConfig{
		bindings:             bindings,
		detours:              detours,
		httpHeaderTransports: httpHeaderTransports,
		routeOutbounds:       routeOutbounds,
		routeConflicts:       routeConflicts,
		defaultPolicy:        d.DestinationPolicy,
		entryPolicies:        d.EntryDestinationPolicies,
		dns:                  d.DestinationDNS,
	}, nil
}

func validateNativeSafety(doc map[string]any) error {
	if services, exists := doc["services"]; exists && services != nil {
		switch s := services.(type) {
		case []any:
			if len(s) > 0 {
				return errors.New("managed sing-box forbids top-level services")
			}
		default:
			return errors.New("managed sing-box forbids top-level services")
		}
	}
	if logObj, ok := doc["log"].(map[string]any); ok {
		if out, _ := logObj["output"].(string); out != "" {
			return errors.New("managed sing-box forbids log.output")
		}
	}
	if exp, ok := doc["experimental"].(map[string]any); ok {
		if exp["v2ray_api"] != nil {
			return errors.New("managed sing-box forbids experimental.v2ray_api")
		}
		if exp["clash_api"] != nil {
			return errors.New("managed sing-box forbids experimental.clash_api")
		}
		if cf, ok := exp["cache_file"].(map[string]any); ok {
			if path, _ := cf["path"].(string); path != "" {
				return errors.New("managed sing-box forbids experimental.cache_file.path")
			}
		}
	}
	if err := forbidTreeMPTCP(doc); err != nil {
		return err
	}
	if outbounds, ok := doc["outbounds"].([]any); ok {
		for i, item := range outbounds {
			obj, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("outbound[%d] must be an object", i)
			}
			if kind, _ := obj["type"].(string); kind == "direct" {
				if addr, _ := obj["override_address"].(string); addr != "" {
					return errors.New("managed sing-box forbids direct override_address")
				}
				if obj["override_port"] != nil {
					if num, ok := obj["override_port"].(json.Number); !ok || num.String() != "0" {
						return errors.New("managed sing-box forbids direct override_port")
					}
				}
			}
		}
	}
	return nil
}

func forbidTreeMPTCP(v any) error {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if k == "tcp_multi_path" {
				if b, ok := child.(bool); ok && b {
					return errors.New("managed sing-box forbids tcp_multi_path")
				}
			}
			if err := forbidTreeMPTCP(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range x {
			if err := forbidTreeMPTCP(child); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateInbounds(doc map[string]any) (map[string]map[string]bool, map[string]string, map[string]bool, error) {
	inbounds, ok := doc["inbounds"].([]any)
	if !ok || len(inbounds) == 0 {
		return nil, nil, nil, errors.New("managed sing-box requires explicit inbounds")
	}
	authUsers := make(map[string]map[string]bool)
	shadowtlsDetours := make(map[string]string)
	httpHeaderTransports := make(map[string]bool)
	seenTags := make(map[string]bool)

	for i, raw := range inbounds {
		obj, ok := raw.(map[string]any)
		if !ok {
			return nil, nil, nil, fmt.Errorf("inbound[%d] must be an object", i)
		}
		tag, _ := obj["tag"].(string)
		kind, _ := obj["type"].(string)
		tagMatcher := identifier
		if kind == "shadowtls" {
			tagMatcher = shadowtlsTag
		}
		if tag == "" || !tagMatcher.MatchString(tag) || seenTags[tag] {
			return nil, nil, nil, fmt.Errorf("inbound[%d] requires unique valid tag", i)
		}
		seenTags[tag] = true

		if err := validateInboundTransport(obj); err != nil {
			return nil, nil, nil, fmt.Errorf("inbound %s: %w", tag, err)
		}
		if tr, ok := obj["transport"].(map[string]any); ok {
			if trType, _ := tr["type"].(string); trType == "ws" || trType == "httpupgrade" {
				httpHeaderTransports[tag] = true
			}
		}

		if kind == "shadowtls" {
			target, _ := obj["detour"].(string)
			if target == "" {
				return nil, nil, nil, fmt.Errorf("shadowtls inbound %s requires explicit detour target", tag)
			}
			shadowtlsDetours[tag] = target
			continue
		}

		if !allowedMultiPrincipalInbounds[kind] {
			return nil, nil, nil, fmt.Errorf("inbound %s type %q is unsupported on managed sing-box", tag, kind)
		}
		if detour, _ := obj["detour"].(string); detour != "" {
			return nil, nil, nil, fmt.Errorf("authenticated inbound %s must not set detour", tag)
		}
		if kind == "shadowsocks" && obj["destinations"] != nil {
			if dests, ok := obj["destinations"].([]any); ok && len(dests) > 0 {
				return nil, nil, nil, fmt.Errorf("shadowsocks relay destinations are unsupported on managed sing-box")
			}
		}

		usersRaw, ok := obj["users"].([]any)
		if !ok || len(usersRaw) == 0 {
			return nil, nil, nil, fmt.Errorf("inbound %s requires per-principal users", tag)
		}
		userField := usernameFieldForInbound(kind)
		users := make(map[string]bool, len(usersRaw))
		for j, u := range usersRaw {
			userObj, ok := u.(map[string]any)
			if !ok {
				return nil, nil, nil, fmt.Errorf("inbound %s user[%d] must be an object", tag, j)
			}
			name, _ := userObj[userField].(string)
			if name == "" || users[name] {
				return nil, nil, nil, fmt.Errorf("inbound %s user[%d] requires unique %s", tag, j, userField)
			}
			users[name] = true
		}
		authUsers[tag] = users
	}

	if len(authUsers) == 0 {
		return nil, nil, nil, errors.New("at least one authenticated inbound is required")
	}
	for stlsTag, target := range shadowtlsDetours {
		if _, ok := authUsers[target]; !ok {
			return nil, nil, nil, fmt.Errorf("shadowtls inbound %s detour %q must target an authenticated inbound", stlsTag, target)
		}
		if httpHeaderTransports[stlsTag] {
			httpHeaderTransports[target] = true
		}
	}
	return authUsers, shadowtlsDetours, httpHeaderTransports, nil
}

func validateInboundTransport(obj map[string]any) error {
	tr, _ := obj["transport"].(map[string]any)
	trType, _ := tr["type"].(string)
	if trType == "http" || trType == "grpc" {
		return errors.New("X-Forwarded-For spoofable http/grpc ingress transports are forbidden")
	}
	if trType == "ws" || trType == "httpupgrade" {
		if mux, ok := obj["multiplex"].(map[string]any); ok {
			if enabled, _ := mux["enabled"].(bool); enabled {
				return errors.New("multiplex combined with ws/httpupgrade ingress transport is forbidden")
			}
		}
	}
	return nil
}

type routeRuleShadowState struct {
	global   bool
	inbounds map[string]bool
}

func validateRouteRules(doc map[string]any, bindings map[string]entrypolicy.Binding) (map[string]string, map[string]bool, error) {
	route, _ := doc["route"].(map[string]any)
	rulesRaw, _ := route["rules"].([]any)
	routeOutbounds := make(map[string]string)
	routeConflicts := make(map[string]bool)
	seenPrincipalRule := make(map[string]bool)
	shadow := &routeRuleShadowState{inbounds: make(map[string]bool)}

	for i, item := range rulesRaw {
		if err := validateRuleObject(item, fmt.Sprintf("route.rules[%d]", i), bindings, routeOutbounds, routeConflicts, seenPrincipalRule, shadow, nil, true); err != nil {
			return nil, nil, err
		}
	}
	for key, b := range bindings {
		routeKey := b.EntryID + "\x00" + b.RouteID
		if !seenPrincipalRule[key] {
			routeConflicts[routeKey] = true
			delete(routeOutbounds, routeKey)
		}
	}
	return routeOutbounds, routeConflicts, nil
}

func validateRuleObject(raw any, path string, bindings map[string]entrypolicy.Binding, routeOutbounds map[string]string, routeConflicts, seenPrincipalRule map[string]bool, shadow *routeRuleShadowState, inheritedInbounds []string, topLevel bool) error {
	obj, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("%s must be an object", path)
	}
	if override, _ := obj["override_destination"].(bool); override {
		return fmt.Errorf("%s forbids override_destination", path)
	}
	if addr, _ := obj["override_address"].(string); addr != "" {
		return fmt.Errorf("%s forbids override_address", path)
	}
	if obj["override_port"] != nil {
		if num, ok := obj["override_port"].(json.Number); !ok || num.String() != "0" {
			return fmt.Errorf("%s forbids override_port", path)
		}
	}
	action, _ := obj["action"].(string)
	if action == "resolve" {
		return fmt.Errorf("%s forbids resolve rule action", path)
	}

	explicitInbounds := stringSlice(obj["inbound"])
	inbounds := explicitInbounds
	if len(inbounds) == 0 {
		inbounds = inheritedInbounds
	}
	if nested, ok := obj["rules"].([]any); ok {
		childInherited := inbounds
		if kind, _ := obj["type"].(string); kind == "logical" {
			if mode, _ := obj["mode"].(string); mode == "and" {
				andInbounds := collectLogicalAndInbounds(nested)
				if len(andInbounds) > 0 {
					childInherited = mergeUniqueStrings(inbounds, andInbounds)
				}
			}
		}
		for j, child := range nested {
			if err := validateRuleObject(child, fmt.Sprintf("%s.rules[%d]", path, j), bindings, routeOutbounds, routeConflicts, seenPrincipalRule, shadow, childInherited, false); err != nil {
				return err
			}
		}
	}

	users := stringSlice(obj["auth_user"])
	if len(users) == 0 {
		if topLevel && action != "sniff" && !ruleSubtreeHasAuthUser(obj) {
			if len(explicitInbounds) == 0 {
				shadow.global = true
			} else {
				for _, in := range explicitInbounds {
					shadow.inbounds[in] = true
				}
			}
		}
		return nil
	}
	if len(inbounds) != 1 || len(users) != 1 {
		return fmt.Errorf("%s principal rule must scope exactly one inbound and one auth_user", path)
	}
	key := inbounds[0] + "\x00" + users[0]
	b, ok := bindings[key]
	if !ok {
		return fmt.Errorf("%s references unknown principal %s/%s", path, inbounds[0], users[0])
	}
	unconditional := isUnconditionalPrincipalRule(obj, topLevel) && !shadow.global && !shadow.inbounds[inbounds[0]]
	if isUnconditionalPrincipalRule(obj, topLevel) {
		if seenPrincipalRule[key] {
			return fmt.Errorf("%s duplicates principal rule for %s/%s", path, inbounds[0], users[0])
		}
		if unconditional {
			seenPrincipalRule[key] = true
		}
	}

	routeKey := b.EntryID + "\x00" + b.RouteID
	if topLevel || action != "" {
		switch action {
		case "", "route":
			out, _ := obj["outbound"].(string)
			if out == "" {
				return fmt.Errorf("%s route rule requires outbound", path)
			}
			if unconditional {
				if prev, exists := routeOutbounds[routeKey]; exists && prev != out {
					routeConflicts[routeKey] = true
				} else if !routeConflicts[routeKey] {
					routeOutbounds[routeKey] = out
				}
			} else if prev, exists := routeOutbounds[routeKey]; exists && prev != out {
				routeConflicts[routeKey] = true
			} else if !exists {
				routeOutbounds[routeKey] = out
			}
		case "reject":
			if unconditional {
				routeConflicts[routeKey] = true
			}
		default:
			return fmt.Errorf("%s unsupported principal action %q", path, action)
		}
	}
	return nil
}

func ruleSubtreeHasAuthUser(obj map[string]any) bool {
	if len(stringSlice(obj["auth_user"])) > 0 {
		return true
	}
	if nested, ok := obj["rules"].([]any); ok {
		for _, child := range nested {
			if childObj, ok := child.(map[string]any); ok && ruleSubtreeHasAuthUser(childObj) {
				return true
			}
		}
	}
	return false
}

func collectLogicalAndInbounds(nested []any) []string {
	var collected []string
	seen := map[string]bool{}
	for _, child := range nested {
		childObj, ok := child.(map[string]any)
		if !ok {
			continue
		}
		for _, in := range stringSlice(childObj["inbound"]) {
			if !seen[in] {
				seen[in] = true
				collected = append(collected, in)
			}
		}
	}
	return collected
}

func mergeUniqueStrings(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, item := range a {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	for _, item := range b {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

func isUnconditionalPrincipalRule(obj map[string]any, topLevel bool) bool {
	if !topLevel {
		return false
	}
	if kind, _ := obj["type"].(string); kind == "logical" {
		return false
	}
	if inv, _ := obj["invert"].(bool); inv {
		return false
	}
	for key := range obj {
		switch key {
		case "inbound", "auth_user", "action", "outbound":
		default:
			return false
		}
	}
	return true
}

func stringSlice(v any) []string {
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) != "" {
			return []string{x}
		}
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func foldJSONKey(key string) string {
	lower := strings.ToLower(key)
	if !strings.ContainsAny(lower, "ſK") {
		return lower
	}
	return strings.Map(func(r rune) rune {
		switch r {
		case 'ſ': // Latin small letter long s folds to 's' under strings.EqualFold
			return 's'
		case 'K': // Kelvin sign folds to 'k' under strings.EqualFold
			return 'k'
		default:
			return r
		}
	}, lower)
}

func normalizeJSONValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, child := range x {
			out[foldJSONKey(k)] = normalizeJSONValue(child)
		}
		return out
	case []any:
		for i, child := range x {
			x[i] = normalizeJSONValue(child)
		}
		return x
	default:
		return v
	}
}

func validateNoDuplicateOrCaseVariantJSONKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid sing-box JSON: %w", err)
	}
	if err := validateJSONToken(dec, tok, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing sing-box JSON content")
	}
	return nil
}

func validateJSONToken(dec *json.Decoder, tok json.Token, depth int) error {
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		if depth >= maxJSONDepth {
			return errors.New("sing-box JSON nesting depth exceeds limit")
		}
		seen := make(map[string]struct{})
		for dec.More() {
			kTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid sing-box JSON: %w", err)
			}
			key, ok := kTok.(string)
			if !ok {
				return errors.New("invalid sing-box JSON object key")
			}
			folded := foldJSONKey(key)
			if _, dup := seen[folded]; dup {
				return fmt.Errorf("duplicate or case-variant JSON key %q", key)
			}
			seen[folded] = struct{}{}
			vTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid sing-box JSON: %w", err)
			}
			if err := validateJSONToken(dec, vTok, depth+1); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("invalid sing-box JSON: %w", err)
		}
	case '[':
		if depth >= maxJSONDepth {
			return errors.New("sing-box JSON nesting depth exceeds limit")
		}
		for dec.More() {
			vTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid sing-box JSON: %w", err)
			}
			if err := validateJSONToken(dec, vTok, depth+1); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("invalid sing-box JSON: %w", err)
		}
	}
	return nil
}

func validateCompiledOptions(opts option.Options) error {
	if len(opts.Services) > 0 {
		return errors.New("managed sing-box forbids top-level services")
	}
	if opts.Log != nil && opts.Log.Output != "" {
		return errors.New("managed sing-box forbids log.output")
	}
	if opts.Experimental != nil {
		if opts.Experimental.V2RayAPI != nil {
			return errors.New("managed sing-box forbids experimental.v2ray_api")
		}
		if opts.Experimental.ClashAPI != nil {
			return errors.New("managed sing-box forbids experimental.clash_api")
		}
		if opts.Experimental.CacheFile != nil && opts.Experimental.CacheFile.Path != "" {
			return errors.New("managed sing-box forbids experimental.cache_file.path")
		}
	}
	if err := forbidCompiledTCPMultiPath(reflect.ValueOf(opts)); err != nil {
		return err
	}
	for i, in := range opts.Inbounds {
		if in.Type != "shadowtls" && !allowedMultiPrincipalInbounds[in.Type] {
			return fmt.Errorf("inbound[%d] %s type %q is unsupported on managed sing-box", i, in.Tag, in.Type)
		}
		if lw, ok := in.Options.(option.ListenOptionsWrapper); ok {
			lo := lw.TakeListenOptions()
			if lo.TCPMultiPath {
				return errors.New("managed sing-box forbids tcp_multi_path")
			}
			if lo.SniffOverrideDestination {
				return fmt.Errorf("inbound %s forbids sniff_override_destination", in.Tag)
			}
			if in.Type == "shadowtls" && lo.Detour == "" {
				return fmt.Errorf("shadowtls inbound %s requires explicit detour target", in.Tag)
			}
			if in.Type != "shadowtls" && lo.Detour != "" {
				return fmt.Errorf("authenticated inbound %s must not set detour", in.Tag)
			}
		}
		if ss, ok := in.Options.(*option.ShadowsocksInboundOptions); ok && len(ss.Destinations) > 0 {
			return errors.New("shadowsocks relay destinations are unsupported on managed sing-box")
		}
		if err := validateCompiledInboundTransport(in.Tag, in.Options); err != nil {
			return err
		}
	}
	for i, out := range opts.Outbounds {
		if dw, ok := out.Options.(option.DialerOptionsWrapper); ok {
			if dw.TakeDialerOptions().TCPMultiPath {
				return errors.New("managed sing-box forbids tcp_multi_path")
			}
		}
		if out.Type == "direct" {
			if d, ok := out.Options.(*option.DirectOutboundOptions); ok {
				if d.OverrideAddress != "" {
					return fmt.Errorf("outbound[%d] managed sing-box forbids direct override_address", i)
				}
				if d.OverridePort != 0 {
					return fmt.Errorf("outbound[%d] managed sing-box forbids direct override_port", i)
				}
			}
		}
	}
	if opts.Route != nil {
		for i, rule := range opts.Route.Rules {
			if err := validateCompiledRule(rule, fmt.Sprintf("route.rules[%d]", i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateCompiledInboundTransport(tag string, rawOpts any) error {
	if rawOpts == nil {
		return nil
	}
	v := reflect.ValueOf(rawOpts)
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	var tr *option.V2RayTransportOptions
	var mux *option.InboundMultiplexOptions
	if f := v.FieldByName("Transport"); f.IsValid() && f.CanInterface() {
		tr, _ = f.Interface().(*option.V2RayTransportOptions)
	}
	if f := v.FieldByName("Multiplex"); f.IsValid() && f.CanInterface() {
		mux, _ = f.Interface().(*option.InboundMultiplexOptions)
	}
	if tr == nil {
		return nil
	}
	trType := strings.ToLower(tr.Type)
	if trType == "http" || trType == "grpc" {
		return fmt.Errorf("inbound %s: X-Forwarded-For spoofable http/grpc ingress transports are forbidden", tag)
	}
	if (trType == "ws" || trType == "httpupgrade") && mux != nil && mux.Enabled {
		return fmt.Errorf("inbound %s: multiplex combined with ws/httpupgrade ingress transport is forbidden", tag)
	}
	return nil
}

func validateCompiledRule(rule option.Rule, path string) error {
	if rule.Type == "logical" || len(rule.LogicalOptions.Rules) > 0 {
		if err := validateCompiledRuleAction(rule.LogicalOptions.RuleAction, path); err != nil {
			return err
		}
		for i, child := range rule.LogicalOptions.Rules {
			if err := validateCompiledRule(child, fmt.Sprintf("%s.rules[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	}
	return validateCompiledRuleAction(rule.DefaultOptions.RuleAction, path)
}

func validateCompiledRuleAction(action option.RuleAction, path string) error {
	if strings.EqualFold(action.Action, "resolve") {
		return fmt.Errorf("%s forbids resolve rule action", path)
	}
	for _, ro := range []option.RawRouteOptionsActionOptions{
		action.RouteOptions.RawRouteOptionsActionOptions,
		option.RawRouteOptionsActionOptions(action.RouteOptionsOptions),
		action.BypassOptions.RawRouteOptionsActionOptions,
	} {
		if ro.OverrideAddress != "" {
			return fmt.Errorf("%s forbids override_address", path)
		}
		if ro.OverridePort != 0 {
			return fmt.Errorf("%s forbids override_port", path)
		}
	}
	return nil
}

func forbidCompiledTCPMultiPath(v reflect.Value) error {
	if !v.IsValid() {
		return nil
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return forbidCompiledTCPMultiPath(v.Elem())
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			field := t.Field(i)
			fv := v.Field(i)
			if field.Name == "TCPMultiPath" && fv.Kind() == reflect.Bool && fv.Bool() {
				return errors.New("managed sing-box forbids tcp_multi_path")
			}
			if !field.IsExported() {
				continue
			}
			if err := forbidCompiledTCPMultiPath(fv); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return nil
		}
		for i := 0; i < v.Len(); i++ {
			if err := forbidCompiledTCPMultiPath(v.Index(i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			if err := forbidCompiledTCPMultiPath(iter.Value()); err != nil {
				return err
			}
		}
	}
	return nil
}
