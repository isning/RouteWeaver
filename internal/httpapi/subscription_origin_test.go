package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/resources"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"strings"
	"testing"
	"time"
)

const subscriptionTestAdmin = "012345678901234567890123456789012345"

func subscriptionTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{23}, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func subscriptionRequest(t *testing.T, h http.Handler, method, path string, body any, admin bool) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	if admin {
		r.Header.Set("Authorization", "Bearer "+subscriptionTestAdmin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
	return w.Code, out
}

// This adapter terminates normal hostname-verified TLS over net.Pipe. No DNS,
// loopback listener, external destination, or live certificate is used.
func subscriptionTLSFixture(t *testing.T, target *http.Handler, serve func(http.ResponseWriter, *http.Request)) *http.Client {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"subscriptions.example.com", "replacement.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			_ = server.SetDeadline(time.Now().Add(3 * time.Second))
			secured := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}, MinVersion: tls.VersionTLS12})
			defer secured.Close()
			request, e := http.ReadRequest(bufio.NewReader(secured))
			if e != nil {
				return
			}
			w := httptest.NewRecorder()
			if serve != nil {
				serve(w, request)
			} else {
				(*target).ServeHTTP(w, request)
			}
			_ = w.Result().Write(secured)
		}()
		return client, nil
	}}
	client := resources.OutboundClient(3 * time.Second)
	client.Transport = transport
	t.Cleanup(transport.CloseIdleConnections)
	return client
}

func TestSubscriptionOriginUsesOnlyExplicitDefaultAndAdminMayMaintainIt(t *testing.T) {
	s := subscriptionTestStore(t)
	if err := s.Put("accounts", "operator", store.Account{ID: "operator", Name: "Operator", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutUser(domain.User{ID: "operator", Name: "Operator", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	h := NewWithOptions(s, render.Default(), Options{AdminToken: subscriptionTestAdmin, PublicOrigin: "https://console.example.com"})
	v := Output{ID: "origin-default", Status: "published", Token: strings.Repeat("x", 43)}
	if err := s.TenantPut("operator", "outputs", v.ID, v); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "https://untrusted.example.com/api/me/outputs/origin-default/access", nil)
	r.Header.Set("Authorization", "Bearer "+subscriptionTestAdmin)
	r.Header.Set("X-Forwarded-Host", "redirect.example.com")
	r.Header.Set("X-Forwarded-Proto", "http")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var access map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &access); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || access["feedURL"] != "https://console.example.com/feed/"+v.Token {
		t.Fatalf("untrusted host altered feed: %d %#v", w.Code, access)
	}
	// A normal member cannot view domain settings or initiate outbound probes.
	_, token, err := s.CreateInvite("Member", "member@example.com", "user", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	account, err := s.AcceptInvite(token, "origin-member", "synthetic-member-password")
	if err != nil {
		t.Fatal(err)
	}
	session, sessionToken, err := s.NewSession(account, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT", "POST"} {
		path := "/api/admin/subscription-origin"
		if method == "POST" {
			path += "/verify"
		}
		request := httptest.NewRequest(method, path, strings.NewReader(`{"origin":"https://subscriptions.example.com","expectedRevision":0}`))
		request.AddCookie(&http.Cookie{Name: "routeweaver_session", Value: sessionToken})
		request.Header.Set("X-CSRF-Token", session.CSRFToken)
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != 403 {
			t.Fatalf("member %s allowed: %d %s", method, response.Code, response.Body.String())
		}
	}
}

func allowLocalSubscriptionOriginForTest(t *testing.T) {
	t.Helper()
	allowNonPublicSubscriptionOriginForTest = true
	t.Cleanup(func() { allowNonPublicSubscriptionOriginForTest = false })
}

func TestSubscriptionOriginBlocksPrivateAndInternalSSRF(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:8080",
		"https://[::1]:8443",
		"http://localhost:8080",
		"https://sub.localhost",
		"https://printer.local",
		"https://metadata.internal",
		"http://10.0.0.1",
		"http://172.16.0.1",
		"http://192.168.1.1",
		"http://169.254.169.254",
		"http://100.64.0.1",
	} {
		if got, err := CanonicalSubscriptionOrigin(raw); err == nil {
			t.Fatalf("non-public origin %q accepted as %q", raw, got)
		}
	}
	localServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer localServer.Close()
	verifier := newSubscriptionVerification()
	transport, ok := verifier.client.Transport.(*http.Transport)
	if !ok || transport.DialContext == nil {
		t.Fatal("subscription verifier missing safe DialContext")
	}
	for _, addr := range []string{strings.TrimPrefix(localServer.URL, "http://"), "169.254.169.254:80", "10.0.0.1:443", "100.64.0.1:443"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, err := transport.DialContext(ctx, "tcp", addr)
		cancel()
		if err == nil {
			_ = conn.Close()
			t.Fatalf("safe DialContext allowed connection to non-public address %s", addr)
		}
	}
}

func TestOptionalProbeSupportsLocalHTTPWithoutMakingItMandatory(t *testing.T) {
	allowLocalSubscriptionOriginForTest(t)
	verifier := newSubscriptionVerification()
	handler := newWithOptions(subscriptionTestStore(t), render.Default(), Options{AdminToken: subscriptionTestAdmin}, verifier)
	fixture := httptest.NewServer(handler)
	defer fixture.Close()
	path := "/api/admin/subscription-origin"
	status, saved := subscriptionRequest(t, handler, "PUT", path, map[string]any{"origin": fixture.URL, "expectedRevision": 0, "applyImmediately": false}, true)
	if status != 200 || saved["draftOrigin"] != fixture.URL {
		t.Fatalf("HTTP loopback origin rejected: %d %#v", status, saved)
	}
	status, checked := subscriptionRequest(t, handler, "POST", path+"/verify", map[string]any{"expectedRevision": saved["revision"]}, true)
	if status != 200 || checked["verificationStatus"] != "verified" {
		t.Fatalf("local HTTP verification failed: %d %#v", status, checked)
	}
	status, activated := subscriptionRequest(t, handler, "POST", path+"/activate", map[string]any{"expectedRevision": checked["revision"]}, true)
	if status != 200 || activated["effectiveOrigin"] != fixture.URL {
		t.Fatalf("local HTTP activation failed: %d %#v", status, activated)
	}
}

func TestSubscriptionTemplateVerificationReachesDedicatedListener(t *testing.T) {
	allowLocalSubscriptionOriginForTest(t)
	panel, dedicated := NewWithSubscriptionListener(subscriptionTestStore(t), render.Default(), Options{
		AdminToken: subscriptionTestAdmin, SubscriptionOnlyDedicated: true,
	})
	feed := httptest.NewServer(dedicated)
	t.Cleanup(feed.Close)
	_, port, err := net.SplitHostPort(strings.TrimPrefix(feed.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/subscription-origin"
	template := "http://LOCALHOST:" + port + "/download?sub={token}"
	code, saved := subscriptionRequest(t, panel, "PUT", path, map[string]any{
		"linkTemplate": template, "applyImmediately": true, "expectedRevision": 0,
	}, true)
	if code != 200 || saved["linkTemplate"] != template || saved["verificationStatus"] != "unverified" {
		t.Fatalf("save subscription template: %d", code)
	}
	code, checked := subscriptionRequest(t, panel, "POST", path+"/verify", map[string]any{"expectedRevision": saved["revision"]}, true)
	if code != 200 || checked["linkTemplate"] != template || checked["verificationStatus"] != "verified" || checked["verifiedAt"] == nil {
		t.Fatalf("dedicated subscription listener verification: %d, state %v", code, checked["verificationStatus"])
	}
}

func TestSubscriptionDefaultOriginCanBeCheckedWithoutTemplate(t *testing.T) {
	allowLocalSubscriptionOriginForTest(t)
	s := subscriptionTestStore(t)
	registry := render.Default()
	verification := newSubscriptionVerification()
	feed := httptest.NewServer(newRouter(s, registry, Options{}, verification, true))
	t.Cleanup(feed.Close)
	options := Options{AdminToken: subscriptionTestAdmin, SubscriptionPublicOrigin: feed.URL}
	panel := newWithOptions(s, registry, options, verification)
	const path = "/api/admin/subscription-origin"
	code, before := subscriptionRequest(t, panel, "GET", path, nil, true)
	if code != 200 || before["probeAvailable"] != true || before["verificationStatus"] != "unverified" {
		t.Fatalf("initial default subscription state: %d", code)
	}
	code, checked := subscriptionRequest(t, panel, "POST", path+"/verify", map[string]any{"expectedRevision": before["revision"]}, true)
	if code != 200 || checked["verificationStatus"] != "verified" || checked["linkTemplate"] != "" {
		t.Fatalf("default subscription probe: %d", code)
	}
	options.SubscriptionPublicOrigin = "https://other.example"
	panel = newWithOptions(s, registry, options, verification)
	code, changed := subscriptionRequest(t, panel, "GET", path, nil, true)
	if code != 200 || changed["verificationStatus"] != "unverified" || changed["verifiedAt"] != nil {
		t.Fatalf("changed default subscription reused old proof: %d", code)
	}
}

func TestWriteOutputAccessAllowsPrivatePublicOriginFallback(t *testing.T) {
	s := subscriptionTestStore(t)
	now := time.Now().UTC()
	h := NewWithOptions(s, render.Default(), Options{
		AdminToken:   subscriptionTestAdmin,
		PublicOrigin: "https://192.168.1.10",
	})
	token, err := auth.Token()
	if err != nil {
		t.Fatal(err)
	}
	output := Output{ID: "lan-feed", Name: "LAN feed", Status: "published", Token: token, TokenDigest: auth.Digest(token), Artifacts: []domain.Artifact{{Content: `{"fixture":true}`}}}
	if err = s.PutUser(domain.User{ID: "operator", Name: "Operator", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err = s.Put("accounts", "operator", store.Account{ID: "operator", Name: "Operator", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Put("entitlements", "operator", service.Entitlement{UserID: "operator", StartsAt: now.Add(-time.Hour), Cycle: service.CyclePolicy{Mode: "none", Anchor: now.Add(-time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if err = s.CompareAndPutWithToken(store.TenantKind("operator", "outputs"), output.ID, nil, output, "feeds", "", output.TokenDigest, "operator/"+output.ID); err != nil {
		t.Fatal(err)
	}
	code, access := subscriptionRequest(t, h, "GET", "/api/me/outputs/lan-feed/access", nil, true)
	if code != 200 || access["feedURL"] != "https://192.168.1.10/feed/"+token {
		t.Fatalf("private PublicOrigin fallback failed: %d %#v", code, access)
	}
	// Explicitly configuring a non-public subscription origin must still be rejected.
	code, _ = subscriptionRequest(t, h, "PUT", "/api/admin/subscription-origin", map[string]any{"origin": "https://192.168.1.10", "expectedRevision": 0}, true)
	if code != 400 {
		t.Fatalf("explicit private subscription origin accepted: %d", code)
	}
}
