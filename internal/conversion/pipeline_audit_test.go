package conversion_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"testing"

	"golang.org/x/crypto/ssh"

	"routeweaver/internal/conversion"
	"routeweaver/internal/domain"
)

func TestConversionScrubsAllSecretsAndDeepCopies(t *testing.T) {
	wgPriv := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	wgPub := "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	wgPSK := "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="
	epWG := domain.ClientEndpoint{
		ID:         "ep-wg",
		Name:       "WG",
		OwnerID:    "u1",
		Origin:     "imported",
		Connection: domain.Connection{Protocol: "wireguard", Host: "198.51.100.1", Port: 51820},
		WireGuard: &domain.WireGuardOptions{
			PrivateKey: wgPriv,
			Addresses:  []string{"10.0.0.2/32"},
			Peers: []domain.WireGuardPeer{{
				PublicKey:    wgPub,
				PreSharedKey: wgPSK,
				Endpoint:     "198.51.100.1:51820",
				AllowedIPs:   []string{"0.0.0.0/0"},
			}},
		},
	}
	epMasque := domain.ClientEndpoint{
		ID:      "ep-masque",
		Name:    "Masque",
		OwnerID: "u1",
		Origin:  "imported",
		Connection: domain.Connection{
			Protocol: "masque",
			Host:     "masque.example",
			Username: "mu",
			Password: "mp",
			Port:     443,
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "masque.example"},
			Masque:   &domain.MasqueOptions{Headers: map[string]string{"X-Secret": "val"}},
		},
	}
	epSnell := domain.ClientEndpoint{
		ID:      "ep-snell",
		Name:    "Snell",
		OwnerID: "u1",
		Origin:  "imported",
		Connection: domain.Connection{
			Protocol: "snell",
			Host:     "snell.example",
			Port:     8443,
			Password: "snell-psk-value-1234",
			Snell:    &domain.SnellOptions{Version: 4, UserKey: "snell-secret"},
		},
	}
	epHysteria := domain.ClientEndpoint{
		ID:      "ep-hy1",
		Name:    "Hysteria1",
		OwnerID: "u1",
		Origin:  "imported",
		Connection: domain.Connection{
			Protocol: "hysteria",
			Host:     "hy1.example",
			Port:     443,
			Password: "hy1-password",
			TLS:      &domain.TLSOptions{Enabled: true, ServerName: "hy1.example"},
			Hysteria: &domain.HysteriaOptions{UpMbps: 50, DownMbps: 100, Obfs: "hy-obfs-secret"},
		},
	}
	_, sshPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshBlock, err := ssh.MarshalPrivateKeyWithPassphrase(sshPriv, "", []byte("ssh-pass-secret"))
	if err != nil {
		t.Fatal(err)
	}
	sshKeyPEM := string(pem.EncodeToMemory(sshBlock))
	epSSH := domain.ClientEndpoint{
		ID:      "ep-ssh",
		Name:    "SSH",
		OwnerID: "u1",
		Origin:  "imported",
		Connection: domain.Connection{
			Protocol:                "ssh",
			Host:                    "ssh.example",
			Port:                    22,
			Username:                "alice",
			SSHHostKey:              "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
			SSHPrivateKey:           sshKeyPEM,
			SSHPrivateKeyPassphrase: "ssh-pass-secret",
		},
	}
	res, err := conversion.ProcessCollection(
		domain.Collection{ID: "c1", Name: "C1", OwnerID: "u1", Sources: []domain.CollectionSource{{SourceID: "s1"}}},
		[]domain.SourceSnapshot{{SourceID: "s1", SnapshotID: "sn1", OwnerID: "u1", Endpoints: []domain.ClientEndpoint{epWG, epMasque, epSnell, epHysteria, epSSH}}},
	)
	if err != nil {
		t.Fatalf("ProcessCollection failed: %v", err)
	}
	// Original snapshot endpoints must remain intact (deep copy check).
	if epWG.WireGuard.PrivateKey != wgPriv || epWG.WireGuard.Peers[0].PreSharedKey != wgPSK {
		t.Fatal("WireGuard secrets in input snapshot were mutated")
	}
	if epSnell.Connection.Snell.UserKey != "snell-secret" || epHysteria.Connection.Hysteria.Obfs != "hy-obfs-secret" || epMasque.Connection.Masque.Headers["X-Secret"] != "val" {
		t.Fatal("Snell/Hysteria/Masque secrets in input snapshot were mutated")
	}
	// Stage snapshots must have all 7 secret fields scrubbed.
	for _, st := range res.Stages {
		for _, ep := range st.Endpoints {
			if ep.WireGuard != nil {
				if ep.WireGuard.PrivateKey != "" {
					t.Fatalf("stage %s leaked WireGuard.PrivateKey", st.Scope)
				}
				for _, peer := range ep.WireGuard.Peers {
					if peer.PreSharedKey != "" {
						t.Fatalf("stage %s leaked WireGuard peer PreSharedKey", st.Scope)
					}
				}
			}
			if ep.Connection.SSHPrivateKey != "" || ep.Connection.SSHPrivateKeyPassphrase != "" {
				t.Fatalf("stage %s leaked SSH private key or passphrase", st.Scope)
			}
			if ep.Connection.Snell != nil && ep.Connection.Snell.UserKey != "" {
				t.Fatalf("stage %s leaked Snell.UserKey", st.Scope)
			}
			if ep.Connection.Hysteria != nil && ep.Connection.Hysteria.Obfs != "" {
				t.Fatalf("stage %s leaked Hysteria.Obfs", st.Scope)
			}
			if ep.Connection.Masque != nil && len(ep.Connection.Masque.Headers) != 0 {
				t.Fatalf("stage %s leaked Masque.Headers", st.Scope)
			}
		}
	}
}

func TestConversionDeduplicateWireGuardAndOverrideValidation(t *testing.T) {
	wg1 := domain.ClientEndpoint{
		ID:         "wg-1",
		Name:       "WG1",
		OwnerID:    "u1",
		Origin:     "imported",
		Connection: domain.Connection{Protocol: "wireguard", Host: "198.51.100.1", Port: 51820},
		WireGuard: &domain.WireGuardOptions{
			PrivateKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			Addresses:  []string{"10.0.0.2/32"},
			Peers: []domain.WireGuardPeer{{
				PublicKey:  "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=",
				Endpoint:   "198.51.100.1:51820",
				AllowedIPs: []string{"0.0.0.0/0"},
			}},
		},
	}
	wg2 := wg1
	wg2.ID = "wg-2"
	wg2.Name = "WG2"
	wg2.WireGuard = &domain.WireGuardOptions{
		PrivateKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		Addresses:  []string{"10.0.0.3/32"},
		Peers: []domain.WireGuardPeer{{
			PublicKey:  "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI=",
			Endpoint:   "198.51.100.1:51820",
			AllowedIPs: []string{"0.0.0.0/0"},
		}},
	}
	res, err := conversion.ProcessCollection(
		domain.Collection{
			ID: "c1", Name: "C1", OwnerID: "u1",
			Sources: []domain.CollectionSource{{SourceID: "s1"}},
			Steps:   []domain.ProcessingStep{{ID: "dedup", Enabled: true, Kind: "deduplicate"}},
		},
		[]domain.SourceSnapshot{{SourceID: "s1", SnapshotID: "sn1", OwnerID: "u1", Endpoints: []domain.ClientEndpoint{wg1, wg2}}},
	)
	if err != nil {
		t.Fatalf("deduplicate failed: %v", err)
	}
	if len(res.Endpoints) != 2 {
		t.Fatalf("expected 2 distinct WireGuard endpoints after deduplicate, got %d", len(res.Endpoints))
	}

	// Override on WireGuard endpoint changing Host away from peer endpoint must fail ValidateClientEndpointConnection.
	badHost := "198.51.100.99"
	_, err = conversion.ProcessCollection(
		domain.Collection{
			ID: "c2", Name: "C2", OwnerID: "u1",
			Sources: []domain.CollectionSource{{SourceID: "s1"}},
			Steps:   []domain.ProcessingStep{{ID: "ov", Enabled: true, Kind: "override", Override: domain.EndpointOverride{Host: &badHost}}},
		},
		[]domain.SourceSnapshot{{SourceID: "s1", SnapshotID: "sn1", OwnerID: "u1", Endpoints: []domain.ClientEndpoint{wg1}}},
	)
	if err == nil {
		t.Fatal("expected override changing WireGuard Host to fail ValidateClientEndpointConnection")
	}
}
