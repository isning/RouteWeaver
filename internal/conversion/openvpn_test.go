package conversion

import (
	"testing"

	"routeweaver/internal/domain"
)

func TestOpenVPNOptionsSurviveCollectionProcessingAndStayRedactedInStages(t *testing.T) {
	endpoint := domain.ClientEndpoint{
		ID: "vpn-endpoint", Name: "VPN", OwnerID: "owner", Origin: "imported",
		Connection: domain.Connection{Protocol: "openvpn", Host: "vpn.example", Port: 1194},
		OpenVPN: &domain.OpenVPNClientOptions{
			Mode: "tls", StaticKey: []string{"synthetic-static-key"}, StaticKeyPath: "/private/source/static.key", TLS: &domain.OpenVPNClientTLS{ClientKey: []string{"synthetic-private-client-key"}, ClientKeyPath: "/private/source/client.key", ControlWrap: &domain.OpenVPNControlWrap{Key: []string{"synthetic-control-key"}, KeyPath: "/private/source/control.key"}},
		},
		OpenVPNDNS: &domain.OpenVPNDNSOptions{Enabled: true},
	}
	result, err := ProcessCollection(domain.Collection{ID: "collection", Name: "VPN", OwnerID: "owner", Sources: []domain.CollectionSource{{SourceID: "source"}}}, []domain.SourceSnapshot{{SourceID: "source", SnapshotID: "snapshot", OwnerID: "owner", Endpoints: []domain.ClientEndpoint{endpoint}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Endpoints) != 1 || result.Endpoints[0].OpenVPN == nil || result.Endpoints[0].OpenVPN.TLS == nil || result.Endpoints[0].OpenVPN.TLS.ClientKey[0] != "synthetic-private-client-key" || result.Endpoints[0].OpenVPN.TLS.ControlWrap.Key[0] != "synthetic-control-key" {
		t.Fatalf("OpenVPN settings were dropped during collection processing: %+v", result.Endpoints)
	}
	stage := result.Stages[0].Endpoints[0]
	if len(stage.OpenVPN.StaticKey) != 0 || stage.OpenVPN.StaticKeyPath != "" || len(stage.OpenVPN.TLS.ClientKey) != 0 || stage.OpenVPN.TLS.ClientKeyPath != "" || len(stage.OpenVPN.TLS.ControlWrap.Key) != 0 || stage.OpenVPN.TLS.ControlWrap.KeyPath != "" {
		t.Fatal("collection preview exposed OpenVPN private key material")
	}
}
