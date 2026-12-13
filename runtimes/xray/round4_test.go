package managedxray

import (
	"testing"

	applog "github.com/xtls/xray-core/app/log"
	"github.com/xtls/xray-core/app/proxyman"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	xhttp "github.com/xtls/xray-core/proxy/http"
	"github.com/xtls/xray-core/proxy/shadowsocks"
	"github.com/xtls/xray-core/proxy/shadowsocks_2022"
	"github.com/xtls/xray-core/proxy/socks"
	"github.com/xtls/xray-core/proxy/trojan"
	"github.com/xtls/xray-core/proxy/vless"
	vlessinbound "github.com/xtls/xray-core/proxy/vless/inbound"
	"routeweaver/internal/entrypolicy"
)

func TestValidateRejectsUnicodeCaseFoldedDuplicateJSONKeys(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "long-s duplicate settings",
			raw:  `{"inbounds":[{"tag":"public","protocol":"vless","settings":{"decryption":"none"},"ſettings":{"decryption":"none"}}]}`,
		},
		{
			name: "kelvin-sign duplicate mark",
			raw:  `{"inbounds":[{"tag":"public","streamSettings":{"sockopt":{"mark":1,"marK":2}}}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateNoDuplicateOrCaseVariantJSONKeys([]byte(tc.raw)); err == nil {
				t.Fatalf("expected Unicode case-folded duplicate key to be rejected for %s", tc.name)
			}
		})
	}
}

func TestInspectAndSyncBuiltConfigValidatesCompiledProxySettingsAndLogs(t *testing.T) {
	bindings := map[string]entrypolicy.Binding{
		"public\x00sub-1": {
			SubjectID:         "sub-1",
			AccountID:         "acct-1",
			RouteID:           "route-1",
			EntryID:           "entry-1",
			InboundTag:        "public",
			CredentialVersion: "cred-1",
			PolicyRevision:    "pol-1",
			CycleID:           "cyc-1",
		},
	}
	validReceiver := serial.ToTypedMessage(&proxyman.ReceiverConfig{})
	validVLESS := serial.ToTypedMessage(&vlessinbound.Config{
		Decryption: "none",
		Users: []*protocol.User{{
			Email:   "sub-1",
			Account: serial.ToTypedMessage(&vless.Account{Id: "00112233-4455-6677-8899-aabbccddeeff"}),
		}},
	})

	// Baseline valid compiled config must pass.
	if err := inspectAndSyncBuiltConfig(&core.Config{
		App: []*serial.TypedMessage{serial.ToTypedMessage(&applog.Config{
			AccessLogPath: "stdout",
			ErrorLogPath:  "stderr",
		})},
		Inbound: []*core.InboundHandlerConfig{{
			Tag:              "public",
			ReceiverSettings: validReceiver,
			ProxySettings:    validVLESS,
		}},
	}, nil, bindings); err != nil {
		t.Fatalf("expected valid compiled config to pass, got %v", err)
	}

	badProxyCases := []struct {
		name string
		ps   *serial.TypedMessage
	}{
		{name: "nil proxy settings", ps: nil},
		{
			name: "vless fallback",
			ps: serial.ToTypedMessage(&vlessinbound.Config{
				Decryption: "none",
				Fallbacks:  []*vlessinbound.Fallback{{Dest: "127.0.0.1:80"}},
				Users: []*protocol.User{{
					Email:   "sub-1",
					Account: serial.ToTypedMessage(&vless.Account{Id: "00112233-4455-6677-8899-aabbccddeeff"}),
				}},
			}),
		},
		{
			name: "vless reverse user",
			ps: serial.ToTypedMessage(&vlessinbound.Config{
				Decryption: "none",
				Users: []*protocol.User{{
					Email:   "sub-1",
					Account: serial.ToTypedMessage(&vless.Account{Id: "00112233-4455-6677-8899-aabbccddeeff", Reverse: &vless.Reverse{Tag: "rev"}}),
				}},
			}),
		},
		{
			name: "vless unmapped user",
			ps: serial.ToTypedMessage(&vlessinbound.Config{
				Decryption: "none",
				Users: []*protocol.User{{
					Email:   "attacker",
					Account: serial.ToTypedMessage(&vless.Account{Id: "00112233-4455-6677-8899-aabbccddeeff"}),
				}},
			}),
		},
		{
			name: "trojan fallback",
			ps: serial.ToTypedMessage(&trojan.ServerConfig{
				Fallbacks: []*trojan.Fallback{{Dest: "127.0.0.1:80"}},
				Users: []*protocol.User{{
					Email:   "sub-1",
					Account: serial.ToTypedMessage(&trojan.Account{Password: "secret"}),
				}},
			}),
		},
		{
			name: "socks no-auth",
			ps: serial.ToTypedMessage(&socks.ServerConfig{
				AuthType: socks.AuthType_NO_AUTH,
				Accounts: map[string]string{"sub-1": "pass"},
			}),
		},
		{
			name: "socks udp enabled",
			ps: serial.ToTypedMessage(&socks.ServerConfig{
				AuthType:   socks.AuthType_PASSWORD,
				UdpEnabled: true,
				Accounts:   map[string]string{"sub-1": "pass"},
			}),
		},
		{
			name: "http transparent",
			ps: serial.ToTypedMessage(&xhttp.ServerConfig{
				AllowTransparent: true,
				Accounts:         map[string]string{"sub-1": "pass"},
			}),
		},
		{
			name: "shadowsocks udp network",
			ps: serial.ToTypedMessage(&shadowsocks.ServerConfig{
				Network: []xnet.Network{xnet.Network_TCP, xnet.Network_UDP},
				Users: []*protocol.User{{
					Email:   "sub-1",
					Account: serial.ToTypedMessage(&shadowsocks.Account{CipherType: shadowsocks.CipherType_AES_128_GCM, Password: "pass"}),
				}},
			}),
		},
		{
			name: "ss2022 single-user server config",
			ps: serial.ToTypedMessage(&shadowsocks_2022.ServerConfig{
				Method:  "2022-blake3-aes-128-gcm",
				Key:     "key",
				Network: []xnet.Network{xnet.Network_TCP},
			}),
		},
	}

	for _, tc := range badProxyCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &core.Config{
				Inbound: []*core.InboundHandlerConfig{{
					Tag:              "public",
					ReceiverSettings: validReceiver,
					ProxySettings:    tc.ps,
				}},
			}
			if err := inspectAndSyncBuiltConfig(cfg, nil, bindings); err == nil {
				t.Fatalf("expected inspectAndSyncBuiltConfig to reject %s", tc.name)
			}
		})
	}

	// File log path in compiled app config must be rejected.
	for _, tc := range []struct {
		name   string
		access string
		errLog string
	}{
		{"access file path", "/tmp/xray-access.log", ""},
		{"error file path", "", "/tmp/xray-error.log"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &core.Config{
				App: []*serial.TypedMessage{serial.ToTypedMessage(&applog.Config{
					AccessLogPath: tc.access,
					ErrorLogPath:  tc.errLog,
				})},
				Inbound: []*core.InboundHandlerConfig{{
					Tag:              "public",
					ReceiverSettings: validReceiver,
					ProxySettings:    validVLESS,
				}},
			}
			if err := inspectAndSyncBuiltConfig(cfg, nil, bindings); err == nil {
				t.Fatalf("expected inspectAndSyncBuiltConfig to reject %s", tc.name)
			}
		})
	}
}
