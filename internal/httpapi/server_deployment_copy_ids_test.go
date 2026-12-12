package httpapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

func TestCopyDeploymentInventoryRemapsFallbackListenerReferences(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture.invalid"}, DNSNames: []string{"fixture.invalid"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	privateKey, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	instance := domain.CoreInstance{ID: "source-core", HostID: "source-host", AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}
	child := domain.ManagedEndpoint{ID: "child", InstanceID: instance.ID, Authentication: "principals",
		Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.2", Port: 8443}}
	ingress := domain.ManagedEndpoint{ID: "ingress", InstanceID: instance.ID, Authentication: "principals",
		FallbackListenerID: child.ID,
		Fallbacks:          []domain.ListenerFallback{{TargetListenerID: child.ID, ALPN: "http/1.1"}},
		Connection: domain.Connection{Protocol: "trojan", Host: "0.0.0.0", Port: 443,
			TLS: &domain.TLSOptions{Enabled: true, ALPN: []string{"http/1.1"}}}}
	draft := ServerDeployment{ID: "copy-draft", IR: domain.ServerDeploymentIR{ID: "copy-draft", SchemaVersion: "1.0", TopologyRevision: "source-r1", Programs: []domain.ServerProgram{
		{Instance: instance, Listener: child}, {Instance: instance, Listener: ingress, TLS: &domain.ServerTLSOptions{CertificatePEM: string(certificate), PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey})), CertificatePath: "tls/certificate.pem", KeyPath: "tls/private-key.pem"}},
	}}}
	writes, err := copyDeploymentInventory(&draft, deploymentCopyTarget{HostID: "target-host", ListenerPorts: map[string]int{"child": 18443, "ingress": 1443}})
	if err != nil {
		t.Fatal(err)
	}
	listeners := map[string]domain.ManagedEndpoint{}
	for _, write := range writes {
		if write.Kind == "managed-endpoints" {
			listener := write.Value.(domain.ManagedEndpoint)
			listeners[listener.ID] = listener
		}
	}
	var copiedChild, copiedIngress domain.ManagedEndpoint
	for _, listener := range listeners {
		if listener.Connection.Port == 18443 {
			copiedChild = listener
		}
		if listener.Connection.Port == 1443 {
			copiedIngress = listener
		}
	}
	if copiedChild.ID == "" || copiedIngress.ID == "" || copiedIngress.FallbackListenerID != copiedChild.ID ||
		len(copiedIngress.Fallbacks) != 1 || copiedIngress.Fallbacks[0].TargetListenerID != copiedChild.ID {
		t.Fatalf("copied fallback references were not remapped to the new child listener: child=%+v ingress=%+v", copiedChild, copiedIngress)
	}
}
