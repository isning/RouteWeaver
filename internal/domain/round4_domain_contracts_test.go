package domain_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func syntheticECHKeyPEM(t *testing.T) string {
	t.Helper()
	// Build a minimal valid ECHConfig record (version 0xfe0d) wrapped in ECH KEYS PEM.
	pubName := []byte("cover.example")
	pubKey := make([]byte, 32)
	for i := range pubKey {
		pubKey[i] = byte(i + 1)
	}
	// ECHConfigContents: kem_id(2) + len(pubKey)(2) + pubKey + cipher_suites_len(2) + suite(4) + max_name_len(1) + len(pubName)(1) + pubName + extensions_len(2)
	contents := make([]byte, 0, 64)
	contents = binary.BigEndian.AppendUint16(contents, 0x0020) // DHKEM(X25519, HKDF-SHA256)
	contents = binary.BigEndian.AppendUint16(contents, uint16(len(pubKey)))
	contents = append(contents, pubKey...)
	contents = binary.BigEndian.AppendUint16(contents, 4)
	contents = binary.BigEndian.AppendUint16(contents, 0x0001) // HKDF-SHA256
	contents = binary.BigEndian.AppendUint16(contents, 0x0001) // AES-128-GCM
	contents = append(contents, 64)
	contents = append(contents, byte(len(pubName)))
	contents = append(contents, pubName...)
	contents = binary.BigEndian.AppendUint16(contents, 0)

	echConfig := make([]byte, 0, 4+len(contents))
	echConfig = binary.BigEndian.AppendUint16(echConfig, 0xfe0d)
	echConfig = binary.BigEndian.AppendUint16(echConfig, uint16(len(contents)))
	echConfig = append(echConfig, contents...)

	privKey := make([]byte, 32)
	for i := range privKey {
		privKey[i] = byte(0xa0 + i)
	}
	record := make([]byte, 0, 4+len(privKey)+len(echConfig))
	record = binary.BigEndian.AppendUint16(record, uint16(len(privKey)))
	record = append(record, privKey...)
	record = binary.BigEndian.AppendUint16(record, uint16(len(echConfig)))
	record = append(record, echConfig...)

	return string(pem.EncodeToMemory(&pem.Block{Type: "ECH KEYS", Bytes: record}))
}

func TestEdgeTLSIngressSuppressesOriginECHAndCertPinning(t *testing.T) {
	echPEM := syntheticECHKeyPEM(t)
	for _, proto := range []string{"vless", "trojan"} {
		listener := domain.ManagedEndpoint{
			ID:             "ep-" + proto,
			Name:           "Origin " + proto,
			InstanceID:     "inst-1",
			Authentication: "principals",
			TLSECHKeyPEM:   echPEM,
			Connection: domain.Connection{
				Protocol: proto,
				Host:     "127.0.0.1",
				Port:     8443,
				TLS:      &domain.TLSOptions{Enabled: true, ServerName: "origin.example"},
			},
			Ingresses: []domain.EndpointIngress{
				{
					ID:      "cdn-ip-edge",
					Host:    "198.51.100.20",
					Port:    443,
					TLSMode: domain.IngressTLSModeEdge,
				},
				{
					ID:         "cdn-dns-edge",
					Host:       "cdn.example",
					Port:       443,
					TLSMode:    domain.IngressTLSModeEdge,
					ServerName: "cdn.example",
				},
			},
		}
		var cred domain.PrincipalCredential
		if proto == "vless" {
			cred = domain.PrincipalCredential{UUID: "11111111-1111-4111-8111-111111111111"}
		} else {
			cred = domain.PrincipalCredential{Password: "trojan-secret"}
		}
		makePrincipal := func(routeID string) domain.ServerPrincipal {
			return domain.ServerPrincipal{
				SubjectID:         "sub-1",
				AccountID:         "acc-1",
				RouteID:           routeID,
				CredentialVersion: "v1",
				Credential:        cred,
			}
		}
		programs := []domain.ServerProgram{{
			Instance: domain.CoreInstance{ID: "inst-1", HostID: "host-1"},
			Listener: listener,
		}}

		// Direct / inherit ingress projects origin ECHConfig.
		directRoute := domain.PublishedRoute{
			ID:           "route-direct",
			Name:         "Direct",
			DeploymentID: "dep-1",
			EndpointIDs:  []string{listener.ID},
			Path:         domain.RoutePath{Entry: listener.ID},
			PublicHost:   "origin.example",
			PublicPort:   8443,
		}
		directConn, err := domain.PublicPrincipalConnectionForPrograms(directRoute, listener, programs, makePrincipal(directRoute.ID))
		if err != nil {
			t.Fatalf("%s direct principal connection failed: %v", proto, err)
		}
		if directConn.TLS == nil || directConn.TLS.ECHConfig == "" {
			t.Fatalf("%s direct ingress lost origin ECHConfig: %+v", proto, directConn.TLS)
		}

		// Edge-terminated ingresses (both IP and DNS) must never inherit origin ECHConfig.
		for _, ingID := range []string{"cdn-ip-edge", "cdn-dns-edge"} {
			host := "198.51.100.20"
			if ingID == "cdn-dns-edge" {
				host = "cdn.example"
			}
			edgeRoute := domain.PublishedRoute{
				ID:             "route-" + ingID,
				Name:           "Edge",
				DeploymentID:   "dep-1",
				EndpointIDs:    []string{listener.ID},
				Path:           domain.RoutePath{Entry: listener.ID},
				EntryIngressID: ingID,
				PublicHost:     host,
				PublicPort:     443,
			}
			edgeConn, err := domain.PublicPrincipalConnectionForPrograms(edgeRoute, listener, programs, makePrincipal(edgeRoute.ID))
			if err != nil {
				t.Fatalf("%s edge ingress %s failed principal projection: %v", proto, ingID, err)
			}
			if edgeConn.TLS == nil || !edgeConn.TLS.Enabled {
				t.Fatalf("%s edge ingress %s missing TLS: %+v", proto, ingID, edgeConn.TLS)
			}
			if edgeConn.TLS.ECHConfig != "" {
				t.Fatalf("%s edge ingress %s leaked origin ECHConfig %q", proto, ingID, edgeConn.TLS.ECHConfig)
			}
		}
	}
}

func TestCertFingerprintValidatedAcrossAllTLSProtocols(t *testing.T) {
	validPin := strings.Repeat("ab", 32)
	badPin := "not-a-64-char-sha256-hex"

	cases := []struct {
		name       string
		allowValid bool
		makeBase   func(pin string) domain.Connection
	}{
		{
			name:       "http-tls",
			allowValid: true,
			makeBase: func(pin string) domain.Connection {
				return domain.Connection{
					Protocol: "http", Host: "proxy.example", Port: 443,
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "proxy.example", CertFingerprint: pin},
				}
			},
		},
		{
			name:       "hysteria-v1",
			allowValid: true,
			makeBase: func(pin string) domain.Connection {
				return domain.Connection{
					Protocol: "hysteria", Host: "hy1.example", Port: 443, Password: "secret",
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "hy1.example", CertFingerprint: pin},
				}
			},
		},
		{
			name:       "tuic",
			allowValid: true,
			makeBase: func(pin string) domain.Connection {
				return domain.Connection{
					Protocol: "tuic", Host: "tuic.example", Port: 443,
					UUID: "11111111-1111-4111-8111-111111111111", Password: "secret",
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "tuic.example", CertFingerprint: pin},
				}
			},
		},
		{
			name:       "anytls",
			allowValid: true,
			makeBase: func(pin string) domain.Connection {
				return domain.Connection{
					Protocol: "anytls", Host: "any.example", Port: 443, Password: "secret",
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "any.example", CertFingerprint: pin},
				}
			},
		},
		{
			name:       "naive",
			allowValid: true,
			makeBase: func(pin string) domain.Connection {
				return domain.Connection{
					Protocol: "naive", Host: "naive.example", Port: 443, Username: "u", Password: "p",
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "naive.example", CertFingerprint: pin},
				}
			},
		},
		{
			name:       "masque",
			allowValid: true,
			makeBase: func(pin string) domain.Connection {
				return domain.Connection{
					Protocol: "masque", Host: "masque.example", Port: 443, Username: "u", Password: "p",
					TLS: &domain.TLSOptions{Enabled: true, ServerName: "masque.example", CertFingerprint: pin},
				}
			},
		},
		{
			name:       "shadowtls",
			allowValid: false,
			makeBase: func(pin string) domain.Connection {
				return domain.Connection{
					Protocol: "shadowtls", Host: "stls.example", Port: 443, Password: base64.StdEncoding.EncodeToString([]byte("pw123456")),
					ShadowTLSVersion: 3,
					TLS:              &domain.TLSOptions{Enabled: true, ServerName: "stls.example", CertFingerprint: pin},
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := domain.ValidateConnection(tc.makeBase(badPin)); err == nil {
				t.Fatalf("%s accepted malformed CertFingerprint %q", tc.name, badPin)
			}
			err := domain.ValidateConnection(tc.makeBase(validPin))
			if tc.allowValid && err != nil {
				t.Fatalf("%s rejected valid 64-hex CertFingerprint: %v", tc.name, err)
			}
			if !tc.allowValid && err == nil {
				t.Fatalf("%s unexpectedly accepted CertFingerprint", tc.name)
			}
		})
	}
}
