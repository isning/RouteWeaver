package render_test

import (
	"encoding/base64"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"testing"
)

func TestNativeMultiPrincipalVLESSFixtures(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			p := principalProgram(target.AdapterID, target.Version)
			artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "multi-user", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
			if err != nil {
				t.Fatal(err)
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}

func TestNativeMultiPrincipalPasswordFixtures(t *testing.T) {
	for _, target := range nativeManagedServerTargets() {
		protocols := []string{"vmess", "trojan"}
		if target.AdapterID == render.ServerAdapterManagedSingBox {
			protocols = append(protocols, "hysteria2", "anytls", "tuic", "socks", "shadowsocks")
		} else {
			protocols = append(protocols, "shadowsocks")
		}
		for _, protocol := range protocols {
			t.Run(target.AdapterID+"/"+target.Version+"/"+protocol, func(t *testing.T) {
				p := principalProgram(target.AdapterID, target.Version)
				p.Listener.Authentication = "principals"
				p.Listener.Connection.Protocol = protocol
				if protocol == "shadowsocks" {
					p.Listener.Connection.Method = "2022-blake3-aes-128-gcm"
					p.Listener.Connection.Password = base64.StdEncoding.EncodeToString(make([]byte, 16))
				}
				if protocol != "vmess" && protocol != "socks" && protocol != "shadowsocks" {
					p.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "localhost"}
					certificate, key := serverCertificate(t)
					p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}
				}
				uuid, password := domain.PrincipalCredentialFields(protocol)
				for i := range p.Principals {
					if !uuid {
						p.Principals[i].Credential.UUID = ""
					}
					if password {
						p.Principals[i].Credential.Password = "fixture-" + p.Principals[i].SubjectID
						if protocol == "shadowsocks" {
							key := make([]byte, 16)
							key[0] = byte(i + 1)
							p.Principals[i].Credential.Password = base64.StdEncoding.EncodeToString(key)
						}
						if protocol == "socks" {
							p.Principals[i].Credential.Username = p.Principals[i].SubjectID
						}
					}
				}
				artifacts, err := render.DefaultServers().Render(domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "multi-password", TopologyRevision: "r1", Programs: []domain.ServerProgram{p}})
				if err != nil {
					t.Fatal(err)
				}
				target.checkArtifacts(t, artifacts)
			})
		}
	}
}
