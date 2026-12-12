package render_test

import (
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// These are exact-version parser checks, not evidence of connectivity.
func TestNativeHysteria2Configuration(t *testing.T) { nativePasswordTLSConfiguration(t, "hysteria2") }
func TestNativeTUICConfiguration(t *testing.T)      { nativePasswordTLSConfiguration(t, "tuic") }
func TestNativeAnyTLSConfiguration(t *testing.T)    { nativePasswordTLSConfiguration(t, "anytls") }

func nativePasswordTLSConfiguration(t *testing.T, protocol string) {
	t.Helper()
	connection := domain.Connection{Protocol: protocol, Host: "127.0.0.1", Port: 18443, Password: "synthetic-password-tls-fixture", TLS: &domain.TLSOptions{Enabled: true, ServerName: "localhost"}}
	if protocol == "tuic" {
		connection.UUID = "00000000-0000-4000-8000-000000000001"
		connection.TUIC = &domain.TUICOptions{CongestionControl: "bbr"}
	}
	if protocol == "hysteria2" {
		connection.Hysteria2 = &domain.Hysteria2Options{Obfs: &domain.ObfuscationOptions{Type: "salamander", Password: "synthetic-obfs"}, UpMbps: 100, DownMbps: 200}
	}
	if protocol == "anytls" {
		connection.TLS.ALPN = []string{"http/1.1"}
	}
	for _, target := range []nativeTarget{
		{render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, "mihomo", "ROUTEWEAVER_MIHOMO_BIN"},
		{render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, "sing-box", "ROUTEWEAVER_SINGBOX_BIN"},
		{render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "managed-sing-box", "ROUTEWEAVER_MANAGED_SINGBOX_BIN"},
	} {
		t.Run(target.AdapterID+"/"+target.Version, func(t *testing.T) {
			var artifacts []domain.Artifact
			if !target.isManaged() {
				profile := clientProfile()
				for i := range profile.Endpoints {
					profile.Endpoints[i].Connection = connection
				}
				result, err := render.DefaultClients().Render(profile, target.Target, render.FullConfig)
				if err != nil {
					t.Fatal(err)
				}
				artifacts = result.Artifacts
			} else {
				ir := serverIR(target.AdapterID, target.Version)
				p := &ir.Programs[0]
				p.Listener.Connection = connection
				p.Egress = nil
				p.DefaultAction = domain.ActionRef{Kind: "direct"}
				certificate, key := serverCertificate(t)
				p.TLS = &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key}
				var err error
				artifacts, err = renderNativeServer(ir)
				if err != nil {
					t.Fatal(err)
				}
			}
			target.checkArtifacts(t, artifacts)
		})
	}
}
