package conversion

import (
	"encoding/json"
	"strings"
	"testing"

	"routeweaver/internal/domain"
)

func TestFinalMaskCloneAndStageRedaction(t *testing.T) {
	ep := domain.ClientEndpoint{
		ID:   "ep-fm",
		Name: "finalmask-node",
		Connection: domain.Connection{
			Protocol: "vless",
			Host:     "198.51.100.5",
			Port:     443,
			UUID:     "00000000-0000-4000-8000-000000000001",
			Transport: &domain.TransportOptions{
				Type: "tcp",
				FinalMask: &domain.FinalMaskOptions{
					TCP: []domain.FinalMaskMask{
						{
							Type: "fragment",
							Settings: map[string]any{
								"password": "super-secret-tcp-mask",
								"nested":   map[string]any{"token": "nested-secret"},
							},
						},
					},
					UDP: []domain.FinalMaskMask{
						{
							Type: "salamander",
							Settings: map[string]any{
								"password": "super-secret-udp-mask",
							},
						},
					},
					QUICParams: map[string]any{
						"key": "super-secret-quic-param",
					},
				},
			},
		},
	}

	cloned := clone([]domain.ClientEndpoint{ep})
	// Mutating clone must not affect original
	cloned[0].Connection.Transport.FinalMask.TCP[0].Settings["password"] = "mutated"
	cloned[0].Connection.Transport.FinalMask.TCP[0].Settings["nested"].(map[string]any)["token"] = "mutated"
	cloned[0].Connection.Transport.FinalMask.UDP[0].Settings["password"] = "mutated"
	cloned[0].Connection.Transport.FinalMask.QUICParams["key"] = "mutated"

	if ep.Connection.Transport.FinalMask.TCP[0].Settings["password"] != "super-secret-tcp-mask" {
		t.Fatal("clone did not deep-copy TCP FinalMask settings")
	}
	if ep.Connection.Transport.FinalMask.TCP[0].Settings["nested"].(map[string]any)["token"] != "nested-secret" {
		t.Fatal("clone did not deep-copy nested TCP FinalMask settings")
	}
	if ep.Connection.Transport.FinalMask.UDP[0].Settings["password"] != "super-secret-udp-mask" {
		t.Fatal("clone did not deep-copy UDP FinalMask settings")
	}
	if ep.Connection.Transport.FinalMask.QUICParams["key"] != "super-secret-quic-param" {
		t.Fatal("clone did not deep-copy QUICParams")
	}

	st := stage("source", "src1", "step1", nil, []domain.ClientEndpoint{ep})
	// Original must still be intact after stage redaction
	if ep.Connection.Transport.FinalMask.TCP[0].Settings["password"] != "super-secret-tcp-mask" {
		t.Fatal("stage mutated original TCP FinalMask settings")
	}
	stageJSON, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"super-secret-tcp-mask", "nested-secret", "super-secret-udp-mask", "super-secret-quic-param"} {
		if strings.Contains(string(stageJSON), secret) {
			t.Fatalf("stage snapshot leaked FinalMask secret %q: %s", secret, string(stageJSON))
		}
	}
}
