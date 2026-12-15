package managedxray_test

import (
	"encoding/json"
	"fmt"
	"github.com/xtls/xray-core/infra/conf"
	"strings"
	"testing"

	"routeweaver/internal/entrypolicy"
	managed "routeweaver/runtimes/xray"
)

func descriptor() entrypolicy.Descriptor {
	return entrypolicy.Descriptor{SchemaVersion: 1, AdapterID: "routeweaver/managed-xray", RuntimeVersion: "26.10.31-rw1", CoreVersion: "26.10.31", Bindings: []entrypolicy.Binding{{SubjectID: "opaque-subject", AccountID: "account-1", RouteID: "route-1", EntryID: "entry-1", InboundTag: "public", CredentialVersion: "credential-1", PolicyRevision: "policy-1", CycleID: "cycle-1"}}}
}
func config(port int) []byte {
	b, _ := json.Marshal(map[string]any{"log": map[string]any{"loglevel": "none"}, "inbounds": []any{map[string]any{"tag": "public", "listen": "127.0.0.1", "port": port, "protocol": "vless", "settings": map[string]any{"decryption": "none", "clients": []any{map[string]any{"id": "00112233-4455-6677-8899-aabbccddeeff", "email": "opaque-subject"}}}, "streamSettings": map[string]any{"network": "tcp", "security": "none"}}}, "outbounds": []any{map[string]any{"tag": "direct", "protocol": "freedom"}}})
	return b
}
func TestValidateManagedNativeGrammarAndExactMapping(t *testing.T) {
	if err := managed.Validate(config(22001), descriptor()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*entrypolicy.Descriptor){
		"wrong upstream version":      func(d *entrypolicy.Descriptor) { d.CoreVersion = "26.10.32" },
		"wrong managed version":       func(d *entrypolicy.Descriptor) { d.RuntimeVersion = "26.10.31" },
		"unmapped authenticated user": func(d *entrypolicy.Descriptor) { d.Bindings[0].SubjectID = "attacker" },
		"missing mapping":             func(d *entrypolicy.Descriptor) { d.Bindings = nil },
		"duplicate mapping":           func(d *entrypolicy.Descriptor) { d.Bindings = append(d.Bindings, d.Bindings[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			d := descriptor()
			change(&d)
			if managed.Validate(config(22001), d) == nil {
				t.Fatal("invalid descriptor accepted")
			}
		})
	}
}

func TestValidateManagedVMessUUIDIdentityMapping(t *testing.T) {
	native := strings.Replace(string(config(22001)), `"protocol":"vless"`, `"protocol":"vmess"`, 1)
	native = strings.Replace(native, `,"decryption":"none"`, ``, 1)
	if err := managed.Validate([]byte(native), descriptor()); err != nil {
		t.Fatalf("valid managed VMess UUID with exact account binding rejected: %v", err)
	}
	for name, rewrite := range map[string]func(*map[string]any){
		"missing UUID": func(c *map[string]any) {
			in := (*c)["inbounds"].([]any)[0].(map[string]any)
			user := in["settings"].(map[string]any)["clients"].([]any)[0].(map[string]any)
			delete(user, "id")
		},
		"flow unsupported": func(c *map[string]any) {
			in := (*c)["inbounds"].([]any)[0].(map[string]any)
			user := in["settings"].(map[string]any)["clients"].([]any)[0].(map[string]any)
			user["flow"] = "xtls-rprx-vision"
		},
		"unsupported transport": func(c *map[string]any) {
			in := (*c)["inbounds"].([]any)[0].(map[string]any)
			in["streamSettings"].(map[string]any)["network"] = "hysteria"
		},
	} {
		t.Run(name, func(t *testing.T) {
			var config map[string]any
			if err := json.Unmarshal([]byte(native), &config); err != nil {
				t.Fatal(err)
			}
			rewrite(&config)
			encoded, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			if err := managed.Validate(encoded, descriptor()); err == nil {
				t.Fatal("invalid managed VMess configuration accepted")
			}
		})
	}
}

func TestValidateManagedTrojanPasswordIdentityMapping(t *testing.T) {
	native, _ := trojanConfig(t, 22002, false)
	if err := managed.Validate(native, descriptor()); err != nil {
		t.Fatalf("valid TCP Trojan with one exact account binding was rejected: %v", err)
	}
	for name, rewrite := range map[string]func(*map[string]any){
		"wrong protocol credential": func(config *map[string]any) {
			inbound := (*config)["inbounds"].([]any)[0].(map[string]any)
			client := inbound["settings"].(map[string]any)["clients"].([]any)[0].(map[string]any)
			client["id"] = "00000000-0000-4000-8000-000000000001"
		},
		"missing policy subject": func(config *map[string]any) {
			inbound := (*config)["inbounds"].([]any)[0].(map[string]any)
			client := inbound["settings"].(map[string]any)["clients"].([]any)[0].(map[string]any)
			client["email"] = "unmapped-subject"
		},
		"unsupported transport": func(config *map[string]any) {
			inbound := (*config)["inbounds"].([]any)[0].(map[string]any)
			inbound["streamSettings"].(map[string]any)["network"] = "hysteria"
		},
		"duplicate passwords": func(config *map[string]any) {
			inbound := (*config)["inbounds"].([]any)[0].(map[string]any)
			inbound["settings"].(map[string]any)["clients"] = []any{
				map[string]any{"email": "opaque-subject", "password": "same-secret"},
				map[string]any{"email": "other-subject", "password": "same-secret"},
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			var config map[string]any
			if err := json.Unmarshal(native, &config); err != nil {
				t.Fatal(err)
			}
			rewrite(&config)
			encoded, _ := json.Marshal(config)
			d := descriptor()
			if name == "duplicate passwords" {
				d.Bindings = append(d.Bindings, entrypolicy.Binding{SubjectID: "other-subject", AccountID: "account-1", RouteID: "route-1", EntryID: "entry-1", InboundTag: "public", CredentialVersion: "credential-2", PolicyRevision: "policy-1", CycleID: "cycle-1"})
			}
			if err := managed.Validate(encoded, d); err == nil {
				t.Fatal("invalid managed Trojan configuration accepted")
			}
		})
	}
}
func TestRejectVisionAndUntestedEntryTransport(t *testing.T) {
	masqueInbound, _ := json.Marshal(map[string]any{
		"log":       map[string]any{"loglevel": "none"},
		"inbounds":  []any{map[string]any{"tag": "public", "listen": "127.0.0.1", "port": 22001, "protocol": "masque", "settings": map[string]any{"users": []any{map[string]any{"email": "opaque-subject", "pass": "pw-1"}}}}},
		"outbounds": []any{map[string]any{"tag": "direct", "protocol": "freedom"}},
	})
	for _, bad := range []string{
		strings.Replace(string(config(22001)), `"email":"opaque-subject"`, `"email":"opaque-subject","flow":"xtls-rprx-direct"`, 1),
		strings.Replace(string(config(22001)), `"network":"tcp"`, `"network":"hysteria"`, 1),
		strings.Replace(string(config(22001)), `"security":"none"`, `"security":"xtls"`, 1),
		strings.Replace(string(config(22001)), `"listen":"127.0.0.1"`, `"listen":"/tmp/rw.sock"`, 1),
		strings.Replace(string(config(22001)), `"listen":"127.0.0.1"`, `"listen":"@rw-abstract"`, 1),
		strings.Replace(string(config(22001)), `"decryption":"none"`, `"decryption":"none","fallbacks":[{"dest":80}]`, 1),
		strings.Replace(string(config(22001)), `"streamSettings":{`, `"streamSettings":{"sockopt":{"acceptProxyProtocol":true},`, 1),
		strings.Replace(string(config(22001)), `"streamSettings":{`, `"streamSettings":{"sockopt":{"trustedXForwardedFor":["X-Forwarded-For"]},`, 1),
		strings.Replace(string(config(22001)), `"streamSettings":{`, `"streamSettings":{"sockopt":{"tcpMptcp":true},`, 1),
		strings.Replace(string(config(22001)), `"streamSettings":{`, `"streamSettings":{"tlsSettings":{"echSockopt":{"tcpMptcp":true}},`, 1),
		strings.Replace(string(config(22001)), `"streamSettings":{`, `"sniffing":{"enabled":true,"routeOnly":true,"destOverride":["fakedns"]},"streamSettings":{`, 1),
		string(masqueInbound),
	} {
		if managed.Validate([]byte(bad), descriptor()) == nil {
			t.Fatalf("untested or bypass config accepted: %s", bad)
		}
	}
}

func TestManagedRejectsUntestedOutboundBypassAndTransportMasks(t *testing.T) {
	for name, outbound := range map[string]map[string]any{
		"freedom redirect":   {"protocol": "freedom", "settings": map[string]any{"redirect": "127.0.0.1:443"}},
		"flat vless reverse": {"protocol": "vless", "settings": map[string]any{"address": "127.0.0.1", "port": 12345, "id": "00112233-4455-6677-8899-aabbccddeeff", "encryption": "none", "reverse": map[string]any{"tag": "rvs"}}},
		"ECH socket MPTCP":   {"protocol": "freedom", "streamSettings": map[string]any{"security": "tls", "tlsSettings": map[string]any{"echSockopt": map[string]any{"tcpMptcp": true}}}},
		"explicit MPTCP":     {"protocol": "freedom", "streamSettings": map[string]any{"sockopt": map[string]any{"tcpMptcp": true}}},
		"xdns finalmask":     {"protocol": "freedom", "streamSettings": map[string]any{"finalmask": map[string]any{"udp": []any{map[string]any{"type": "xdns", "settings": map[string]any{"domain": "example.invalid"}}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			var native map[string]any
			json.Unmarshal(config(22001), &native)
			native["outbounds"] = []any{outbound}
			encoded, _ := json.Marshal(native)
			if err := managed.Validate(encoded, descriptor()); err == nil {
				t.Fatal("untested managed egress bypass accepted")
			}
		})
	}
	masked := strings.Replace(string(config(22001)), `"streamSettings":{`, `"streamSettings":{"finalmask":{"udp":[{"type":"xdns","settings":{"domain":"example.invalid"}}]},`, 1)
	if err := managed.Validate([]byte(masked), descriptor()); err == nil {
		t.Fatal("untested entry transport mask accepted")
	}
}

func TestRuntimeReconstructionCreatesFreshExplicitCounterEpoch(t *testing.T) {
	first, err := managed.New(config(22001), descriptor(), newLeaseService(0))
	if err != nil {
		t.Fatal(err)
	}
	before := first.Snapshot()
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := managed.New(config(22001), descriptor(), newLeaseService(0))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	after := second.Snapshot()
	if before.CounterEpoch == "" || after.CounterEpoch == "" || before.CounterEpoch == after.CounterEpoch {
		t.Fatal("restart reused runtime epoch")
	}
	if len(before.Counters) != 1 || len(after.Counters) != 1 {
		t.Fatal("missing initial counter evidence")
	}
	if before.Counters[0].CounterEpoch == after.Counters[0].CounterEpoch || after.Counters[0].CounterEpoch == "" {
		t.Fatal("restart reused binding counter epoch")
	}
	if before.Counters[0].CumulativeBytes != 0 || after.Counters[0].CumulativeBytes != 0 {
		t.Fatal("new runtime did not expose genuine zero baseline")
	}
}

// Certificate pinning is not a managed capability. The pinned native base has
// GO-2026-6651; do not let hand-authored TLS settings opt into that verifier.
func TestManagedRejectsCertificatePinningBeforeNativeConstruction(t *testing.T) {
	for _, direction := range []string{"inbounds", "outbounds"} {
		for _, field := range []string{"pinnedPeerCertSha256", "PinnedPeerCertSha256"} {
			for _, value := range []any{strings.Repeat("ab", 32), "", nil} {
				t.Run(fmt.Sprintf("%s/%s/%v", direction, field, value), func(t *testing.T) {
					var native map[string]any
					if err := json.Unmarshal(config(22001), &native); err != nil {
						t.Fatal(err)
					}
					endpoint := native[direction].([]any)[0].(map[string]any)
					endpoint["streamSettings"] = map[string]any{"network": "tcp", "security": "tls", "tlsSettings": map[string]any{field: value}}
					encoded, err := json.Marshal(native)
					if err != nil {
						t.Fatal(err)
					}
					if err := managed.Validate(encoded, descriptor()); err == nil || !strings.Contains(err.Error(), "certificate pinning") {
						t.Fatalf("expected explicit unsupported certificate pinning error, got %v", err)
					}
					runtime, err := managed.New(encoded, descriptor(), newLeaseService(0))
					if runtime != nil {
						runtime.Close()
						t.Fatal("pinning constructed a runtime")
					}
					if err == nil || !strings.Contains(err.Error(), "certificate pinning") {
						t.Fatalf("New did not reject unsupported pinning: %v", err)
					}
				})
			}
		}
	}
}

func TestManagedRejectsAdvisoryTransportAndDynamicAPIPaths(t *testing.T) {
	for _, network := range []string{"hysteria", "masque"} {
		for _, direction := range []string{"inbounds", "outbounds"} {
			if direction == "outbounds" && network == "masque" {
				continue
			}
			t.Run(direction+"/"+network, func(t *testing.T) {
				var native map[string]any
				json.Unmarshal(config(22001), &native)
				endpoint := native[direction].([]any)[0].(map[string]any)
				endpoint["streamSettings"] = map[string]any{"network": network, "security": "tls"}
				encoded, _ := json.Marshal(native)
				if err := managed.Validate(encoded, descriptor()); err == nil {
					t.Fatal("unsupported transport accepted")
				}
			})
		}
	}
	for _, field := range []string{"api", "reverse", "fakedns"} {
		t.Run(field, func(t *testing.T) {
			var native map[string]any
			json.Unmarshal(config(22001), &native)
			native[field] = map[string]any{}
			encoded, _ := json.Marshal(native)
			if err := managed.Validate(encoded, descriptor()); err == nil {
				t.Fatal("dynamic API accepted")
			}
		})
	}
}

func TestIndependentPinDecoderMatrix(t *testing.T) {
	pin := `"pinnedPeerCertSha256":"` + strings.Repeat("ab", 32) + `"`
	for _, direction := range []string{"inbounds", "outbounds"} {
		for name, stream := range map[string]string{
			"ordinary":              `"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"example.invalid"}}`,
			"pin":                   `"streamSettings":{"security":"tls","tlsSettings":{` + pin + `}}`,
			"pin then empty object": `"streamSettings":{"security":"tls","tlsSettings":{` + pin + `},"tlsSettings":{}}`,
			"empty object then pin": `"streamSettings":{"security":"tls","tlsSettings":{},"tlsSettings":{` + pin + `}}`,
			"pin then null":         `"streamSettings":{"security":"tls","tlsSettings":{` + pin + `,"pinnedPeerCertSha256":null}}`,
			"pin then empty":        `"streamSettings":{"security":"tls","tlsSettings":{` + pin + `,"pinnedPeerCertSha256":""}}`,
			"stream merge":          `"streamSettings":{"security":"tls","tlsSettings":{` + pin + `}},"streamSettings":{}`,
			"null stream":           `"streamSettings":{"security":"tls","tlsSettings":{` + pin + `}},"streamSettings":null`,
			"null TLS":              `"streamSettings":{"security":"tls","tlsSettings":{` + pin + `},"tlsSettings":null}`,
			"fold":                  `"STREAMSETTINGS":{"security":"tls","TLSSETTINGS":{"PINNEDPEERCERTSHA256":"` + strings.Repeat("ab", 32) + `"}}`,
			"escaped":               `"streamSettings":{"security":"tls","tlsSettings":{"\u0070innedPeerCertSha256":"` + strings.Repeat("ab", 32) + `"}}`,
			"unicode fold":          `"streamSettings":{"security":"tls","tlsSettings":{"pinnedPeerCertſha256":"` + strings.Repeat("ab", 32) + `"}}`,
		} {
			t.Run(direction+"/"+name, func(t *testing.T) {
				native := string(config(22001))
				if direction == "inbounds" {
					native = strings.Replace(native, `"streamSettings":{"network":"tcp","security":"none"}`, stream, 1)
				} else {
					native = strings.Replace(native, `"protocol":"freedom"`, `"protocol":"freedom",`+stream, 1)
				}
				var parsed conf.Config
				if err := json.Unmarshal([]byte(native), &parsed); err != nil {
					t.Fatal(err)
				}
				st := parsed.InboundConfigs[0].StreamSetting
				if direction == "outbounds" {
					st = parsed.OutboundConfigs[0].StreamSetting
				}
				livePin := st != nil && st.TLSSettings != nil && st.TLSSettings.PinnedPeerCertSha256 != ""
				err := managed.Validate([]byte(native), descriptor())
				if name == "ordinary" {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				dupKeyCase := name == "pin then empty object" || name == "empty object then pin" || name == "pin then null" || name == "pin then empty" || name == "stream merge" || name == "null stream" || name == "null TLS"
				if dupKeyCase {
					if err == nil || !strings.Contains(err.Error(), "duplicate or case-variant JSON key") {
						t.Fatalf("livePin=%v, expected duplicate key rejection, got %v", livePin, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "certificate pinning") {
					t.Fatalf("livePin=%v, expected pin rejection, got %v", livePin, err)
				}
				r, err := managed.New([]byte(native), descriptor(), newLeaseService(0))
				if r != nil {
					r.Close()
					t.Fatal("constructed runtime")
				}
				if err == nil {
					t.Fatal("New accepted")
				}
				t.Logf("native live pin=%v; both public seams rejected", livePin)
			})
		}
	}
	for _, suffix := range []string{` {}`, ` null`, ` garbage`} {
		if managed.Validate(append(config(22001), suffix...), descriptor()) == nil {
			t.Fatal("trailing JSON accepted")
		}
	}
}

func TestRejectsEmptyAccountPasswordForSocksAndHTTP(t *testing.T) {
	for _, tc := range []struct {
		name     string
		protocol string
		settings string
	}{
		{"socks", "socks", `{"auth":"password","udp":false,"accounts":[{"user":"alice","pass":""}]}`},
		{"http", "http", `{"allowTransparent":false,"accounts":[{"user":"alice","pass":""}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{
				"inbounds":[{"tag":"entry","listen":"127.0.0.1","port":22001,"protocol":"` + tc.protocol + `","settings":` + tc.settings + `,"streamSettings":{"network":"tcp","security":"none"}}],
				"outbounds":[{"tag":"direct","protocol":"freedom"}],
				"routing":{"rules":[{"type":"field","inboundTag":["entry"],"user":["alice"],"outboundTag":"direct"}]}
			}`)
			err := managed.Validate(raw, descriptor())
			if err == nil || !strings.Contains(err.Error(), "requires password") {
				t.Fatalf("expected empty password rejection for %s, got %v", tc.protocol, err)
			}
		})
	}
}

func TestRejectsDuplicateAndCaseVariantJSONKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{
			name: "top-level case-variant",
			raw:  strings.Replace(string(config(22001)), `"outbounds":`, `"Outbounds":[],"outbounds":`, 1),
		},
		{
			name: "nested case-variant",
			raw:  strings.Replace(string(config(22001)), `"protocol":"freedom"`, `"protocol":"freedom","Protocol":"blackhole"`, 1),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := managed.Validate([]byte(tc.raw), descriptor())
			if err == nil || !strings.Contains(err.Error(), "duplicate or case-variant JSON key") {
				t.Fatalf("expected duplicate/case-variant key rejection, got %v", err)
			}
		})
	}
}

func TestRejectsExcessiveJSONNestingDepth(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{
			name: "nested-arrays",
			raw:  `{"a":` + strings.Repeat("[", 130) + strings.Repeat("]", 130) + `}`,
		},
		{
			name: "nested-objects",
			raw:  strings.Repeat(`{"a":`, 130) + `1` + strings.Repeat(`}`, 130),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := managed.Validate([]byte(tc.raw), descriptor())
			if err == nil || !strings.Contains(err.Error(), "nesting depth exceeds limit") {
				t.Fatalf("expected nesting depth rejection, got %v", err)
			}
		})
	}
}

func TestValidateXrayLogTargets(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, allowed := range []string{"", "none", "stdout", "stderr"} {
		t.Run("allowed_"+allowed, func(t *testing.T) {
			var doc map[string]any
			if err := json.Unmarshal(config(22011), &doc); err != nil {
				t.Fatal(err)
			}
			doc["log"] = map[string]any{"loglevel": "warning", "access": allowed, "error": allowed}
			raw, _ := json.Marshal(doc)
			if err := managed.Validate(raw, descriptor()); err != nil {
				t.Fatalf("expected log target %q to be allowed, got %v", allowed, err)
			}
		})
	}
	for _, tc := range []struct {
		name  string
		field string
		val   string
	}{
		{"access file", "access", "/tmp/xray-access.log"},
		{"error file", "error", "/tmp/xray-error.log"},
		{"relative path", "access", "access.log"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc map[string]any
			if err := json.Unmarshal(config(22012), &doc); err != nil {
				t.Fatal(err)
			}
			doc["log"] = map[string]any{"loglevel": "warning", tc.field: tc.val}
			raw, _ := json.Marshal(doc)
			if err := managed.Validate(raw, descriptor()); err == nil {
				t.Fatalf("expected log.%s=%q to be rejected", tc.field, tc.val)
			}
		})
	}
}

func TestManagedRejectsTransportLevelAcceptProxyProtocol(t *testing.T) {
	cases := []struct {
		name           string
		streamSettings map[string]any
	}{
		{
			name: "tcpSettings",
			streamSettings: map[string]any{
				"network":     "tcp",
				"security":    "none",
				"tcpSettings": map[string]any{"acceptProxyProtocol": true},
			},
		},
		{
			name: "rawSettings",
			streamSettings: map[string]any{
				"network":     "raw",
				"security":    "none",
				"rawSettings": map[string]any{"acceptProxyProtocol": true},
			},
		},
		{
			name: "wsSettings",
			streamSettings: map[string]any{
				"network":    "ws",
				"security":   "none",
				"wsSettings": map[string]any{"path": "/ws", "acceptProxyProtocol": true},
			},
		},
		{
			name: "httpupgradeSettings",
			streamSettings: map[string]any{
				"network":             "httpupgrade",
				"security":            "none",
				"httpupgradeSettings": map[string]any{"path": "/up", "acceptProxyProtocol": true},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var doc map[string]any
			if err := json.Unmarshal(config(22015), &doc); err != nil {
				t.Fatal(err)
			}
			doc["inbounds"].([]any)[0].(map[string]any)["streamSettings"] = tc.streamSettings
			raw, _ := json.Marshal(doc)
			if err := managed.Validate(raw, descriptor()); err == nil {
				t.Fatalf("expected %s acceptProxyProtocol=true to be rejected", tc.name)
			}
		})
	}
}
