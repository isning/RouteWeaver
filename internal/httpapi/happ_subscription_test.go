package httpapi

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestHappSubscriptionURIProjection(t *testing.T) {
	got, err := happSubscription("vless://uuid@node.example:443#VLESS\nsocks5://user:pass@node.example:1080#SOCKS\n")
	if err != nil || got != "vless://uuid@node.example:443#VLESS\nsocks://user:pass@node.example:1080#SOCKS" {
		t.Fatalf("Happ projection = %q, %v", got, err)
	}
	for _, links := range []string{
		"http://user:secret@node.example:8080#HTTP",
		"https://node.example:443#HTTPS",
		"unknown://node.example#Unknown",
		"not-a-uri",
		"\n \n",
	} {
		if _, err := happSubscription(links); err == nil {
			t.Errorf("accepted unsupported Happ subscription %q", links)
		}
	}
}

func TestHappFeedExplicitUAAndFailClosed(t *testing.T) {
	s := subscriptionTestStore(t)
	now := time.Now()
	token := strings.Repeat("h", 43)
	output := Output{
		ID: "happ-feed", Name: "Happ test", Status: "published", Mode: render.NodesOnly,
		Token: token, TokenDigest: auth.Digest(token),
		ShareLinks: "vless://uuid@node.example:443#Node\nsocks5://user:pass@node.example:1080#SOCKS",
		Artifacts:  []domain.Artifact{{Path: "nodes.json", Content: "{}"}},
	}
	if err := s.PutUser(domain.User{ID: "operator", Name: "Operator", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("accounts", "operator", store.Account{ID: "operator", Name: "Operator", Role: "admin"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("entitlements", "operator", service.Entitlement{UserID: "operator", StartsAt: now.Add(-time.Hour), Cycle: service.CyclePolicy{Mode: "none", Anchor: now.Add(-time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CompareAndPutWithToken(store.TenantKind("operator", "outputs"), output.ID, nil, output, "feeds", "", output.TokenDigest, "operator/"+output.ID); err != nil {
		t.Fatal(err)
	}
	h := NewWithOptions(s, render.Default(), Options{AdminToken: subscriptionTestAdmin})
	expected := base64.StdEncoding.EncodeToString([]byte("vless://uuid@node.example:443#Node\nsocks://user:pass@node.example:1080#SOCKS"))
	for _, target := range []string{"/feed/" + token + "/happ", "/feed/" + token + "?format=happ", "/feed/" + token} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		if target == "/feed/"+token {
			request.Header.Set("User-Agent", "Happ/4.7.1/Android")
		}
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Body.String() != expected || response.Header().Get("Content-Disposition") != "attachment; filename=\"routeweaver-happ.txt\"" {
			t.Fatalf("Happ delivery for %s: status=%d body=%q disposition=%q", target, response.Code, response.Body.String(), response.Header().Get("Content-Disposition"))
		}
		if target == "/feed/"+token && !strings.Contains(response.Header().Get("Vary"), "User-Agent") {
			t.Fatalf("UA-negotiated Happ response is missing Vary: User-Agent: %v", response.Header().Values("Vary"))
		}
	}
	for _, agent := range []string{"Happ/4.7.1/iOS", "OtherClient/1.0"} {
		request := httptest.NewRequest(http.MethodGet, "/feed/"+token, nil)
		request.Header.Set("User-Agent", agent)
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Vary"), "User-Agent") {
			t.Fatalf("negotiated feed for %q has no cache variation: status=%d vary=%v", agent, response.Code, response.Header().Values("Vary"))
		}
	}
	output.ShareLinks = "vless://uuid@node.example:443#Node\nhttp://user:private@node.example:8080#HTTP"
	if err := s.TenantPut("operator", "outputs", output.ID, output); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/feed/" + token + "/happ", "/feed/" + token + "?format=happ"} {
		response := httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "Happ does not support HTTP proxy nodes") || strings.Contains(response.Body.String(), "private") {
			t.Fatalf("unsupported node was not safely rejected: %d %q", response.Code, response.Body.String())
		}
	}
	template := "https://subscriptions.example/feed?sub={token}"
	if err := s.Put("settings", "subscription-origin", subscriptionOriginRecord{
		subscriptionOriginState: subscriptionOriginState{LinkTemplate: template},
	}); err != nil {
		t.Fatal(err)
	}
	customPath := subscriptionTemplateURL(template, "", token, "happ")
	customURL, err := url.Parse(customPath)
	if err != nil {
		t.Fatal(err)
	}
	custom := httptest.NewRecorder()
	h.ServeHTTP(custom, httptest.NewRequest(http.MethodGet, customURL.RequestURI(), nil))
	if custom.Code != http.StatusConflict || !strings.Contains(custom.Body.String(), "Happ does not support HTTP proxy nodes") {
		t.Fatalf("custom query-token Happ link did not preserve format routing: %d %q", custom.Code, custom.Body.String())
	}
}
