package httpapi

import (
	"encoding/json"
	"routeweaver/internal/domain"
	"strings"
	"testing"
)

func TestHysteria2ObfuscationCredentialRedaction(t *testing.T) {
	c := domain.Connection{Protocol: "hysteria2", Host: "proxy.example", Port: 443, Password: "synthetic-main", Hysteria2: &domain.Hysteria2Options{Obfs: &domain.ObfuscationOptions{Type: "salamander", Password: "synthetic-obfs"}}}
	endpoint := domain.ClientEndpoint{Connection: c}
	out := redactEndpoint(endpoint)
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "synthetic-") {
		t.Fatal("endpoint summary exposed credentials")
	}
	if c.Hysteria2.Obfs.Password != "synthetic-obfs" {
		t.Fatal("redaction mutated saved credentials")
	}
	for _, text := range []string{`{"obfs-password":"synthetic-obfs"}`, `{"hysteria2":{"obfs":{"password":"synthetic-obfs"}}}`} {
		if strings.Contains(redactArtifact(text), "synthetic-obfs") {
			t.Fatal("native preview exposed obfuscation password")
		}
	}
	redact := sourceLabelRedactor(&domain.SourceSnapshot{Endpoints: []domain.ClientEndpoint{endpoint}})
	if strings.Contains(redact("node synthetic-obfs"), "synthetic-obfs") {
		t.Fatal("label exposed credential")
	}
}

func TestFinalMaskSettingsSecretRedaction(t *testing.T) {
	endpoint := domain.ClientEndpoint{Connection: domain.Connection{Protocol: "vless", Transport: &domain.TransportOptions{Type: "tcp", FinalMask: &domain.FinalMaskOptions{TCP: []domain.FinalMaskMask{{Type: "xmc", Settings: map[string]any{"password": "fixture-finalmask-secret", "mode": "fast"}}}}}}}
	preview, err := json.Marshal(redactEndpoint(endpoint))
	if err != nil || strings.Contains(string(preview), "fixture-finalmask-secret") || !strings.Contains(string(preview), "[REDACTED]") {
		t.Fatalf("FinalMask summary did not redact credential: %s %v", preview, err)
	}
	if endpoint.Connection.Transport.FinalMask.TCP[0].Settings["password"] != "fixture-finalmask-secret" {
		t.Fatal("summary redaction mutated saved FinalMask")
	}
}

func TestWireGuardKeyRedaction(t *testing.T) {
	endpoint := domain.ClientEndpoint{
		Connection: domain.Connection{Protocol: "wireguard", Host: "peer.example", Port: 51820},
		WireGuard:  &domain.WireGuardOptions{PrivateKey: "fixture-private-key", Peers: []domain.WireGuardPeer{{PublicKey: "fixture-public-key", PreSharedKey: "fixture-shared-key"}}},
	}
	preview, err := json.Marshal(redactEndpoint(endpoint))
	if err != nil || strings.Contains(string(preview), "fixture-private-key") || strings.Contains(string(preview), "fixture-shared-key") || !strings.Contains(string(preview), "fixture-public-key") {
		t.Fatalf("WireGuard client endpoint summary leaked private material: %s %v", preview, err)
	}
	for _, config := range []json.RawMessage{
		json.RawMessage(`{"settings":{"secretKey":"fixture-private","peers":[{"publicKey":"fixture-public","preSharedKey":"fixture-shared"}]}}`),
		json.RawMessage(`{"endpoints":[{"private_key":"fixture-private","peers":[{"public_key":"fixture-public","pre_shared_key":"fixture-shared"}]}]}`),
	} {
		summary, err := json.Marshal(serverSummary(config))
		if err != nil {
			t.Fatal(err)
		}
		for _, output := range []string{string(summary), redactArtifact(string(config))} {
			if strings.Contains(output, "fixture-private") || strings.Contains(output, "fixture-shared") ||
				!strings.Contains(output, "fixture-public") {
				t.Fatal("WireGuard redaction did not protect private material while retaining the peer public key")
			}
		}
	}
}
