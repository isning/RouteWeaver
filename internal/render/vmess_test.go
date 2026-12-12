package render_test

import (
	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func vmessConnection(transport, security string) domain.Connection {
	c := trojanConnection(transport)
	c.Protocol = "vmess"
	c.Password = ""
	c.UUID = "00000000-0000-4000-8000-000000000001"
	c.VMessSecurity = security
	return c
}
func TestVMessClientRoundtrip(t *testing.T) {
	for _, security := range []string{"auto", "aes-128-gcm", "chacha20-poly1305", "none", "zero"} {
		for _, transport := range []string{"tcp", "ws", "httpupgrade", "grpc"} {
			for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
				p := clientProfile()
				p.Endpoints = p.Endpoints[:1]
				p.Endpoints[0].Connection = vmessConnection(transport, security)
				result, err := render.DefaultClients().Render(p, target, render.NodesOnly)
				if err != nil {
					t.Fatal(err)
				}
				imported, err := importer.Parse(importer.Request{SourceID: "source", OwnerID: "u", SnapshotID: "snap", Format: target.AdapterID, Data: []byte(result.Artifacts[0].Content)})
				if err != nil {
					t.Fatal(err)
				}
				c := imported.Snapshot.Endpoints[0].Connection
				if c.Protocol != "vmess" || c.VMessSecurity != security || c.UUID != p.Endpoints[0].Connection.UUID {
					t.Fatal("VMess fields lost")
				}
				if _, err := render.InspectNodesOnly(target, render.NodesOnly, result.Artifacts, result.NameAllocations); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestNativeVMessConfigurationMatrix(t *testing.T) {
	for _, securityVariant := range []string{"auto", "aes-128-gcm", "chacha20-poly1305", "none", "zero", "auto-no-tls"} {
		security := securityVariant
		plain := securityVariant == "auto-no-tls"
		if plain {
			security = "auto"
		}
		for _, transport := range []string{"tcp", "ws", "httpupgrade", "grpc"} {
			for _, target := range nativeProtocolTargets() {
				kind := target.kind
				t.Run(kind+"/"+target.Version+"/"+transport+"/"+securityVariant, func(t *testing.T) {
					var artifacts []domain.Artifact
					if target.isManaged() {
						ir := serverIR(target.AdapterID, target.Version)
						p := &ir.Programs[0]
						p.Listener.Connection = vmessConnection(transport, "auto")
						p.Listener.Connection.Host = "127.0.0.1"
						p.Listener.Connection.Transport.Headers = nil
						if plain {
							p.Listener.Connection.TLS = nil
						}
						cert, key := serverCertificate(t)
						p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
						p.Egress = []domain.Connection{vmessConnection(transport, security)}
						if plain {
							p.TLS = nil
							p.Egress[0].TLS = nil
						}
						var err error
						artifacts, err = renderNativeServer(ir)
						if target.AdapterID == render.ServerAdapterManagedSingBox && transport == "grpc" {
							if err == nil || !strings.Contains(err.Error(), "MANAGED_TRANSPORT_UNVERIFIED") {
								t.Fatalf("expected MANAGED_TRANSPORT_UNVERIFIED for sing-box gRPC ingress, got %v", err)
							}
							return
						}
						if err != nil {
							t.Fatal(err)
						}
					} else {
						p := clientProfile()
						p.Endpoints[0].Connection = vmessConnection(transport, security)
						if plain {
							p.Endpoints[0].Connection.TLS = nil
						}
						result, err := render.DefaultClients().Render(p, target.Target, render.FullConfig)
						if err != nil {
							t.Fatal(err)
						}
						artifacts = result.Artifacts
					}
					target.checkArtifacts(t, artifacts)
				})
			}
		}
	}
}

func TestVMessListenerRejectsOutboundCipherAndUnauthenticatedManaged(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, {AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}} {
		ir := serverIR(target.AdapterID, target.Version)
		ir.Programs[0].Listener.Connection = vmessConnection("tcp", "aes-128-gcm")
		ir.Programs[0].Listener.Connection.Host = "127.0.0.1"
		setTestListenerPrincipal(&ir.Programs[0], domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"})
		if _, err := render.DefaultServers().Render(ir); err == nil || !strings.Contains(err.Error(), "VMESS_SECURITY_OUTBOUND_ONLY") {
			t.Fatalf("cipher silently lost: %v", err)
		}
		ir.Programs[0].Listener.Connection.VMessSecurity = "auto"
		ir.Programs[0].Listener.Authentication = ""
		if _, err := render.DefaultServers().Render(ir); err == nil {
			t.Fatal("managed accepted unauthenticated VMess listener")
		}
	}
}
