package render_test

import (
	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
	"strings"
	"testing"
)

func trojanConnection(transport string) domain.Connection {
	c := domain.Connection{Host: "proxy.example", Port: 443, Protocol: "trojan", Password: "trojan-fixture", TLS: &domain.TLSOptions{Enabled: true, ServerName: "tls.example", Fingerprint: "chrome"}, Transport: &domain.TransportOptions{Type: transport}}
	switch transport {
	case "ws", "httpupgrade":
		c.Transport.Path = "/proxy"
		c.Transport.Host = "cdn.example"
		c.Transport.Headers = map[string]string{"X-Client": "fixture"}
	case "grpc":
		c.Transport.ServiceName = "proxy"
	}
	return c
}
func TestTrojanClientImportRenderRoundtrip(t *testing.T) {
	for _, transport := range []string{"tcp", "ws", "httpupgrade", "grpc"} {
		for _, target := range []render.Target{{AdapterID: "mihomo", Version: render.MihomoVersion}, {AdapterID: "sing-box", Version: render.SingBoxVersion}} {
			p := clientProfile()
			p.Endpoints = p.Endpoints[:1]
			p.Endpoints[0].Connection = trojanConnection(transport)
			result, err := render.DefaultClients().Render(p, target, render.NodesOnly)
			if err != nil {
				t.Fatal(err)
			}
			imported, err := importer.Parse(importer.Request{SourceID: "source", OwnerID: "u", SnapshotID: "snapshot", Format: target.AdapterID, Data: []byte(result.Artifacts[0].Content)})
			if err != nil {
				t.Fatal(err)
			}
			nodes, inspectErr := render.InspectNodesOnly(target, render.NodesOnly, result.Artifacts, result.NameAllocations)
			if inspectErr != nil || len(nodes) != 1 {
				t.Fatalf("Trojan inspection unavailable: %v", inspectErr)
			}
			protected := strings.Join(nodes[0].ProtectedStrings(), "|")
			if !strings.Contains(protected, "trojan-fixture") || ((transport == "ws" || transport == "httpupgrade") && !strings.Contains(protected, "fixture")) {
				t.Fatal("inspection omitted secrets")
			}
			c := imported.Snapshot.Endpoints[0].Connection
			actualTransport := "tcp"
			if c.Transport != nil {
				actualTransport = c.Transport.Type
			}
			if c.Protocol != "trojan" || c.Password != "trojan-fixture" || c.TLS == nil || c.TLS.ServerName != "tls.example" || actualTransport != transport {
				t.Fatal("Trojan fields lost")
			}
		}
	}
}
func TestTrojanServerAndManagedBoundary(t *testing.T) {
	for _, target := range []render.Target{{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, {AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}} {
		ir := serverIR(target.AdapterID, target.Version)
		p := &ir.Programs[0]
		p.Listener.Connection = trojanConnection("ws")
		p.Listener.Connection.Host = "127.0.0.1"
		p.Listener.Connection.Transport.Headers = nil
		setTestListenerPrincipal(p, domain.PrincipalCredential{Password: "trojan-fixture"})
		p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem"}
		p.Egress = []domain.Connection{trojanConnection("grpc")}
		artifacts, err := render.DefaultServers().Render(ir)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(artifacts[0].Content, `"trojan"`) || !strings.Contains(artifacts[0].Content, `"password": "trojan-fixture"`) {
			t.Fatal("Trojan auth dropped")
		}
		p.Listener.Authentication = ""
		if _, err = render.DefaultServers().Render(ir); err == nil {
			t.Fatal("managed accounting bypass accepted")
		}
	}
}

func TestNativeTrojanConfigurationMatrix(t *testing.T) {
	for _, transport := range []string{"tcp", "ws", "httpupgrade", "grpc"} {
		for _, target := range nativeProtocolTargets() {
			kind := target.kind
			t.Run(kind+"/"+target.Version+"/"+transport, func(t *testing.T) {
				var artifacts []domain.Artifact
				if target.isManaged() {
					ir := serverIR(target.AdapterID, target.Version)
					p := &ir.Programs[0]
					p.Listener.Connection = trojanConnection(transport)
					p.Listener.Connection.Host = "127.0.0.1"
					p.Listener.Connection.Transport.Headers = nil
					cert, key := serverCertificate(t)
					p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: cert, PrivateKeyPEM: key}
					p.Egress = []domain.Connection{trojanConnection(transport)}
					if target.AdapterID == render.ServerAdapterManagedXray && transport == "grpc" {
						p.Egress[0].Transport.Authority = "grpc.example"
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
					p.Endpoints[0].Connection = trojanConnection(transport)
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
