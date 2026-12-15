package managedsingbox

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/option"
	"routeweaver/internal/entrypolicy"
)

func baseDescriptor(bindings ...entrypolicy.Binding) entrypolicy.Descriptor {
	if len(bindings) == 0 {
		bindings = []entrypolicy.Binding{{
			SubjectID:         "sub_alice",
			AccountID:         "acct_alice",
			RouteID:           "route_a",
			EntryID:           "entry-1",
			InboundTag:        "entry-1",
			CredentialVersion: "cv1",
			PolicyRevision:    "pr1",
			CycleID:           "cy1",
		}}
	}
	return entrypolicy.Descriptor{
		SchemaVersion:  entrypolicy.SchemaVersion,
		AdapterID:      AdapterID,
		RuntimeVersion: Version,
		CoreVersion:    CoreVersion,
		Bindings:       bindings,
	}
}

func TestConfigValidationAllowsAllTwelveProtocolsAndShadowTLS(t *testing.T) {
	protocols := []struct {
		name    string
		inbound map[string]any
		extra   map[string]any
	}{
		{"vless", map[string]any{"type": "vless", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10001, "users": []any{map[string]any{"name": "sub_alice", "uuid": "00000000-0000-4000-8000-000000000001"}}}, nil},
		{"vmess", map[string]any{"type": "vmess", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10002, "users": []any{map[string]any{"name": "sub_alice", "uuid": "00000000-0000-4000-8000-000000000001"}}}, nil},
		{"trojan", map[string]any{"type": "trojan", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10003, "users": []any{map[string]any{"name": "sub_alice", "password": "secret"}}}, nil},
		{"shadowsocks", map[string]any{"type": "shadowsocks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10004, "method": "2022-blake3-aes-128-gcm", "password": base64.StdEncoding.EncodeToString(make([]byte, 16)), "users": []any{map[string]any{"name": "sub_alice", "password": base64.StdEncoding.EncodeToString(make([]byte, 16))}}}, nil},
		{"hysteria", map[string]any{"type": "hysteria", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10005, "up_mbps": 100, "down_mbps": 100, "users": []any{map[string]any{"name": "sub_alice", "auth_str": "pw"}}}, nil},
		{"hysteria2", map[string]any{"type": "hysteria2", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10006, "users": []any{map[string]any{"name": "sub_alice", "password": "pw"}}}, nil},
		{"anytls", map[string]any{"type": "anytls", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10007, "users": []any{map[string]any{"name": "sub_alice", "password": "pw"}}}, nil},
		{"tuic", map[string]any{"type": "tuic", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10008, "users": []any{map[string]any{"name": "sub_alice", "uuid": "00000000-0000-4000-8000-000000000001", "password": "pw"}}}, nil},
		{"socks", map[string]any{"type": "socks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10009, "users": []any{map[string]any{"username": "sub_alice", "password": "pw"}}}, nil},
		{"http", map[string]any{"type": "http", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10010, "users": []any{map[string]any{"username": "sub_alice", "password": "pw"}}}, nil},
		{"mixed", map[string]any{"type": "mixed", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10011, "users": []any{map[string]any{"username": "sub_alice", "password": "pw"}}}, nil},
		{"snell", map[string]any{"type": "snell", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10012, "users": []any{map[string]any{"name": "sub_alice", "password": "pw"}}}, nil},
		{"shadowtls-ss", map[string]any{"type": "shadowsocks", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10013, "method": "2022-blake3-aes-128-gcm", "password": base64.StdEncoding.EncodeToString(make([]byte, 16)), "users": []any{map[string]any{"name": "sub_alice", "password": base64.StdEncoding.EncodeToString(make([]byte, 16))}}}, map[string]any{"type": "shadowtls", "tag": "entry-1~shadowtls", "listen": "127.0.0.1", "listen_port": 10014, "version": 3, "detour": "entry-1"}},
	}

	d := baseDescriptor()
	for _, tc := range protocols {
		t.Run(tc.name, func(t *testing.T) {
			inbounds := []any{tc.inbound}
			if tc.extra != nil {
				inbounds = append(inbounds, tc.extra)
			}
			doc := map[string]any{
				"inbounds":  inbounds,
				"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
				"route": map[string]any{
					"rules": []any{
						map[string]any{"inbound": []string{"entry-1"}, "action": "sniff"},
						map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "rw-direct"},
						map[string]any{"inbound": []string{"entry-1"}, "action": "reject"},
					},
				},
			}
			raw, _ := json.Marshal(doc)
			parsed, err := parseAndValidate(raw, d)
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
			if parsed.routeOutbounds["entry-1\x00route_a"] != "rw-direct" {
				t.Fatalf("expected mapped route outbound rw-direct, got %#v", parsed.routeOutbounds)
			}
		})
	}
}

func TestConfigValidationRejections(t *testing.T) {
	validDoc := func() map[string]any {
		return map[string]any{
			"inbounds": []any{map[string]any{
				"type": "vless", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10001,
				"users": []any{map[string]any{"name": "sub_alice", "uuid": "00000000-0000-4000-8000-000000000001"}},
			}},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
			"route":     map[string]any{"rules": []any{map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "rw-direct"}}},
		}
	}

	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"v2ray-api", func(doc map[string]any) { doc["experimental"] = map[string]any{"v2ray_api": map[string]any{}} }, "v2ray_api"},
		{"mptcp", func(doc map[string]any) { doc["outbounds"].([]any)[0].(map[string]any)["tcp_multi_path"] = true }, "tcp_multi_path"},
		{"direct-override-addr", func(doc map[string]any) { doc["outbounds"].([]any)[0].(map[string]any)["override_address"] = "1.2.3.4" }, "override_address"},
		{"naive-rejected", func(doc map[string]any) { doc["inbounds"].([]any)[0].(map[string]any)["type"] = "naive" }, "unsupported"},
		{"openvpn-rejected", func(doc map[string]any) { doc["inbounds"].([]any)[0].(map[string]any)["type"] = "openvpn" }, "unsupported"},
		{"ss-relay-rejected", func(doc map[string]any) {
			in := doc["inbounds"].([]any)[0].(map[string]any)
			in["type"] = "shadowsocks"
			in["destinations"] = []any{map[string]any{"name": "relay", "server": "127.0.0.1", "server_port": 80}}
		}, "destinations"},
		{"http-transport-rejected", func(doc map[string]any) {
			doc["inbounds"].([]any)[0].(map[string]any)["transport"] = map[string]any{"type": "http"}
		}, "http/grpc"},
		{"grpc-transport-rejected", func(doc map[string]any) {
			doc["inbounds"].([]any)[0].(map[string]any)["transport"] = map[string]any{"type": "grpc"}
		}, "http/grpc"},
		{"ws-multiplex-rejected", func(doc map[string]any) {
			in := doc["inbounds"].([]any)[0].(map[string]any)
			in["transport"] = map[string]any{"type": "ws"}
			in["multiplex"] = map[string]any{"enabled": true}
		}, "multiplex"},
		{"rule-override-destination", func(doc map[string]any) {
			doc["route"].(map[string]any)["rules"] = append(doc["route"].(map[string]any)["rules"].([]any), map[string]any{"action": "sniff", "override_destination": true})
		}, "override_destination"},
		{"rule-resolve-action", func(doc map[string]any) {
			doc["route"].(map[string]any)["rules"] = append(doc["route"].(map[string]any)["rules"].([]any), map[string]any{"action": "resolve"})
		}, "resolve"},
		{"bad-authenticated-tag-tilde", func(doc map[string]any) {
			doc["inbounds"].([]any)[0].(map[string]any)["tag"] = "entry~1"
		}, "unique valid tag"},
		{"bad-shadowtls-detour", func(doc map[string]any) {
			doc["inbounds"] = append(doc["inbounds"].([]any), map[string]any{"type": "shadowtls", "tag": "bad-stls", "detour": "missing"})
		}, "detour"},
		{"unmapped-user", func(doc map[string]any) {
			in := doc["inbounds"].([]any)[0].(map[string]any)
			in["users"] = append(in["users"].([]any), map[string]any{"name": "rogue", "uuid": "00000000-0000-4000-8000-000000000009"})
		}, "missing from entry policy"},
		{"logical-and-unknown-user", func(doc map[string]any) {
			rules := doc["route"].(map[string]any)["rules"].([]any)
			doc["route"].(map[string]any)["rules"] = append([]any{map[string]any{
				"type": "logical", "mode": "and", "action": "reject",
				"rules": []any{
					map[string]any{"inbound": []string{"entry-1"}},
					map[string]any{"auth_user": []string{"sub_missing"}},
					map[string]any{"network": []string{"tcp"}},
				},
			}}, rules...)
		}, "unknown principal"},
	}

	d := baseDescriptor()
	t.Run("logical-and-conditional-reject-allowed-alongside-principal-route", func(t *testing.T) {
		doc := validDoc()
		rules := doc["route"].(map[string]any)["rules"].([]any)
		doc["route"].(map[string]any)["rules"] = append([]any{map[string]any{
			"type": "logical", "mode": "and", "action": "reject",
			"rules": []any{
				map[string]any{"inbound": []string{"entry-1"}},
				map[string]any{"type": "logical", "mode": "and", "rules": []any{
					map[string]any{"auth_user": []string{"sub_alice"}},
					map[string]any{"network": []string{"tcp"}},
				}},
			},
		}}, rules...)
		raw, _ := json.Marshal(doc)
		parsed, err := parseAndValidate(raw, d)
		if err != nil {
			t.Fatalf("unexpected error for conditional logical reject: %v", err)
		}
		if parsed.routeOutbounds["entry-1\x00route_a"] != "rw-direct" {
			t.Fatalf("conditional reject overwrote route outbound: %#v", parsed.routeOutbounds)
		}
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := validDoc()
			tc.mutate(doc)
			raw, _ := json.Marshal(doc)
			err := Validate(raw, d)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestConfigValidationDuplicateCaseVariantAndCompiledOptions(t *testing.T) {
	d := baseDescriptor()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "duplicate-key",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "duplicate or case-variant JSON key",
		},
		{
			name: "case-variant-duplicate-key",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"transport":{"type":"ws","Type":"http"},"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "duplicate or case-variant JSON key",
		},
		{
			name: "clash-api-lowercase",
			raw:  `{"experimental":{"clash_api":{"external_controller":"127.0.0.1:9090"}},"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "clash_api",
		},
		{
			name: "clash-api-mixed-case",
			raw:  `{"Experimental":{"Clash_API":{"external_controller":"127.0.0.1:9090"}},"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "clash_api",
		},
		{
			name: "mixed-case-http-transport",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"Transport":{"type":"http"},"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "http/grpc",
		},
		{
			name: "mixed-case-ws-multiplex",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"Transport":{"type":"ws"},"Multiplex":{"Enabled":true},"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "multiplex",
		},
		{
			name: "mixed-case-tcp-multi-path",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct","TCP_Multi_Path":true}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "tcp_multi_path",
		},
		{
			name: "mixed-case-route-override-address",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"action":"route-options","Override_Address":"1.2.3.4"},{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "override_address",
		},
		{
			name: "mixed-case-resolve-action",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"Route":{"rules":[{"action":"resolve"},{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "resolve",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate([]byte(tc.raw), d)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestConfigValidationForbidsServicesMixedCaseRouteBypassAndDeepNesting(t *testing.T) {
	d := baseDescriptor()

	t.Run("compiled-options-forbids-services", func(t *testing.T) {
		err := validateCompiledOptions(option.Options{
			Services: []option.Service{{Type: "resolved", Tag: "dns-svc"}},
		})
		if err == nil || !strings.Contains(err.Error(), "top-level services") {
			t.Fatalf("expected top-level services rejection, got %v", err)
		}
	})

	rejectCases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "top-level-services-lowercase",
			raw:  `{"services":[{"type":"resolved","tag":"dns-svc","listen":"127.0.0.1","listen_port":5353}],"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "top-level services",
		},
		{
			name: "top-level-services-mixed-case",
			raw:  `{"Services":[{"type":"resolved","tag":"dns-svc","listen":"127.0.0.1","listen_port":5353}],"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "top-level services",
		},
		{
			name: "top-level-services-unicode-fold",
			raw:  `{"ſervices":[{"type":"resolved","tag":"dns-svc","listen":"127.0.0.1","listen_port":5353}],"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"route":{"rules":[{"inbound":["entry-1"],"auth_user":["sub_alice"],"action":"route","outbound":"rw-direct"}]}}`,
			want: "top-level services",
		},
		{
			name: "mixed-case-route-unknown-principal",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"Route":{"Rules":[{"Inbound":["entry-1"],"Auth_User":["sub_missing"],"Action":"route","Outbound":"rw-direct"}]}}`,
			want: "unknown principal",
		},
		{
			name: "mixed-case-route-duplicate-principal",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"Route":{"Rules":[{"Inbound":["entry-1"],"Auth_User":["sub_alice"],"Action":"route","Outbound":"rw-direct"},{"Inbound":["entry-1"],"Auth_User":["sub_alice"],"Action":"route","Outbound":"rw-direct"}]}}`,
			want: "duplicates principal rule",
		},
		{
			name: "unicode-fold-rules-unknown-principal",
			raw:  `{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"Route":{"ruleſ":[{"Inbound":["entry-1"],"Auth_User":["sub_missing"],"Action":"route","Outbound":"rw-direct"}]}}`,
			want: "unknown principal",
		},
		{
			name: "deeply-nested-json-array",
			raw:  `{"a":` + strings.Repeat("[", 130) + strings.Repeat("]", 130) + `}`,
			want: "nesting depth exceeds limit",
		},
		{
			name: "deeply-nested-json-object",
			raw:  strings.Repeat(`{"a":`, 130) + `1` + strings.Repeat(`}`, 130),
			want: "nesting depth exceeds limit",
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate([]byte(tc.raw), d)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}

	t.Run("mixed-case-route-populates-route-outbounds", func(t *testing.T) {
		raw := []byte(`{"inbounds":[{"type":"vless","tag":"entry-1","listen":"127.0.0.1","listen_port":10001,"users":[{"name":"sub_alice","uuid":"00000000-0000-4000-8000-000000000001"}]}],"outbounds":[{"type":"direct","tag":"rw-direct"}],"Route":{"Rules":[{"Inbound":["entry-1"],"Auth_User":["sub_alice"],"Action":"route","Outbound":"rw-direct"}]}}`)
		parsed, err := parseAndValidate(raw, d)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if parsed.routeOutbounds["entry-1\x00route_a"] != "rw-direct" {
			t.Fatalf("expected mapped route outbound rw-direct, got %#v", parsed.routeOutbounds)
		}
	})
}

func TestRouteOutboundsDisabledWhenShadowedOrPartiallyCovered(t *testing.T) {
	twoBindings := baseDescriptor(
		entrypolicy.Binding{
			SubjectID: "sub_alice", AccountID: "acct_alice", RouteID: "route_a",
			EntryID: "entry-1", InboundTag: "entry-1", CredentialVersion: "cv1", PolicyRevision: "pr1", CycleID: "cy1",
		},
		entrypolicy.Binding{
			SubjectID: "sub_bob", AccountID: "acct_bob", RouteID: "route_a",
			EntryID: "entry-1", InboundTag: "entry-1", CredentialVersion: "cv1", PolicyRevision: "pr1", CycleID: "cy1",
		},
	)

	t.Run("unauthenticated-generic-rule-before-principal-disables-route-outbounds", func(t *testing.T) {
		doc := map[string]any{
			"inbounds": []any{map[string]any{
				"type": "vless", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10001,
				"users": []any{
					map[string]any{"name": "sub_alice", "uuid": "00000000-0000-4000-8000-000000000001"},
					map[string]any{"name": "sub_bob", "uuid": "00000000-0000-4000-8000-000000000002"},
				},
			}},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
			"route": map[string]any{
				"rules": []any{
					map[string]any{"inbound": []string{"entry-1"}, "domain_suffix": []string{".example"}, "action": "route", "outbound": "rw-direct"},
					map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "rw-direct"},
					map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_bob"}, "action": "route", "outbound": "rw-direct"},
				},
			},
		}
		raw, _ := json.Marshal(doc)
		parsed, err := parseAndValidate(raw, twoBindings)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(parsed.routeOutbounds) != 0 {
			t.Fatalf("expected shadowed principal rules to disable routeOutbounds, got %#v", parsed.routeOutbounds)
		}
	})

	t.Run("partial-binding-coverage-disables-route-outbounds", func(t *testing.T) {
		doc := map[string]any{
			"inbounds": []any{map[string]any{
				"type": "vless", "tag": "entry-1", "listen": "127.0.0.1", "listen_port": 10001,
				"users": []any{
					map[string]any{"name": "sub_alice", "uuid": "00000000-0000-4000-8000-000000000001"},
					map[string]any{"name": "sub_bob", "uuid": "00000000-0000-4000-8000-000000000002"},
				},
			}},
			"outbounds": []any{map[string]any{"type": "direct", "tag": "rw-direct"}},
			"route": map[string]any{
				"rules": []any{
					map[string]any{"inbound": []string{"entry-1"}, "auth_user": []string{"sub_alice"}, "action": "route", "outbound": "rw-direct"},
				},
			},
		}
		raw, _ := json.Marshal(doc)
		parsed, err := parseAndValidate(raw, twoBindings)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(parsed.routeOutbounds) != 0 {
			t.Fatalf("expected partial binding coverage to disable routeOutbounds, got %#v", parsed.routeOutbounds)
		}
	})
}
