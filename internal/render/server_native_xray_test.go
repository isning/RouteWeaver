package render_test

import (
	"encoding/json"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func managedXrayOverrideProgram(protocol string) domain.ServerProgram {
	p := principalProgram(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	p.Listener.Authentication = "principals"
	p.Listener.Connection.Protocol = protocol
	switch protocol {
	case "trojan":
		p.Listener.Connection.UUID = ""
		p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
		p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem"}
		p.Principals[0].Credential = domain.PrincipalCredential{Password: "pw-1"}
		p.Principals[1].Credential = domain.PrincipalCredential{Password: "pw-2"}
	case "socks", "http":
		p.Listener.Connection.UUID = ""
		p.Principals[0].Credential = domain.PrincipalCredential{Username: p.Principals[0].SubjectID, Password: "pw-1"}
		p.Principals[1].Credential = domain.PrincipalCredential{Username: p.Principals[1].SubjectID, Password: "pw-2"}
	case "shadowsocks":
		p.Listener.Connection.UUID = ""
		p.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
		p.Listener.Connection.Password = "AAAAAAAAAAAAAAAAAAAAAA=="
		p.Principals[0].Credential = domain.PrincipalCredential{Password: "BBBBBBBBBBBBBBBBBBBBBB=="}
		p.Principals[1].Credential = domain.PrincipalCredential{Password: "CCCCCCCCCCCCCCCCCCCCCC=="}
	}
	return p
}

func TestServerXrayNativeOverrideValidationAndMerge(t *testing.T) {
	t.Run("core-save-and-multi-listener-render", func(t *testing.T) {
		instance := domain.CoreInstance{
			ID:        "core-mx",
			HostID:    "host-1",
			AdapterID: render.ServerAdapterManagedXray,
			Version:   render.ManagedXrayVersion,
			DNSUpstream: domain.CoreDNSUpstream{
				Address:   "192.0.2.53",
				Transport: "udp",
			},
			NativeOverride: &domain.NativeServerOverride{
				SchemaVersion: "1",
				RuleMode:      "prepend",
				Content: `{
					"log": {"loglevel": "debug"},
					"policy": {"levels": {"0": {"handshake": 4}}},
					"dns": {"servers": ["198.51.100.53"]},
					"outbounds": [
						{"tag": "custom-hop", "protocol": "socks", "settings": {"servers": [{"address": "198.51.100.9", "port": 1080}]}, "streamSettings": {"sockopt": {"mark": 200}}},
						{"tag": "custom-exit", "protocol": "vless", "settings": {"vnext": [{"address": "198.51.100.10", "port": 443, "users": [{"id": "00000000-0000-4000-8000-000000000099", "encryption": "none"}]}]}, "streamSettings": {"network": "raw", "security": "none", "sockopt": {"dialerProxy": "custom-hop"}}}
					],
					"routing": {
						"domainStrategy": "IPIfNonMatch",
						"rules": [{"type": "field", "domain": ["domain:direct.example"], "outboundTag": "custom-exit"}]
					}
				}`,
			},
		}
		if err := render.ValidateCoreSettings(instance); err != nil {
			t.Fatalf("expected valid managed-xray native override, got %v", err)
		}

		p1 := managedXrayOverrideProgram("vless")
		p1.Instance = instance
		p1.Listener.ID = "entry-a"
		p1.Listener.InstanceID = instance.ID
		p1.Listener.Connection.Port = 19101

		p2 := managedXrayOverrideProgram("socks")
		p2.Instance = instance
		p2.Listener.ID = "entry-b"
		p2.Listener.InstanceID = instance.ID
		p2.Listener.Connection.Port = 19102
		p2.Principals[0].SubjectID = "sub_carol_opaque"
		p2.Principals[0].AccountID = "carol"
		p2.Principals[0].Credential = domain.PrincipalCredential{Username: "sub_carol_opaque", Password: "pw-3"}
		p2.Principals[1].SubjectID = "sub_dave_opaque"
		p2.Principals[1].AccountID = "dave"
		p2.Principals[1].Credential = domain.PrincipalCredential{Username: "sub_dave_opaque", Password: "pw-4"}

		for _, programs := range [][]domain.ServerProgram{{p1}, {p1, p2}} {
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "xray-native-merge",
				TopologyRevision: "r1",
				Programs:         programs,
			})
			if err != nil {
				t.Fatalf("render %d program(s) failed: %v", len(programs), err)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
				t.Fatal(err)
			}
			dnsObj := doc["dns"].(map[string]any)
			if dnsObj["tag"] != "rw:dns-upstream" {
				t.Fatalf("lost system DNS tag: %#v", dnsObj)
			}
			servers := dnsObj["servers"].([]any)
			if len(servers) < 2 {
				t.Fatalf("expected preserved base DNS server plus custom server, got %#v", servers)
			}
			rules := doc["routing"].(map[string]any)["rules"].([]any)
			firstRule := rules[0].(map[string]any)
			if firstIn := firstRule["inboundTag"].([]any); len(firstIn) != 1 || firstIn[0] != "rw:dns-upstream" {
				t.Fatalf("system DNS rule was displaced from rule head: %#v", firstRule)
			}
		}
	})

	t.Run("rule-modes-preserve-mandatory-user-rules", func(t *testing.T) {
		for _, mode := range []string{"prepend", "append", "replace"} {
			t.Run(mode, func(t *testing.T) {
				p := managedXrayOverrideProgram("vless")
				p.Rules = []domain.PolicyRule{{
					ID:     "block-ads",
					Match:  domain.MatchExpression{Op: "domain", Value: "ads.example"},
					Action: domain.ActionRef{Kind: "reject"},
				}}
				p.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "192.0.2.53", Transport: "udp"}
				p.Instance.NativeOverride = &domain.NativeServerOverride{
					SchemaVersion: "1",
					RuleMode:      mode,
					Content: `{
						"outbounds": [{"tag": "custom-out", "protocol": "socks", "settings": {"servers": [{"address": "198.51.100.11", "port": 1080}]}}],
						"routing": {"rules": [{"type": "field", "domain": ["domain:custom.example"], "outboundTag": "custom-out"}]}
					}`,
				}
				artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
					SchemaVersion:    "1.0",
					ID:               "xray-rule-mode",
					TopologyRevision: "r1",
					Programs:         []domain.ServerProgram{p},
				})
				if err != nil {
					t.Fatalf("render failed: %v", err)
				}
				var doc map[string]any
				if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
					t.Fatal(err)
				}
				rules := doc["routing"].(map[string]any)["rules"].([]any)
				var seenSys, seenUserRule, seenAlice, seenDefault bool
				for i, raw := range rules {
					r := raw.(map[string]any)
					if i == 0 {
						if in, _ := r["inboundTag"].([]any); len(in) == 1 && in[0] == "rw:dns-upstream" {
							seenSys = true
						}
					}
					if users, ok := r["user"].([]any); ok && len(users) > 0 && users[0] == p.Principals[0].SubjectID {
						seenAlice = true
					}
					if r["outboundTag"] == "custom-out" {
						seenUserRule = true
					}
					if i == len(rules)-1 && r["user"] == nil && r["domain"] == nil {
						seenDefault = true
					}
				}
				if !seenSys || !seenUserRule || !seenAlice || !seenDefault {
					t.Fatalf("mode %s missing expected rules (sys=%v userRule=%v alice=%v default=%v): %#v", mode, seenSys, seenUserRule, seenAlice, seenDefault, rules)
				}
			})
		}
	})

	t.Run("rejections-and-secret-hygiene", func(t *testing.T) {
		secretToken := "secret-token-should-not-leak"
		cases := []struct {
			name     string
			override *domain.NativeServerOverride
			wantCode string
		}{
			{
				name:     "inbounds-protected",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"inbounds": [{"tag": "rogue", "protocol": "socks", "listen": "0.0.0.0", "port": 1080}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "api-protected",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"api": {"tag": "api", "services": ["StatsService"]}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "reverse-protected",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"reverse": {"portals": []}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "fakedns-protected",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"fakedns": [{"ipPool": "198.18.0.0/15", "poolSize": 255}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "stats-protected",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"stats": {}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "allow-insecure",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "trojan", "settings": {"password": "` + secretToken + `"}, "streamSettings": {"security": "tls", "tlsSettings": {"allowInsecure": true}}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "cert-pinning",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "trojan", "streamSettings": {"security": "tls", "tlsSettings": {"pinnedPeerCertSha256": "abc"}}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "ech-sockopt",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "trojan", "streamSettings": {"security": "tls", "tlsSettings": {"echSockopt": {"mark": 1}}}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "freedom-redirect",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "freedom", "settings": {"redirect": "127.0.0.1:8080"}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "proxy-settings",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "freedom", "proxySettings": {"tag": "rw-direct"}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "unsafe-sockopt-tproxy",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "socks", "streamSettings": {"sockopt": {"tproxy": "tproxy"}}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "unsafe-sockopt-accept-proxy",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "socks", "streamSettings": {"sockopt": {"acceptProxyProtocol": true}}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "disallowed-finalmask",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "vless", "streamSettings": {"finalmask": {"udp": [{"type": "xdns"}]}}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "unix-socket-target",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "out-1", "protocol": "vless", "streamSettings": {"realitySettings": {"target": "/var/run/secret.sock"}}}]}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "tag-collision",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "rw-direct", "protocol": "freedom"}]}`},
				wantCode: "SERVER_NATIVE_IDENTITY_CONFLICT",
			},
			{
				name:     "dialer-proxy-cycle",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "a", "protocol": "socks", "streamSettings": {"sockopt": {"dialerProxy": "b"}}}, {"tag": "b", "protocol": "socks", "streamSettings": {"sockopt": {"dialerProxy": "a"}}}]}`},
				wantCode: "SERVER_NATIVE_GROUP_CYCLE",
			},
			{
				name:     "dialer-proxy-direct-freedom",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"outbounds": [{"tag": "a", "protocol": "socks", "streamSettings": {"sockopt": {"dialerProxy": "rw-direct"}}}]}`},
				wantCode: "SERVER_NATIVE_REFERENCE",
			},
			{
				name:     "dns-tag-override",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"dns": {"tag": "custom-dns"}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
			{
				name:     "system-dns-inbound-hijack",
				override: &domain.NativeServerOverride{SchemaVersion: "1", Content: `{"routing": {"rules": [{"type": "field", "inboundTag": ["rw:dns-upstream"], "outboundTag": "rw-reject"}]}}`},
				wantCode: "SERVER_NATIVE_PROTECTED_FIELD",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := render.ValidateCoreSettings(domain.CoreInstance{
					ID:             "core-mx",
					HostID:         "host-1",
					AdapterID:      render.ServerAdapterManagedXray,
					Version:        render.ManagedXrayVersion,
					NativeOverride: tc.override,
				})
				if err == nil || !strings.Contains(err.Error(), tc.wantCode) {
					t.Fatalf("want error containing %s, got %v", tc.wantCode, err)
				}
				if strings.Contains(err.Error(), secretToken) {
					t.Fatalf("validation error leaked secret token: %v", err)
				}
			})
		}

		t.Run("dangling-outbound-reference-on-render", func(t *testing.T) {
			p := managedXrayOverrideProgram("vless")
			p.Instance.NativeOverride = &domain.NativeServerOverride{
				SchemaVersion: "1",
				Content:       `{"routing": {"rules": [{"type": "field", "domain": ["domain:x.example"], "outboundTag": "non-existent"}]}}`,
			}
			_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "xray-dangling-ref",
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p},
			})
			if err == nil || !strings.Contains(err.Error(), "SERVER_NATIVE_REFERENCE") {
				t.Fatalf("want SERVER_NATIVE_REFERENCE on render, got %v", err)
			}
		})
	})
}

func TestServerXrayNativeCaseInsensitiveAndNullDeletionAndMandatoryOrder(t *testing.T) {
	baseInstance := func(content string) domain.CoreInstance {
		return domain.CoreInstance{
			ID:        "core-ci",
			HostID:    "host-1",
			AdapterID: render.ServerAdapterManagedXray,
			Version:   render.ManagedXrayVersion,
			NativeOverride: &domain.NativeServerOverride{
				SchemaVersion: "1",
				RuleMode:      "prepend",
				Content:       content,
			},
		}
	}
	rejectCases := []struct {
		name     string
		content  string
		wantCode string
	}{
		{"null-top-level-dns", `{"dns": null}`, "SERVER_NATIVE_DELETE_CONFLICT"},
		{"null-nested-log", `{"log": {"loglevel": null}}`, "SERVER_NATIVE_DELETE_CONFLICT"},
		{"null-in-sockopt", `{"outbounds": [{"tag": "o1", "protocol": "socks", "streamSettings": {"sockopt": {"mark": null}}}]}`, "SERVER_NATIVE_DELETE_CONFLICT"},
		{"ci-allowInsecure", `{"outbounds": [{"tag": "o1", "protocol": "trojan", "streamSettings": {"tlsSettings": {"AllowInsecure": true}}}]}`, "SERVER_NATIVE_PROTECTED_FIELD"},
		{"ci-proxySettings", `{"outbounds": [{"tag": "o1", "protocol": "freedom", "PROXYSETTINGS": {"tag": "rw-direct"}}]}`, "SERVER_NATIVE_PROTECTED_FIELD"},
		{"ci-sockopt-tproxy", `{"outbounds": [{"tag": "o1", "protocol": "socks", "streamSettings": {"SockOpt": {"TPROXY": "tproxy"}}}]}`, "SERVER_NATIVE_PROTECTED_FIELD"},
		{"ci-finalmask-xdns", `{"outbounds": [{"tag": "o1", "protocol": "vless", "streamSettings": {"FinalMask": {"UDP": [{"TYPE": "xdns"}]}}}]}`, "SERVER_NATIVE_PROTECTED_FIELD"},
		{"ci-dialerProxy-freedom", `{"outbounds": [{"tag": "o1", "protocol": "socks", "StreamSettings": {"SockOpt": {"DIALERPROXY": "rw-direct"}}}]}`, "SERVER_NATIVE_REFERENCE"},
		{"ci-unsupported-protocol", `{"outbounds": [{"TAG": "o1", "PROTOCOL": "dokodemo-door"}]}`, "SERVER_NATIVE_PROTECTED_FIELD"},
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			err := render.ValidateCoreSettings(baseInstance(tc.content))
			if err == nil || !strings.Contains(err.Error(), tc.wantCode) {
				t.Fatalf("expected %s, got %v", tc.wantCode, err)
			}
		})
	}

	for _, mode := range []string{"prepend", "append", "replace"} {
		t.Run("mandatory-before-user-"+mode, func(t *testing.T) {
			p := managedXrayOverrideProgram("vless")
			p.Instance.NativeOverride = &domain.NativeServerOverride{
				SchemaVersion: "1",
				RuleMode:      mode,
				Content: `{
					"outbounds": [{"tag": "custom-out", "protocol": "socks", "settings": {"servers": [{"address": "198.51.100.11", "port": 1080}]}}],
					"routing": {"rules": [{"type": "field", "domain": ["domain:custom.example"], "outboundTag": "custom-out"}]}
				}`,
			}
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "xray-mandatory-order",
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p},
			})
			if err != nil {
				t.Fatalf("render failed: %v", err)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
				t.Fatal(err)
			}
			rules := doc["routing"].(map[string]any)["rules"].([]any)
			lastGuard, firstCatchAll, lastCatchAll, firstUser := -1, -1, -1, -1
			for i, raw := range rules {
				r := raw.(map[string]any)
				if r["user"] != nil {
					if r["outboundTag"] == "rw-reject" {
						lastGuard = i
					} else {
						if firstCatchAll == -1 {
							firstCatchAll = i
						}
						lastCatchAll = i
					}
				}
				if r["outboundTag"] == "custom-out" && firstUser == -1 {
					firstUser = i
				}
			}
			if lastGuard == -1 || firstCatchAll == -1 || firstUser == -1 || lastGuard >= firstUser {
				t.Fatalf("mode %s: expected mandatory guard rules before custom user rules (lastGuard=%d, firstUser=%d): %#v", mode, lastGuard, firstUser, rules)
			}
			if mode == "prepend" {
				if firstUser >= firstCatchAll {
					t.Fatalf("mode prepend: expected custom user rules before catch-all principal rules (firstUser=%d, firstCatchAll=%d): %#v", firstUser, firstCatchAll, rules)
				}
			} else if lastCatchAll >= firstUser {
				t.Fatalf("mode %s: expected catch-all principal rules before custom user rules (lastCatchAll=%d, firstUser=%d): %#v", mode, lastCatchAll, firstUser, rules)
			}
		})
	}
}

func TestServerXrayNativeDuplicateCIKeysAndCanonicalComposition(t *testing.T) {
	baseInstance := func(content string) domain.CoreInstance {
		return domain.CoreInstance{
			ID:        "core-ci-dup",
			HostID:    "host-1",
			AdapterID: render.ServerAdapterManagedXray,
			Version:   render.ManagedXrayVersion,
			NativeOverride: &domain.NativeServerOverride{
				SchemaVersion: "1",
				RuleMode:      "prepend",
				Content:       content,
			},
		}
	}

	dupCases := []struct {
		name    string
		content string
	}{
		{
			name:    "finalmask-type-and-TYPE",
			content: `{"outbounds": [{"tag": "o1", "protocol": "vless", "streamSettings": {"finalmask": {"udp": [{"type": "none", "TYPE": "xdns"}]}}}]}`,
		},
		{
			name:    "sockopt-dialerProxy-and-DIALERPROXY",
			content: `{"outbounds": [{"tag": "hop", "protocol": "socks"}, {"tag": "o1", "protocol": "socks", "streamSettings": {"sockopt": {"dialerProxy": "hop", "DIALERPROXY": "rw-direct"}}}]}`,
		},
		{
			name:    "routing-rules-and-RULES",
			content: `{"routing": {"rules": [], "RULES": []}}`,
		},
		{
			name:    "dns-servers-and-SERVERS",
			content: `{"dns": {"servers": ["198.51.100.53"], "SERVERS": ["198.51.100.54"]}}`,
		},
		{
			name:    "balancer-tag-and-TAG",
			content: `{"routing": {"balancers": [{"tag": "b1", "TAG": "b2", "selector": ["rw-"]}]}}`,
		},
	}
	for _, tc := range dupCases {
		t.Run("dup/"+tc.name, func(t *testing.T) {
			err := render.ValidateCoreSettings(baseInstance(tc.content))
			if err == nil || !strings.Contains(err.Error(), "SERVER_NATIVE_SYNTAX") {
				t.Fatalf("expected SERVER_NATIVE_SYNTAX for duplicate CI keys, got %v", err)
			}
		})
	}

	t.Run("ci-dns-servers-and-routing-rules-preserved-and-canonicalized", func(t *testing.T) {
		p := managedXrayOverrideProgram("vless")
		p.Instance.DNSUpstream = domain.CoreDNSUpstream{Address: "192.0.2.53", Transport: "udp"}
		p.Instance.NativeOverride = &domain.NativeServerOverride{
			SchemaVersion: "1",
			RuleMode:      "replace",
			Content: `{
				"dns": {"SERVERS": ["198.51.100.53"]},
				"outbounds": [{"tag": "custom-out", "protocol": "socks", "settings": {"servers": [{"address": "198.51.100.11", "port": 1080}]}}],
				"routing": {
					"BALANCERS": [{"TAG": "b1", "SELECTOR": ["custom-out"], "FALLBACKTAG": "custom-out"}],
					"RULES": [{"type": "field", "domain": ["domain:custom.example"], "BALANCERTAG": "b1"}]
				}
			}`,
		}
		artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
			SchemaVersion:    "1.0",
			ID:               "xray-ci-canonical",
			TopologyRevision: "r1",
			Programs:         []domain.ServerProgram{p},
		})
		if err != nil {
			t.Fatalf("render failed: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(artifacts[0].Content), &doc); err != nil {
			t.Fatal(err)
		}
		dnsObj := doc["dns"].(map[string]any)
		if _, hasUpper := dnsObj["SERVERS"]; hasUpper {
			t.Fatalf("expected SERVERS to be canonicalized to servers: %#v", dnsObj)
		}
		if servers, _ := dnsObj["servers"].([]any); len(servers) < 2 {
			t.Fatalf("expected base and custom DNS servers combined, got %#v", servers)
		}
		routing := doc["routing"].(map[string]any)
		if _, hasUpper := routing["RULES"]; hasUpper {
			t.Fatalf("expected RULES to be canonicalized to rules: %#v", routing)
		}
		if _, hasUpper := routing["BALANCERS"]; hasUpper {
			t.Fatalf("expected BALANCERS to be canonicalized to balancers: %#v", routing)
		}
		rules := routing["rules"].([]any)
		var seenSys, seenMandatoryUser, seenCustom bool
		for _, raw := range rules {
			r := raw.(map[string]any)
			if in, _ := r["inboundTag"].([]any); len(in) == 1 && in[0] == "rw:dns-upstream" {
				seenSys = true
			}
			if u, _ := r["user"].([]any); len(u) > 0 {
				seenMandatoryUser = true
			}
			if r["BALANCERTAG"] == "b1" {
				seenCustom = true
			}
		}
		if !seenSys || !seenMandatoryUser || !seenCustom {
			t.Fatalf("expected system DNS, mandatory user, and custom rules preserved (sys=%v user=%v custom=%v): %#v", seenSys, seenMandatoryUser, seenCustom, rules)
		}
	})

	refCases := []struct {
		name    string
		content string
	}{
		{
			name:    "ci-rule-outboundTag-missing",
			content: `{"routing": {"RULES": [{"type": "field", "domain": ["domain:x.example"], "OUTBOUNDTAG": "missing-out"}]}}`,
		},
		{
			name:    "ci-rule-balancerTag-missing",
			content: `{"routing": {"RULES": [{"type": "field", "domain": ["domain:x.example"], "BALANCERTAG": "missing-bal"}]}}`,
		},
		{
			name:    "ci-rule-inboundTag-missing",
			content: `{"routing": {"RULES": [{"type": "field", "INBOUNDTAG": ["missing-in"], "outboundTag": "rw-direct"}]}}`,
		},
		{
			name:    "ci-balancer-fallbackTag-missing",
			content: `{"routing": {"BALANCERS": [{"TAG": "b1", "SELECTOR": ["rw-"], "FALLBACKTAG": "missing-fb"}]}}`,
		},
		{
			name:    "ci-balancer-selector-missing",
			content: `{"routing": {"BALANCERS": [{"TAG": "b1", "SELECTOR": ["missing-prefix"]}]}}`,
		},
	}
	for _, tc := range refCases {
		t.Run("ref/"+tc.name, func(t *testing.T) {
			p := managedXrayOverrideProgram("vless")
			p.Instance.NativeOverride = &domain.NativeServerOverride{
				SchemaVersion: "1",
				Content:       tc.content,
			}
			_, err := render.DefaultServers().Render(domain.ServerDeploymentIR{
				SchemaVersion:    "1.0",
				ID:               "xray-ci-ref-" + tc.name,
				TopologyRevision: "r1",
				Programs:         []domain.ServerProgram{p},
			})
			if err == nil || !strings.Contains(err.Error(), "SERVER_NATIVE_REFERENCE") {
				t.Fatalf("expected SERVER_NATIVE_REFERENCE, got %v", err)
			}
		})
	}
}
