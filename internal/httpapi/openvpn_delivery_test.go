package httpapi_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestMyImportedOpenVPNProfileDownloadKeepsInlineCredentialsPrivate(t *testing.T) {
	s, srv := makeServer(t)
	alice := inviteClient(t, s, srv, "openvpn-profile-alice")
	bob := inviteClient(t, s, srv, "openvpn-profile-bob")
	clientCert, clientKey := openVPNTestClientCertificate(t)
	controlKey := "-----BEGIN OpenVPN Static key V1-----\nsynthetic-control-key\n-----END OpenVPN Static key V1-----"
	_, _, clientCA := publishedSyntheticTLSWithCA(t)
	profile := httpapi.Profile{
		ID: "imported-vpn-profile", Name: "Travel VPN", Target: render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}, Mode: render.FullConfig,
		IR: domain.ClientProfileIR{
			SchemaVersion: "1.0", OwnerID: alice.id, Revision: "draft", DefaultAction: domain.ActionRef{Kind: "direct"}, Runtime: domain.ClientRuntime{MixedPort: 7890},
			Endpoints: []domain.ClientEndpoint{{
				ID: "travel-vpn", Name: "Travel", OwnerID: alice.id, Origin: "imported",
				Connection: domain.Connection{Protocol: "openvpn", Host: "vpn.example", Port: 1194, Username: "alice-vpn", Password: "synthetic-openvpn-password"},
				OpenVPN:    &domain.OpenVPNClientOptions{Mode: "tls", Network: "tcp", TLS: &domain.OpenVPNClientTLS{Certificate: []string{clientCA}, ClientCertificate: []string{clientCert}, ClientKey: []string{clientKey}, RemoteCertificateTLS: "server", ControlWrap: &domain.OpenVPNControlWrap{Type: "tls_auth", Key: []string{controlKey}, Direction: "client"}}},
			}},
		},
	}
	code, _, raw := req(t, alice.c, "POST", srv.URL+"/api/me/profiles", alice.csrf, profile)
	if code != http.StatusOK {
		t.Fatalf("save profile: %d %s", code, raw)
	}
	code, _, raw = req(t, alice.c, "GET", srv.URL+"/api/me/profiles/imported-vpn-profile", "", nil)
	if code != http.StatusOK || strings.Contains(raw, clientKey) || strings.Contains(raw, controlKey) || strings.Contains(raw, "synthetic-openvpn-password") {
		t.Fatalf("ordinary profile read exposed OpenVPN secrets: %d %s", code, raw)
	}
	path := "/api/me/profiles/imported-vpn-profile/openvpn-endpoints/travel-vpn/download"
	code, _, raw = req(t, alice.c, "GET", srv.URL+path, "", nil)
	if code != http.StatusOK || !strings.Contains(raw, "proto tcp-client") || !strings.Contains(raw, "remote vpn.example 1194") || !strings.Contains(raw, "alice-vpn") || !strings.Contains(raw, "synthetic-openvpn-password") || !strings.Contains(raw, clientKey) || !strings.Contains(raw, clientCA) || !strings.Contains(raw, "<tls-auth>") || !strings.Contains(raw, controlKey) || !strings.Contains(raw, "key-direction 1") {
		t.Fatalf("downloaded .ovpn profile is incomplete: %d %s", code, raw)
	}
	parsed, err := importer.Parse(importer.Request{Data: []byte(raw), Format: "openvpn", SourceID: "roundtrip", SourceName: "Round trip", SnapshotID: "one", OwnerID: alice.id})
	if err != nil || len(parsed.Snapshot.Endpoints) != 1 {
		t.Fatalf("downloaded OpenVPN file did not round-trip: %v", err)
	}
	roundTrip := parsed.Snapshot.Endpoints[0]
	if roundTrip.Connection.Password != "synthetic-openvpn-password" || roundTrip.OpenVPN == nil || roundTrip.OpenVPN.TLS == nil || roundTrip.OpenVPN.TLS.ControlWrap == nil || roundTrip.OpenVPN.TLS.ControlWrap.Direction != "client" {
		t.Fatalf("downloaded OpenVPN file round-trip lost credentials or TLS settings: %+v", roundTrip)
	}
	response, err := alice.c.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Cache-Control") != "no-store" || !strings.Contains(response.Header.Get("Content-Disposition"), ".ovpn") {
		t.Fatal("client credential download must be a no-store .ovpn attachment")
	}
	if code, _, raw = req(t, bob.c, "GET", srv.URL+path, "", nil); code != http.StatusNotFound || strings.Contains(raw, clientKey) {
		t.Fatalf("another account could download this profile: %d %s", code, raw)
	}
}

func openVPNTestClientCertificate(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "synthetic OpenVPN client"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return string(certificate), string(privateKey)
}
