package render

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"gopkg.in/yaml.v3"
	"routeweaver/internal/domain"
)

// NativeOverrideReport describes the actual composed artifact, not execution.
type NativeOverrideReport struct {
	Target        Target   `json:"target"`
	RuleMode      string   `json:"ruleMode"`
	ChangedPaths  []string `json:"changedPaths"`
	ReplacedPaths []string `json:"replacedPaths"`
	Nonportable   bool     `json:"nonportable"`
	Validation    string   `json:"validation"`
}

func applyNativeOverride(p domain.ClientProfileIR, target Target, mode OutputMode, result ClientResult, budget *renderBudget) (ClientResult, error) {
	o := p.NativeOverride
	if o == nil && mode == FullConfig && len(p.NativeOverrides) > 0 {
		if entry := p.NativeOverrides[target.AdapterID]; entry != nil && strings.TrimSpace(entry.Content) != "" {
			norm := *entry
			if norm.Namespace == "" {
				norm.Namespace = "routeweaver/native-client"
			}
			if norm.SchemaVersion == "" {
				norm.SchemaVersion = "1"
			}
			if norm.RuleMode == "" {
				norm.RuleMode = "prepend"
			}
			norm.Target = domain.NativeClientTarget{AdapterID: target.AdapterID, Version: target.Version}
			if target.AdapterID == "surge" || target.AdapterID == "shadowrocket" || target.AdapterID == "loon" || target.AdapterID == "quanx" {
				if norm.Format == "" {
					norm.Format = "text"
				}
				return applyTextClientOverride(&norm, target, result, budget)
			}
			if norm.Format == "" {
				norm.Format = "json"
			}
			o = &norm
		}
	}
	if o == nil {
		return result, nil
	}
	if err := validateNativeEnvelope(o, target, mode); err != nil {
		return ClientResult{}, err
	}

	if err := budget.native(o); err != nil {
		return ClientResult{}, err
	}
	patch, err := decodeNative(o)
	if err != nil {
		return ClientResult{}, err
	}
	if len(result.Artifacts) != 1 {
		return ClientResult{}, nativeError("UNSUPPORTED", "/nativeOverride", "adapter must produce one configuration")
	}
	if err := budget.tree(patch, "native-patch"); err != nil {
		return ClientResult{}, err
	}
	if err := budget.artifact(result.Artifacts[0].Content, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	var base map[string]any
	if json.Unmarshal([]byte(result.Artifacts[0].Content), &base) != nil {
		return ClientResult{}, nativeError("UNSUPPORTED", "/nativeOverride", "adapter output must be JSON")
	}
	if err := budget.tree(base, "generated-base"); err != nil {
		return ClientResult{}, err
	}
	report := &NativeOverrideReport{Target: target, RuleMode: o.RuleMode, Nonportable: true, ChangedPaths: []string{}, ReplacedPaths: []string{}, Validation: "bounded-schema-and-references"}
	singBoxFullV2 := target.AdapterID == "sing-box" && o.SchemaVersion == "2"
	if singBoxFullV2 {
		if err = validateSingBoxClientV2Scope(patch); err != nil {
			return ClientResult{}, err
		}
	} else {
		if err = validateNativeScope(target, patch); err != nil {
			return ClientResult{}, err
		}
	}
	if target.AdapterID == "mihomo" {
		if err = validateMihomoPatch(patch); err != nil {
			return ClientResult{}, err
		}
		prepareMihomoNativeDNSBase(base, patch)
	}
	changedNativePaths(base, patch, "", report)
	if singBoxFullV2 {
		if err = composeSingBoxClientV2(p, base, patch, o.RuleMode); err != nil {
			return ClientResult{}, err
		}
	} else {
		if err = composeNativePolicy(p, target, base, patch, o.RuleMode); err != nil {
			return ClientResult{}, err
		}
	}
	if err := budget.tree(base, "composed-base"); err != nil {
		return ClientResult{}, err
	}
	if err := budget.tree(patch, "composed-patch"); err != nil {
		return ClientResult{}, err
	}
	original, _ := json.Marshal(base)
	patchJSON, _ := json.Marshal(patch)
	merged, err := jsonpatch.MergePatch(original, patchJSON)
	if err != nil {
		return ClientResult{}, nativeError("MERGE", "/nativeOverride/content", "invalid object merge")
	}
	if err := budget.artifact(string(merged), "merged"); err != nil {
		return ClientResult{}, err
	}
	var final map[string]any
	if json.Unmarshal(merged, &final) != nil {
		return ClientResult{}, nativeError("MERGE", "/nativeOverride/content", "invalid merged configuration")
	}
	if err := budget.tree(final, "merged-schema"); err != nil {
		return ClientResult{}, err
	}
	if target.AdapterID == "mihomo" {
		if err = validateMihomoNativeDNS(final, p.Resources); err != nil {
			return ClientResult{}, err
		}
	}
	if target.AdapterID == "sing-box" {
		if singBoxFullV2 {
			catalog := collectSingBoxCatalog(final)
			if err = validateSingBoxFullTreeReferences(final, "", catalog, true, nativeError); err != nil {
				return ClientResult{}, err
			}
			if err = validateSingBoxSelfReferencesAndCycles(final, true, nativeError); err != nil {
				return ClientResult{}, err
			}
		}
		if err = validateSingBoxNativeVersion(final, target.Version); err != nil {
			return ClientResult{}, err
		}
		report.Validation = "upstream-json-schema-and-references"
	}
	encoded, err := marshalIndentedJSONNoHTMLEscape(final)
	if err != nil {
		return ClientResult{}, nativeError("MERGE", "/nativeOverride/content", "invalid merged configuration")
	}
	content := string(encoded)
	if err := budget.artifact(content, "final"); err != nil {
		return ClientResult{}, err
	}
	result.Artifacts[0].Content = content
	kept := report.ReplacedPaths[:0]
	for _, path := range report.ReplacedPaths {
		if path == "/proxy-groups" || path == "/outbounds" || path == "/inbounds" || path == "/listeners" || (target.AdapterID == "sing-box" && (path == "/dns/servers" || (singBoxFullV2 && has([]string{"/certificate_providers", "/endpoints", "/http_clients", "/inbounds", "/network_namespaces", "/services", "/route/rule_set", "/dns/rules"}, path)))) {
			continue
		}
		if (path == "/rules" || path == "/route/rules") && o.RuleMode != "replace" {
			continue
		}
		kept = append(kept, path)
	}
	report.ReplacedPaths = kept
	sort.Strings(report.ChangedPaths)
	sort.Strings(report.ReplacedPaths)
	result.NativeOverride = report
	// A native merge can replace/extend group semantics. Portable capture is not
	// evidence about the final overridden artifact, even for a runtime-only patch.
	result.Semantics = nil
	return result, nil
}

func nativeError(code, path, message string) error {
	return fmt.Errorf("NATIVE_%s: %s: %s", code, path, message)
}

// Parsing is bounded data-only. YAML aliases/anchors/custom tags, duplicate
// keys, multi-documents and non-JSON map keys are intentionally unsupported.
func decodeNative(o *domain.NativeClientOverride) (map[string]any, error) {
	return decodeBoundedNative(o.Content, o.Format, "/nativeOverride", 256*1024, nativeError)
}

func decodeBoundedNative(content, format, errPath string, maxBytes int, errFn func(code, path, msg string) error) (map[string]any, error) {
	if len(content) > maxBytes {
		return nil, errFn("SIZE", errPath+"/content", "maximum size is 256 KiB")
	}
	if format != "json" && format != "yaml" {
		return nil, errFn("FORMAT", errPath+"/format", "select JSON or YAML")
	}
	if format == "json" && !json.Valid([]byte(content)) {
		return nil, errFn("SYNTAX", errPath+"/content", "invalid JSON")
	}
	decoder := yaml.NewDecoder(strings.NewReader(content))
	var node yaml.Node
	if decoder.Decode(&node) != nil {
		return nil, errFn("SYNTAX", errPath+"/content", "invalid YAML/JSON syntax")
	}
	count := 0
	var inspect func(*yaml.Node, int) error
	inspect = func(n *yaml.Node, depth int) error {
		count++
		if depth > 40 || count > 20000 {
			return errFn("SIZE", errPath+"/content", "document is too complex")
		}
		if n.Kind == yaml.AliasNode || n.Anchor != "" || (n.Tag != "" && !has([]string{"!!map", "!!seq", "!!str", "!!int", "!!float", "!!bool", "!!null"}, n.Tag)) {
			return errFn("SYNTAX", errPath+"/content", "aliases, anchors and custom tags are not supported")
		}
		for _, c := range n.Content {
			if err := inspect(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := inspect(&node, 0); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if decoder.Decode(&extra) != io.EOF {
		return nil, errFn("SYNTAX", errPath+"/content", "exactly one document is required")
	}
	var tree map[string]any
	if node.Decode(&tree) != nil || tree == nil {
		return nil, errFn("SYNTAX", errPath+"/content", "root must be an object with unique string keys")
	}
	raw, err := json.Marshal(tree)
	if err != nil {
		return nil, errFn("SYNTAX", errPath+"/content", "only JSON-compatible values are supported")
	}
	if json.Unmarshal(raw, &tree) != nil {
		return nil, errFn("SYNTAX", errPath+"/content", "invalid values")
	}
	return tree, nil
}

func changedNativePaths(base, patch map[string]any, path string, report *NativeOverrideReport) {
	for key, value := range patch {
		child := path + "/" + safeField(key)
		before, exists := base[key]
		if m, ok := value.(map[string]any); ok {
			prior, _ := before.(map[string]any)
			changedNativePaths(prior, m, child, report)
		} else if !reflect.DeepEqual(before, value) {
			report.ChangedPaths = append(report.ChangedPaths, child)
			if exists {
				report.ReplacedPaths = append(report.ReplacedPaths, child)
			}
		}
	}
}

func validateNativeScope(target Target, patch map[string]any) error {
	var allowed []string
	switch target.AdapterID {
	case "mihomo":
		allowed = []string{"mixed-port", "port", "socks-port", "redir-port", "tproxy-port", "listeners", "bind-address", "allow-lan", "mode", "dns", "sniffer", "tun", "profile", "ipv6", "unified-delay", "tcp-concurrent", "keep-alive-interval", "keep-alive-idle", "find-process-mode", "log-level", "rules", "proxy-groups"}
	case "sing-box":
		allowed = []string{"log", "dns", "inbounds", "route", "experimental", "outbounds"}
	default:
		return nativeError("UNSUPPORTED", "/nativeOverride/target", "adapter does not declare native editing")
	}
	for key := range patch {
		if !has(allowed, key) {
			return nativeError("PROTECTED_FIELD", "/"+safeField(key), "unknown or managed field; use structured profile settings")
		}
	}
	if target.AdapterID == "sing-box" {
		if route, ok := patch["route"].(map[string]any); ok {
			for _, key := range []string{"rule_set", "final"} {
				if _, exists := route[key]; exists {
					return nativeError("PROTECTED_FIELD", "/route/"+key, "managed references must be changed in structured settings")
				}
			}
		}
		if experimental, ok := patch["experimental"].(map[string]any); ok {
			for key := range experimental {
				if key != "cache_file" {
					return nativeError("PROTECTED_FIELD", "/experimental/"+safeField(key), "only client cache options are editable")
				}
			}
		}
	}
	var walk func(any, string) error
	walk = func(tree any, path string) error {
		switch v := tree.(type) {
		case nil:
			return nativeError("DELETE_CONFLICT", path, "null deletion is not supported; remove the override field to use generated settings")
		case map[string]any:
			for key, value := range v {
				lower := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
				if has([]string{"password", "passwd", "username", "uuid", "privatekey", "secret", "token", "authorization", "headers", "httpheaders", "clientsecret", "accesskey", "key", "keypath", "clientkey", "clientkeypath", "clientcertificate", "clientcertificatepath"}, lower) {
					return nativeError("CREDENTIAL_FIELD", path+"/"+safeField(key), "native extensions cannot introduce credentials or authentication headers")
				}
				if lower == "insecure" {
					if enabled, ok := value.(bool); ok && enabled {
						return nativeError("PROTECTED_FIELD", path+"/"+safeField(key), "insecure TLS is unsupported")
					}
				}
				if err := walk(value, path+"/"+safeField(key)); err != nil {
					return err
				}
			}
		case []any:
			for i, item := range v {
				if err := walk(item, path+"/"+strconv.Itoa(i)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(patch, "")
}

// Unknown map keys may contain user data. Error paths report known identifiers
// only; never include arbitrary user key/value text in diagnostics.
func safeField(key string) string {
	if knownNativeFields()[key] {
		return key
	}
	return "[field]"
}

func validateNativeEnvelope(o *domain.NativeClientOverride, target Target, mode OutputMode) error {
	if o.Namespace != "routeweaver/native-client" || (o.SchemaVersion != "1" && !(o.SchemaVersion == "2" && target.AdapterID == "sing-box")) {
		return nativeError("ENVELOPE", "/nativeOverride", "unsupported namespace or schema version")
	}
	if o.Target.AdapterID != target.AdapterID || o.Target.Version != target.Version {
		return nativeError("TARGET_MISMATCH", "/nativeOverride/target", "remove or explicitly retarget native edits before changing client/version")
	}
	if mode != FullConfig {
		return nativeError("MODE_CONFLICT", "/nativeOverride", "native edits require full configuration; remove them explicitly for nodes-only")
	}
	if o.RuleMode != "prepend" && o.RuleMode != "append" && o.RuleMode != "replace" {
		return nativeError("RULE_MODE", "/nativeOverride/ruleMode", "select prepend, append or replace")
	}
	return nil
}

type NativeCapability struct {
	SchemaVersion string   `json:"schemaVersion"`
	Namespace     string   `json:"namespace"`
	Formats       []string `json:"formats"`
	RuleModes     []string `json:"ruleModes"`
	Scope         string   `json:"scope"`
	Validation    string   `json:"validation"`
}

func nativeCapability(validation string) *NativeCapability {
	return &NativeCapability{SchemaVersion: "1", Namespace: "routeweaver/native-client", Formats: []string{"json", "yaml"}, RuleModes: []string{"prepend", "append", "replace"}, Scope: "full", Validation: validation}
}


func applyTextClientOverride(o *domain.NativeClientOverride, target Target, result ClientResult, budget *renderBudget) (ClientResult, error) {
	if o.Namespace != "routeweaver/native-client" || o.SchemaVersion != "1" {
		return ClientResult{}, nativeError("ENVELOPE", "/nativeOverrides/"+target.AdapterID, "unsupported namespace or schema version")
	}
	if o.Format != "text" {
		return ClientResult{}, nativeError("FORMAT", "/nativeOverrides/"+target.AdapterID+"/format", "select text format for INI/rule override")
	}
	if o.RuleMode != "prepend" && o.RuleMode != "append" && o.RuleMode != "replace" {
		return ClientResult{}, nativeError("RULE_MODE", "/nativeOverrides/"+target.AdapterID+"/ruleMode", "select prepend, append or replace")
	}
	if len(o.Content) > 64*1024 {
		return ClientResult{}, nativeError("SIZE", "/nativeOverrides/"+target.AdapterID+"/content", "maximum size is 64 KiB")
	}
	if err := budget.native(o); err != nil {
		return ClientResult{}, err
	}
	for _, r := range o.Content {
		if r == 0 || (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return ClientResult{}, nativeError("SYNTAX", "/nativeOverrides/"+target.AdapterID+"/content", "contains unsupported control characters")
		}
	}
	if len(result.Artifacts) != 1 {
		return ClientResult{}, nativeError("UNSUPPORTED", "/nativeOverrides/"+target.AdapterID, "adapter must produce one configuration")
	}
	baseText := result.Artifacts[0].Content
	if err := budget.artifact(baseText, "generated-base"); err != nil {
		return ClientResult{}, err
	}

	defaultRuleSec := "Rule"
	if target.AdapterID == "quanx" {
		defaultRuleSec = "filter_local"
	}

	type patchSection struct {
		name  string
		lines []string
	}
	var patchSections []patchSection
	secIdx := map[string]int{}
	ensurePatchSec := func(name string) int {
		key := strings.ToLower(strings.TrimSpace(name))
		if idx, ok := secIdx[key]; ok {
			return idx
		}
		idx := len(patchSections)
		secIdx[key] = idx
		patchSections = append(patchSections, patchSection{name: strings.TrimSpace(name)})
		return idx
	}

	curIdx := -1
	for _, rawLine := range strings.Split(strings.ReplaceAll(o.Content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && len(trimmed) > 2 {
			secName := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			lower := strings.ToLower(secName)
			if lower == "proxy" || lower == "proxy group" || lower == "server_local" || lower == "server_remote" || lower == "policy" {
				return ClientResult{}, nativeError("PROTECTED_FIELD", "/nativeOverrides/"+target.AdapterID+"/"+safeField(lower), "managed proxy and policy group definitions cannot be overridden directly")
			}
			curIdx = ensurePatchSec(secName)
			continue
		}
		if curIdx < 0 {
			curIdx = ensurePatchSec(defaultRuleSec)
		}
		patchSections[curIdx].lines = append(patchSections[curIdx].lines, trimmed)
	}

	if len(patchSections) == 0 {
		return result, nil
	}

	// Parse base INI text preserving header lines (such as #!MANAGED-CONFIG) and section order.
	type baseBlock struct {
		header string // "" for preamble before first [Section]
		name   string
		lines  []string
	}
	var blocks []baseBlock
	curBlock := baseBlock{}
	for _, line := range strings.Split(strings.ReplaceAll(baseText, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && len(trimmed) > 2 {
			if curBlock.header != "" || len(curBlock.lines) > 0 {
				blocks = append(blocks, curBlock)
			}
			secName := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			curBlock = baseBlock{header: trimmed, name: secName}
			continue
		}
		curBlock.lines = append(curBlock.lines, line)
	}
	if curBlock.header != "" || len(curBlock.lines) > 0 {
		blocks = append(blocks, curBlock)
	}

	findBlock := func(name string) int {
		lower := strings.ToLower(name)
		for i := range blocks {
			if blocks[i].header != "" && strings.ToLower(blocks[i].name) == lower {
				return i
			}
		}
		return -1
	}

	isRuleSection := func(name string) bool {
		switch strings.ToLower(name) {
		case "rule", "remote rule", "filter_local", "filter_remote":
			return true
		default:
			return false
		}
	}

	isFinalRule := func(line string) bool {
		upper := strings.ToUpper(strings.TrimSpace(line))
		return strings.HasPrefix(upper, "FINAL,") || strings.HasPrefix(upper, "FINAL=") || strings.HasPrefix(upper, "FINAL ")
	}

	report := &NativeOverrideReport{
		Target:        target,
		RuleMode:      o.RuleMode,
		Nonportable:   true,
		ChangedPaths:  []string{},
		ReplacedPaths: []string{},
		Validation:    "section-and-rule-envelope",
	}

	for _, ps := range patchSections {
		if len(ps.lines) == 0 {
			continue
		}
		bIdx := findBlock(ps.name)
		secPath := "/" + ps.name
		if isRuleSection(ps.name) {
			if bIdx < 0 {
				blocks = append(blocks, baseBlock{
					header: "[" + ps.name + "]",
					name:   ps.name,
					lines:  append([]string{}, ps.lines...),
				})
				report.ChangedPaths = append(report.ChangedPaths, secPath)
				continue
			}
			var existingRules, finals []string
			for _, l := range blocks[bIdx].lines {
				t := strings.TrimSpace(l)
				if t == "" {
					continue
				}
				if isFinalRule(t) {
					finals = append(finals, l)
				} else {
					existingRules = append(existingRules, l)
				}
			}
			var merged []string
			switch o.RuleMode {
			case "prepend":
				merged = append(merged, ps.lines...)
				merged = append(merged, existingRules...)
			case "append":
				merged = append(merged, existingRules...)
				merged = append(merged, ps.lines...)
			case "replace":
				merged = append(merged, ps.lines...)
				report.ReplacedPaths = append(report.ReplacedPaths, secPath)
			}
			merged = append(merged, finals...)
			merged = append(merged, "")
			blocks[bIdx].lines = merged
			report.ChangedPaths = append(report.ChangedPaths, secPath)
			continue
		}

		// Key-value or line section (e.g. [General], [MITM], [Rewrite], [Script], [Host])
		if bIdx < 0 {
			newLines := append([]string{}, ps.lines...)
			newLines = append(newLines, "")
			blocks = append(blocks, baseBlock{
				header: "[" + ps.name + "]",
				name:   ps.name,
				lines:  newLines,
			})
			report.ChangedPaths = append(report.ChangedPaths, secPath)
			continue
		}

		// Trim trailing blank lines before merging into existing block
		lines := blocks[bIdx].lines
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
		for _, pl := range ps.lines {
			if eq := strings.Index(pl, "="); eq > 0 {
				k := strings.TrimSpace(pl[:eq])
				kLower := strings.ToLower(k)
				replaced := false
				for idx, el := range lines {
					if eEq := strings.Index(el, "="); eEq > 0 && strings.ToLower(strings.TrimSpace(el[:eEq])) == kLower {
						lines[idx] = pl
						replaced = true
						report.ChangedPaths = append(report.ChangedPaths, secPath+"/"+k)
						report.ReplacedPaths = append(report.ReplacedPaths, secPath+"/"+k)
						break
					}
				}
				if !replaced {
					lines = append(lines, pl)
					report.ChangedPaths = append(report.ChangedPaths, secPath+"/"+k)
				}
			} else {
				lines = append(lines, pl)
				report.ChangedPaths = append(report.ChangedPaths, secPath)
			}
		}
		lines = append(lines, "")
		blocks[bIdx].lines = lines
	}

	var outBuilder strings.Builder
	for i, blk := range blocks {
		if blk.header != "" {
			if outBuilder.Len() > 0 && !strings.HasSuffix(outBuilder.String(), "\n\n") {
				if !strings.HasSuffix(outBuilder.String(), "\n") {
					outBuilder.WriteByte('\n')
				}
			}
			outBuilder.WriteString(blk.header)
			outBuilder.WriteByte('\n')
		}
		for j, l := range blk.lines {
			outBuilder.WriteString(l)
			if i < len(blocks)-1 || j < len(blk.lines)-1 {
				outBuilder.WriteByte('\n')
			}
		}
	}
	composed := strings.TrimRight(outBuilder.String(), "\n") + "\n"
	if err := budget.artifact(composed, "native-composed"); err != nil {
		return ClientResult{}, err
	}
	sort.Strings(report.ChangedPaths)
	sort.Strings(report.ReplacedPaths)
	result.Artifacts[0].Content = composed
	result.NativeOverride = report
	result.Semantics = nil
	return result, nil
}
