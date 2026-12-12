package httpapi

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/resources"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func TestSubscriptionTemplateValidation(t *testing.T) {
	for _, v := range []string{"", "http://1.1.1.1:8080/sub/{token}", "https://example.com/download?token={token}&name=test", "https://my.ai.com/feed?sub={token}"} {
		if _, err := canonicalSubscriptionTemplate(v); err != nil {
			t.Errorf("valid %q: %v", v, err)
		}
	}
	for _, v := range []string{"ftp://example.com/{token}", "http://192.168.1.1:8080/sub/{token}", "http://127.0.0.1:8080/sub/{token}", "https://example.com/sub", "https://example.com/{token}/{token}", "https://{token}.example.com/sub", "https://user:pass@example.com/{token}", "https://example.com/api/{token}", "https://example.com/feed/prefix-{token}", "https://example.com/{unknown}/{token}"} {
		if _, err := canonicalSubscriptionTemplate(v); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
}

func TestSubscriptionPageBuildsShadowrocketImportLink(t *testing.T) {
	feedURL := "https://my.ai.com/feed?sub=token"
	output := Output{ID: "shadowrocket", Name: "unused", Mode: render.NodesOnly, ShareLinks: "vless://node.example", SingBoxAlternative: `{"outbounds":[]}`, Target: render.Target{AdapterID: "mihomo"}}
	info := subscriptionPageInfo{Title: "日常订阅 & 手机"}
	renderPage := func(value Output) string {
		w := httptest.NewRecorder()
		serveSubscriptionPage(w, value, info, feedURL, false, func(format string) string { return "/feed/" + format })
		if w.Code != http.StatusOK {
			t.Fatalf("render subscription page: %d", w.Code)
		}
		return w.Body.String()
	}
	body := renderPage(output)
	expected := "shadowrocket://add/sub://" + base64.StdEncoding.EncodeToString([]byte(feedURL)) + "?remark=" + url.QueryEscape(info.Title)
	expectedHTML := strings.ReplaceAll(html.EscapeString(expected), "+", "&#43;")
	v2rayNG := "v2rayng://install-sub?url=" + url.QueryEscape(feedURL) + "&name=" + url.QueryEscape(info.Title)
	v2rayNGHTML := strings.ReplaceAll(html.EscapeString(v2rayNG), "+", "&#43;")
	singBox := (&url.URL{Scheme: "sing-box", Host: "import-remote-profile", RawQuery: url.Values{"url": {"/feed/sing-box"}}.Encode(), Fragment: info.Title}).String()
	if !strings.Contains(body, `href="`+expectedHTML+`"`) || !strings.Contains(body, "在 Shadowrocket 中导入") ||
		!strings.Contains(body, `href="`+v2rayNGHTML+`"`) || !strings.Contains(body, "在 v2rayNG 中导入") ||
		!strings.Contains(body, `href="`+html.EscapeString(singBox)+`"`) || !strings.Contains(body, "在 sing-box 中导入") {
		t.Fatalf("subscription page is missing correctly encoded client import links: %s", body)
	}
	output.Mode = render.FullConfig
	if body := renderPage(output); strings.Contains(body, "shadowrocket://") || strings.Contains(body, "v2rayng://") {
		t.Fatalf("non-node configuration exposed a client import link: %s", body)
	}
}

func TestSubscriptionTemplateDeliveryAndRevocation(t *testing.T) {
	s := subscriptionTestStore(t)
	now := time.Now()
	token := strings.Repeat("x", 43)
	output := Output{SingBoxAlternative: `{"outbounds":[]}`, ID: "template-feed", Name: "日常订阅 <script>alert(1)</script>", Status: "published", Token: token, TokenDigest: auth.Digest(token), Artifacts: []domain.Artifact{{Path: "mihomo.json", Content: `{"template":true}`}}}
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
	const deliveryPath = "/api/admin/subscription-delivery"
	if code, state := subscriptionRequest(t, h, "GET", deliveryPath, nil, true); code != 200 || state["refreshHours"] != float64(6) {
		t.Fatalf("default delivery settings: %d %#v", code, state)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"refreshHours": 24, "revision": 0}, false); code != 401 {
		t.Fatalf("anonymous delivery settings update: %d", code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"refreshHours": 0, "revision": 0}, true); code != 400 {
		t.Fatalf("invalid interval: %d", code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"refreshHours": 24, "revision": 0}, true); code != 200 {
		t.Fatalf("save interval: %d", code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"refreshHours": 12, "revision": 0}, true); code != 409 {
		t.Fatalf("stale interval change: %d", code)
	}
	const supportURL = "http://192.168.1.10/help"
	const profileURL = "https://example.com/guide"
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"supportURL": supportURL, "revision": 1}, true); code != 200 {
		t.Fatalf("save support link: %d", code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"profilePageURL": "javascript:alert(1)", "revision": 2}, true); code != 400 {
		t.Fatalf("invalid profile link: %d", code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"profilePageURL": profileURL, "revision": 2}, true); code != 200 {
		t.Fatalf("save profile link: %d", code)
	}
	h, feedListener := NewWithSubscriptionListener(s, render.Default(), Options{AdminToken: subscriptionTestAdmin, UIDir: t.TempDir(), SubscriptionListener: &SubscriptionListenerStatus{Address: "127.0.0.1:8081", Scheme: "https"}})
	for _, path := range []string{"/", "/api/admin/subscription-delivery", "/api/auth/me", "/api/app.webmanifest", "/api/agent/instances/example/desired"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Authorization", "Bearer "+subscriptionTestAdmin)
		response := httptest.NewRecorder()
		feedListener.ServeHTTP(response, request)
		if response.Code != 404 {
			t.Fatalf("dedicated listener exposed %s: %d", path, response.Code)
		}
	}
	code, origin := subscriptionRequest(t, h, "GET", "/api/admin/subscription-origin", nil, true)
	listener, _ := origin["subscriptionListener"].(map[string]any)
	if code != 200 || listener["address"] != "127.0.0.1:8081" || listener["scheme"] != "https" {
		t.Fatalf("missing dedicated listener status: %d", code)
	}
	strictUI := t.TempDir()
	const index = "<!doctype html><title>RouteWeaver</title>"
	if err := os.WriteFile(filepath.Join(strictUI, "index.html"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	strictPanel, strictFeed := NewWithSubscriptionListener(s, render.Default(), Options{
		AdminToken: subscriptionTestAdmin, UIDir: strictUI,
		SubscriptionOnlyDedicated: true, SubscriptionPublicOrigin: "https://feeds.example",
	})
	panelPage := httptest.NewRecorder()
	strictPanel.ServeHTTP(panelPage, httptest.NewRequest("GET", "/settings", nil))
	if panelPage.Code != 200 || panelPage.Body.String() != index {
		t.Fatalf("strict panel lost normal SPA fallback: %d", panelPage.Code)
	}
	code, access := subscriptionRequest(t, strictPanel, "GET", "/api/me/outputs/template-feed/access", nil, true)
	if code != 200 || access["feedURL"] != "https://feeds.example/feed/"+token {
		t.Fatalf("incorrect dedicated link default: %d", code)
	}
	revision := 0
	for _, template := range []string{"http://1.1.1.1:8080/sub/{token}?name=test", "https://example.com/download?token={token}&name=test", "https://my.ai.com/feed/{token}/bundle?name=test", "https://my.ai.com/feed?sub={token}"} {
		code, state := subscriptionRequest(t, h, "PUT", "/api/admin/subscription-origin", map[string]any{"origin": "", "linkTemplate": template, "applyImmediately": true, "expectedRevision": revision}, true)
		if code != 200 {
			t.Fatalf("save %d %#v", code, state)
		}
		revision++
		_, access := subscriptionRequest(t, h, "GET", "/api/me/outputs/template-feed/access", nil, true)
		expected := strings.ReplaceAll(template, "{token}", token)
		if access["feedURL"] != expected {
			t.Fatalf("access %#v", access)
		}
		for _, target := range []string{access["feedPath"].(string), "/feed/" + token} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
			if w.Code != 200 || w.Body.String() != output.Artifacts[0].Content {
				t.Fatalf("delivery status or body changed: %d", w.Code)
			}
			header := w.Header()
			title := "base64:" + base64.StdEncoding.EncodeToString([]byte(output.Name))
			if header.Get("Profile-Update-Interval") != "24" {
				t.Fatal("saved refresh interval missing from feed")
			}
			if header.Get("Support-Url") != supportURL || header.Get("Profile-Web-Page-Url") != profileURL {
				t.Fatal("configured subscription links missing from feed")
			}
			if header.Get("Profile-Title") != title || header.Get("Content-Disposition") != `attachment; filename="mihomo.json"` {
				t.Fatal("subscription title or filename missing from delivery")
			}
		}
		for _, target := range []string{access["feedPath"].(string), "/feed/" + token} {
			w := httptest.NewRecorder()
			feedListener.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
			if w.Code != 200 || w.Body.String() != output.Artifacts[0].Content ||
				w.Header().Get("Profile-Update-Interval") != "24" {
				t.Fatalf("dedicated subscription delivery changed: %d", w.Code)
			}
		}
		for _, target := range []string{access["feedPath"].(string), "/feed/" + token} {
			panelResponse := httptest.NewRecorder()
			strictPanel.ServeHTTP(panelResponse, httptest.NewRequest("GET", target, nil))
			if panelResponse.Code != 404 {
				t.Fatalf("strict panel served feed: %d", panelResponse.Code)
			}
			feedResponse := httptest.NewRecorder()
			strictFeed.ServeHTTP(feedResponse, httptest.NewRequest("GET", target, nil))
			if feedResponse.Code != 200 || feedResponse.Body.String() != output.Artifacts[0].Content {
				t.Fatalf("strict dedicated listener did not serve feed: %d", feedResponse.Code)
			}
		}
		alternate, err := url.Parse(access["singBoxURL"].(string))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{alternate.RequestURI(), "/feed/" + token + "/sing-box"} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set("Accept", "text/html")
			h.ServeHTTP(w, r)
			if w.Code != 200 || w.Body.String() != output.SingBoxAlternative ||
				w.Header().Get("Content-Disposition") != `attachment; filename="sing-box.json"` {
				t.Fatalf("explicit alternate delivery failed: %d", w.Code)
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", access["bundlePath"].(string), nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
			t.Fatalf("bundle route missing: %s", w.Body.String())
		}
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"supportURL": "", "revision": 3}, true); code != 200 {
		t.Fatalf("clear support link: %d", code)
	}
	cleared := httptest.NewRecorder()
	h.ServeHTTP(cleared, httptest.NewRequest("GET", "/feed/"+token, nil))
	if cleared.Code != 200 || cleared.Header().Get("Support-Url") != "" || cleared.Header().Get("Profile-Web-Page-Url") != profileURL {
		t.Fatal("clearing support link changed unrelated delivery settings")
	}
	pageRequest := func(path, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	customPath := "/feed?sub=" + token
	probeServer := httptest.NewServer(h)
	defer probeServer.Close()
	head := func(path string, status int) {
		t.Helper()
		response, err := probeServer.Client().Head(probeServer.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || len(body) != 0 || response.StatusCode != status {
			t.Fatalf("subscription HEAD returned HTTP %d, body length %d, error %v", response.StatusCode, len(body), err)
		}
		if status == http.StatusOK && (response.Header.Get("Profile-Update-Interval") != "24" ||
			!strings.Contains(response.Header.Get("Content-Disposition"), "mihomo.json")) {
			t.Fatal("HEAD omitted subscription headers")
		}
		if status != http.StatusOK && response.Header.Get("Profile-Title") != "" {
			t.Fatal("unavailable subscription exposed its title")
		}
	}
	before, err := s.SubscriptionFetches("operator", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	head(customPath, http.StatusOK)
	head("/feed/"+token, http.StatusOK)
	after, err := s.SubscriptionFetches("operator", time.Now())
	if err != nil || !slices.Equal(before.Items, after.Items) {
		t.Fatal("HEAD changed the subscription fetch history")
	}

	if w := pageRequest(customPath, "text/html"); w.Code != 200 || w.Body.String() != output.Artifacts[0].Content {
		t.Fatal("disabled built-in page changed browser delivery")
	}
	infoPath := "/feed/info/download?sub=" + token
	if w := pageRequest(infoPath, "application/json"); w.Code != 404 {
		t.Fatalf("disabled metadata: %d", w.Code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"builtInProfilePage": true, "revision": 4}, true); code != 200 {
		t.Fatalf("enable built-in page: %d", code)
	}
	builtInPage := pageRequest(customPath, "text/html")
	if builtInPage.Code != 200 || !strings.Contains(builtInPage.Body.String(), `id="subscription-title">日常订阅 &lt;script&gt;alert(1)&lt;/script&gt;</h1>`) {
		t.Fatalf("built-in page did not render escaped subscription data: %d %s", builtInPage.Code, builtInPage.Body.String())
	}
	for _, template := range []string{"https://my.ai.com/team%2Fwest/{token}%2F?name=test", "https://my.ai.com/feed/{token}/bundle?name=test", "https://my.ai.com/feed/{token}?name=test", "https://my.ai.com/feed?sub={token}"} {
		if code, _ := subscriptionRequest(t, h, "PUT", "/api/admin/subscription-origin", map[string]any{
			"linkTemplate": template, "applyImmediately": true, "expectedRevision": revision,
		}, true); code != http.StatusOK {
			t.Fatalf("save overlapping subscription template: %d", code)
		}
		revision++
		if strings.Contains(template, "%2F") {
			base := "/team%2Fwest/" + token + "%2F"
			page := pageRequest(base+"?name=test", "text/html")
			if page.Code != http.StatusOK ||
				!strings.Contains(page.Body.String(), base+"/config?name=test") ||
				!strings.Contains(page.Body.String(), base+"/info?name=test") {
				t.Fatal("subscription page changed the escaped template path")
			}
			download := pageRequest(base+"/config?name=test", "application/json")
			if download.Code != http.StatusOK || download.Body.String() != output.Artifacts[0].Content {
				t.Fatal("escaped template configuration link did not deliver the published output")
			}
		}
		if strings.Contains(template, "{token}?") {
			legacy := "/feed/" + token
			page := pageRequest(legacy+"?name=test", "text/html")
			if page.Code != http.StatusOK ||
				!strings.Contains(page.Body.String(), legacy+"/config?name=test") ||
				!strings.Contains(page.Body.String(), legacy+"/info?name=test") {
				t.Fatal("template page omitted its query parameters")
			}
			download := pageRequest(legacy+"/config?name=test", "application/json")
			if download.Code != http.StatusOK || download.Body.String() != output.Artifacts[0].Content {
				t.Fatal("template page configuration link did not deliver the published output")
			}
			oldPage := pageRequest(legacy, "text/html")
			if oldPage.Code != http.StatusOK || !strings.Contains(oldPage.Body.String(), legacy+"/config") ||
				strings.Contains(oldPage.Body.String(), legacy+"/config?name=test") {
				t.Fatal("legacy page did not preserve its original download path")
			}
		}
		if strings.Contains(template, "/bundle?") {
			legacyBundle := "/feed/" + token + "/bundle"
			page := pageRequest(legacyBundle+"?name=test", "text/html")
			if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), legacyBundle+"/config?name=test") {
				t.Fatal("overlapping template did not show the matching configuration link")
			}
			download := pageRequest(legacyBundle+"/config?name=test", "application/json")
			if download.Code != http.StatusOK || download.Body.String() != output.Artifacts[0].Content {
				t.Fatal("template configuration link did not deliver the published output")
			}
			bundle := pageRequest(legacyBundle, "*/*")
			if bundle.Code != http.StatusOK || bundle.Header().Get("Content-Type") != "application/zip" {
				t.Fatal("legacy bundle path did not deliver ZIP")
			}
		}
	}

	for _, path := range []string{customPath, "/feed/" + token} {
		w := pageRequest(path, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
		headRequest := httptest.NewRequest(http.MethodHead, path, nil)
		headRequest.Header.Set("Accept", "text/html")
		head := httptest.NewRecorder()
		h.ServeHTTP(head, headRequest)
		if head.Code != http.StatusOK || head.Body.Len() != 0 {
			t.Fatalf("HTML HEAD returned HTTP %d with %d bytes", head.Code, head.Body.Len())
		}
		for _, name := range []string{"Content-Type", "Content-Security-Policy", "X-Robots-Tag", "Cache-Control", "Referrer-Policy", "Vary"} {
			if head.Header().Get(name) != w.Header().Get(name) {
				t.Errorf("HTML HEAD header %s differs from GET", name)
			}
		}
		body := w.Body.String()
		downloadPath := func(format string) string {
			if path == customPath {
				return "/feed/" + format + "/download?sub=" + token
			}
			return path + "/" + format
		}
		expectedFeedURL := path
		if path == customPath {
			expectedFeedURL = "https://my.ai.com/feed?sub=" + token
		}
		expectedInfoPath := downloadPath("info")
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
			w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" ||
			!strings.Contains(body, "日常订阅 &lt;script&gt;") || strings.Contains(body, output.Artifacts[0].Content) ||
			!strings.Contains(body, `value="`+expectedFeedURL+`" readonly`) ||
			!strings.Contains(body, "复制订阅链接") || !strings.Contains(body, `href="`+downloadPath("bundle")+`"`) ||
			!strings.Contains(body, `href="`+downloadPath("config")+`"`) ||
			!strings.Contains(body, `href="`+downloadPath("sing-box")+`"`) || !strings.Contains(body, "下载 sing-box 配置") ||
			strings.Contains(body, "下载 Mihomo 配置") || strings.Contains(body, "下载 Xray 配置") || !strings.Contains(body, `<link rel="alternate" type="application/json" href="`+expectedInfoPath+`">`) {
			t.Fatalf("invalid built-in page response: %d", w.Code)
		}
		if download := pageRequest(downloadPath("config"), "text/html"); download.Code != 200 || download.Body.String() != output.Artifacts[0].Content {
			t.Fatalf("page configuration download returned %d", download.Code)
		}
		_, script, found := strings.Cut(body, "<script>")
		script, _, closed := strings.Cut(script, "</script>")
		hash := sha256.Sum256([]byte(script))
		if !found || !closed || !strings.Contains(w.Header().Get("Content-Security-Policy"),
			"'sha256-"+base64.StdEncoding.EncodeToString(hash[:])+"'") {
			t.Fatal("subscription page script does not match its CSP")
		}
		for _, accept := range []string{
			"text/html;q=0,application/json",
			"text/html;q=0.3,application/json;q=0.9",
			"text/html;q=0.3,application/*;q=0.9",
			"text/html;q=0.3,*/*;q=0.9",
			"application/json;q=0.9,text/html;q=0.3",
			"text/html;q=NaN,*/*",
			"*/*",
		} {
			w = pageRequest(path, accept)
			if w.Code != 200 || w.Body.String() != output.Artifacts[0].Content ||
				w.Header().Get("Profile-Web-Page-Url") != "https://my.ai.com"+customPath || w.Header().Get("Vary") != "Accept" {
				t.Fatalf("invalid client config response for %q: %d", accept, w.Code)
			}
		}
		if w = pageRequest(path, "application/json;q=0.2,application/*;q=0.9,*/*,text/html;q=0.8"); w.Code != 200 ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("higher preferred HTML did not receive the page: %d", w.Code)
		}
	}
	if w := pageRequest("/feed/sing-box/download?sub="+token, "text/html"); w.Code != 200 || w.Body.String() != output.SingBoxAlternative {
		t.Fatalf("browser alternate download: %d", w.Code)
	}
	for _, path := range []string{"/feed/config/download?sub=" + token, "/feed/" + token + "/config"} {
		w := pageRequest(path, "text/html")
		if w.Code != 200 || w.Body.String() != output.Artifacts[0].Content ||
			w.Header().Get("Content-Disposition") != `attachment; filename="mihomo.json"` {
			t.Fatalf("browser configuration download: %d", w.Code)
		}
	}
	const displayTitle = "自定义订阅标题"
	const announcement = "维护通知\n<img src=x onerror=alert(1)>"
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"profileTitle": displayTitle, "revision": 5}, true); code != 200 {
		t.Fatalf("set display title: %d", code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"announcement": announcement, "revision": 6}, true); code != 200 {
		t.Fatalf("set announcement: %d", code)
	}
	if w := pageRequest(customPath, "text/html"); w.Code != 200 || !strings.Contains(w.Body.String(), `<h1 id="subscription-title">`+displayTitle+"</h1>") ||
		!strings.Contains(w.Body.String(), "维护通知\n&lt;img") || strings.Contains(w.Body.String(), "<img src=x") {
		t.Fatal("page did not render escaped subscription presentation")
	}
	if w := pageRequest(customPath, "application/json"); w.Code != 200 ||
		w.Header().Get("Profile-Title") != "base64:"+base64.StdEncoding.EncodeToString([]byte(displayTitle)) ||
		w.Header().Get("Announce") != "base64:"+base64.StdEncoding.EncodeToString([]byte(announcement)) {
		t.Fatal("client did not receive updated title and announcement")
	}
	for _, path := range []string{infoPath, "/feed/" + token + "/info"} {
		w := pageRequest(path, "text/html")
		var info map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &info) != nil ||
			info["title"] != displayTitle || info["announcement"] != announcement || len(info) != 2 ||
			w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), token) {
			t.Fatalf("invalid public metadata response: %d", w.Code)
		}
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{"announcement": "", "revision": 7}, true); code != 200 {
		t.Fatalf("clear announcement: %d", code)
	}
	if w := pageRequest(customPath, "application/json"); w.Code != 200 || w.Header().Get("Announce") != "" {
		t.Fatal("cleared announcement still delivered")
	}
	withAlternates := output
	withAlternates.Mode = render.FullConfig
	withAlternates.MihomoAlternative = `{"proxies":[]}`
	withAlternates.XrayFullConfig = `{"inbounds":[],"outbounds":[]}`
	if err := s.TenantPut("operator", "outputs", output.ID, withAlternates); err != nil {
		t.Fatal(err)
	}
	for _, alternate := range []struct{ kind, label, content string }{
		{"mihomo", "下载 Mihomo 配置", withAlternates.MihomoAlternative},
		{"xray", "下载 Xray 配置", withAlternates.XrayFullConfig},
	} {
		path := "/feed/" + alternate.kind + "/download?sub=" + token
		page := pageRequest(customPath, "text/html")
		if page.Code != 200 || !strings.Contains(page.Body.String(), path) || !strings.Contains(page.Body.String(), alternate.label) {
			t.Fatalf("missing browser link for %s", alternate.kind)
		}
		if file := pageRequest(path, "text/html"); file.Code != 200 || file.Body.String() != alternate.content {
			t.Fatalf("browser download for %s returned %d", alternate.kind, file.Code)
		}
	}
	for _, requested := range []struct{ format, content string }{
		{"json", withAlternates.SingBoxAlternative},
		{"clash", withAlternates.MihomoAlternative},
	} {
		path := customPath + "&format=" + requested.format
		if !strings.Contains(customPath, "?") {
			path = customPath + "?format=" + requested.format
		}
		response := pageRequest(path, "application/json")
		if response.Code != http.StatusOK || response.Body.String() != requested.content || response.Header().Get("Vary") != "" {
			t.Fatalf("explicit %s format returned %d (%s) or unexpected content", requested.format, response.Code, response.Body.String())
		}
	}
	for _, query := range []string{"format=unknown", "format=json&format=clash"} {
		path := customPath + "&" + query
		if !strings.Contains(customPath, "?") {
			path = customPath + "?" + query
		}
		if response := pageRequest(path, "application/json"); response.Code != http.StatusBadRequest {
			t.Fatalf("invalid explicit format %q returned %d", query, response.Code)
		}
	}
	if response := pageRequest("/feed/"+token+"?format=%", "application/json"); response.Code != http.StatusBadRequest {
		t.Fatalf("malformed explicit format returned %d", response.Code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{
		"mihomoClientPattern": "[", "revision": 8,
	}, true); code != http.StatusBadRequest {
		t.Fatalf("invalid custom client pattern returned %d", code)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{
		"detectClientFormat": true, "mihomoClientPattern": "^CustomClash/", "singBoxClientPattern": "^CustomBox/", "revision": 8,
	}, true); code != http.StatusOK {
		t.Fatalf("save custom client patterns: %d", code)
	}
	for _, client := range []struct{ agent, expected string }{
		{"CustomClash/1", withAlternates.MihomoAlternative},
		{"CustomBox/1", withAlternates.SingBoxAlternative},
		{"NekoBox/Android/1.2.9 (Prefer ClashMeta Format)", withAlternates.MihomoAlternative},
		{"NekoBox/PC/3.23 (Prefer ClashMeta Format)", withAlternates.MihomoAlternative},
		{"NekoBox/Android/1.2.9 (Prefer sing-box Format)", withAlternates.SingBoxAlternative},
		{"NekoBox/PC/3.23 (Prefer sing-box Format)", withAlternates.SingBoxAlternative},
		{"HiddifyNext", withAlternates.SingBoxAlternative},
		{"HiddifyNext/5.5.5", withAlternates.SingBoxAlternative},
		{"SFI/1.0.5 (ios arm64e 26.3.1; sing-box 1.13.0; language zh-Hans-CN)", withAlternates.SingBoxAlternative},
		{"SFA/1.0.5 (android arm64 15; sing-box 1.13.0; language zh-Hans-CN)", withAlternates.SingBoxAlternative},
		{"SFM/1.3.6 (macos aarch64 26.3.1; sing-box 1.13.0; language zh-Hans-CN)", withAlternates.SingBoxAlternative},
		{"SFT/1.3.6 (tvos arm64 17.0; sing-box 1.13.0; language zh-Hans-CN)", withAlternates.SingBoxAlternative},
		{"SFL (sing-box 1.14.1; language zh_CN)", withAlternates.SingBoxAlternative},
		{"SFW (sing-box 1.14.1; language en_US)", withAlternates.SingBoxAlternative},
		{"clash.meta", withAlternates.MihomoAlternative},
		{"Clash.Meta/1.18.0", withAlternates.MihomoAlternative},
		{"clash-verge/v2.4.5", withAlternates.MihomoAlternative},
		{"Stash", withAlternates.MihomoAlternative},
		{"Stash/3.2.0", withAlternates.MihomoAlternative},
		{"Mihomo/1.19.32", withAlternates.MihomoAlternative},
		{"FlClash/0.8.75", withAlternates.MihomoAlternative},
		{"Clash/1.18.0", output.Artifacts[0].Content},
		{"NotClash-Verge/2.4.5", output.Artifacts[0].Content},
		{"NotStash/3.2.0", output.Artifacts[0].Content},
		{"NotClash.Meta/1.18.0", output.Artifacts[0].Content},
		{"NotNekoBox/Android/1.2.9 (Prefer ClashMeta Format)", output.Artifacts[0].Content},
		{"NekoBox/Android/1.2.9 (Prefer share links Format)", output.Artifacts[0].Content},
		{"NekoBox/PC/3.23 (Prefer share links Format)", output.Artifacts[0].Content},
		{"NekoBox/Android/1.2.9 (Prefer sing-box Outbound Format)", output.Artifacts[0].Content},
		{"NotHiddifyNext/5.5.5", output.Artifacts[0].Content},
		{"NotSFI/1.0.5", output.Artifacts[0].Content},
		{"SFIX/1.0.5", output.Artifacts[0].Content},
		{"SFW (sing-box beta; language en_US)", output.Artifacts[0].Content},
		{"NotSFW (sing-box 1.14.1; language en_US)", output.Artifacts[0].Content},
		{"Unknown/1", output.Artifacts[0].Content},
	} {
		for _, path := range []string{customPath, "/feed/" + token} {
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set("User-Agent", client.agent)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK || w.Body.String() != client.expected ||
				!slices.Contains(w.Header().Values("Vary"), "User-Agent") {
				t.Fatalf("unexpected format for %s at %s: HTTP %d body %q", client.agent, path, w.Code, w.Body.String())
			}
		}
	}
	shareOnly := withAlternates
	shareOnly.Mode = render.NodesOnly
	shareOnly.ShareLinks = "vless://user@node.example:443#node"
	shareOnly.ShadowrocketShareLinks = "ss://Y2lwaGVyOnRlc3Q@node.example:8388#node"
	shareOnly.MihomoAlternative = ""
	shareOnly.SingBoxAlternative = ""
	shareOnly.XrayFullConfig = ""
	if err := s.TenantPut("operator", "outputs", output.ID, shareOnly); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"NekoBox/Android/1.2.9 (Prefer share links Format)", "NekoBox/PC/3.23 (Prefer share links Format)"} {
		r := httptest.NewRequest("GET", customPath, nil)
		r.Header.Set("User-Agent", agent)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.String() != shareOnly.ShareLinks || !slices.Contains(w.Header().Values("Vary"), "User-Agent") {
			t.Fatalf("NekoBox share-link preference returned %d %q", w.Code, w.Body.String())
		}
	}
	for _, agent := range []string{"Nekoray/4.0", "Streisand/1.0"} {
		r := httptest.NewRequest("GET", customPath, nil)
		r.Header.Set("User-Agent", agent)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.String() != base64.StdEncoding.EncodeToString([]byte(shareOnly.ShareLinks)) ||
			!slices.Contains(w.Header().Values("Vary"), "User-Agent") {
			t.Fatalf("%s subscription returned %d %q", agent, w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest("GET", customPath, nil)
	r.Header.Set("User-Agent", "Shadowrocket/2.2.4")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Body.String() != base64.StdEncoding.EncodeToString([]byte(shareOnly.ShadowrocketShareLinks)) || !slices.Contains(w.Header().Values("Vary"), "User-Agent") {
		t.Fatalf("Shadowrocket subscription returned %d %q", w.Code, w.Body.String())
	}
	r = httptest.NewRequest("GET", customPath, nil)
	r.Header.Set("User-Agent", "NotShadowrocket/2.2.4")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || w.Body.String() != output.Artifacts[0].Content {
		t.Fatalf("unmatched client received Shadowrocket variant: %d %q", w.Code, w.Body.String())
	}
	// A configured match can select the primary format even when this
	// User-Agent normally selects an available alternate.
	withPrimary := output
	withPrimary.Target = render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	if err := s.TenantPut("operator", "outputs", output.ID, withPrimary); err != nil {
		t.Fatal(err)
	}
	if code, _ := subscriptionRequest(t, h, "PUT", deliveryPath, map[string]any{
		"mihomoClientPattern": "^sing-box/", "revision": 9,
	}, true); code != http.StatusOK {
		t.Fatalf("save override for primary format: %d", code)
	}
	r = httptest.NewRequest("GET", customPath, nil)
	r.Header.Set("User-Agent", "sing-box/1.14.4")
	primary := httptest.NewRecorder()
	h.ServeHTTP(primary, r)
	if primary.Code != http.StatusOK || primary.Body.String() != output.Artifacts[0].Content {
		t.Fatalf("configured primary format did not take precedence: %d", primary.Code)
	}
	for _, format := range []string{"mihomo", "sing-box", "xray"} {
		withPrimary.Mode = render.FullConfig
		withPrimary.Target.AdapterID = format
		withPrimary.MihomoAlternative, withPrimary.SingBoxAlternative = "", ""
		if err := s.TenantPut("operator", "outputs", output.ID, withPrimary); err != nil {
			t.Fatal(err)
		}
		path := "/feed/" + format + "/download?sub=" + token
		page := pageRequest(customPath, "text/html")
		if page.Code != 200 || !strings.Contains(page.Body.String(), `class="primary" href="`+path+`"`) {
			t.Fatalf("missing primary download for %s: %d", format, page.Code)
		}
		if file := pageRequest(path, "text/html"); file.Code != 200 || file.Body.String() != output.Artifacts[0].Content {
			t.Fatalf("primary format %s downloaded with status %d", format, file.Code)
		}
	}
	withLocalRules := withAlternates
	withLocalRules.ResourceFiles = []resources.RuleFile{{}}
	if err := s.TenantPut("operator", "outputs", output.ID, withLocalRules); err != nil {
		t.Fatal(err)
	}
	if w := pageRequest(customPath, "text/html"); w.Code != 200 ||
		strings.Contains(w.Body.String(), "/feed/config/download") ||
		strings.Contains(w.Body.String(), `id="subscription-link"`) ||
		strings.Contains(w.Body.String(), "下载 sing-box 配置") || strings.Contains(w.Body.String(), "下载 Mihomo 配置") ||
		strings.Contains(w.Body.String(), "下载 Xray 配置") || !strings.Contains(w.Body.String(), "下载配置包") {
		t.Fatal("subscription with local rules must only offer a bundle")
	}
	if w := pageRequest("/feed/config/download?sub="+token, "text/html"); w.Code != 409 {
		t.Fatalf("configuration alone cannot deliver local rules: %d", w.Code)
	}
	if err := s.TenantPut("operator", "outputs", output.ID, output); err != nil {
		t.Fatal(err)
	}
	if code, _ := subscriptionRequest(t, h, "POST", "/api/me/outputs/template-feed/rotate", map[string]any{}, true); code != 200 {
		t.Fatalf("rotate: %d", code)
	}
	head(customPath, http.StatusNotFound)
	head("/feed/"+token, http.StatusNotFound)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/feed?sub="+token, nil))
	if w.Code != 404 || w.Header().Get("Profile-Title") != "" {
		t.Fatalf("revoked token: %d", w.Code)
	}
	if w := pageRequest(customPath, "text/html"); w.Code != 404 || strings.Contains(w.Body.String(), "日常订阅") {
		t.Fatalf("revoked page: %d", w.Code)
	}
	if w := pageRequest("/feed/config/download?sub="+token, "text/html"); w.Code != 404 {
		t.Fatalf("revoked download: %d", w.Code)
	}
	if w := pageRequest(infoPath, "application/json"); w.Code != 404 || strings.Contains(w.Body.String(), displayTitle) {
		t.Fatalf("revoked metadata: %d", w.Code)
	}
	if w := pageRequest("/feed/sing-box/download?sub="+token, "application/json"); w.Code != 404 {
		t.Fatalf("revoked alternate download: %d", w.Code)
	}
	if code, _ := subscriptionRequest(t, strictPanel, "PUT", "/api/admin/subscription-origin", map[string]any{
		"linkTemplate": "", "applyImmediately": true, "expectedRevision": revision,
	}, true); code != 200 {
		t.Fatalf("restore dedicated default: %d", code)
	}
	code, rotated := subscriptionRequest(t, strictPanel, "GET", "/api/me/outputs/template-feed/access", nil, true)
	feedPath, _ := rotated["feedPath"].(string)
	feedURL, _ := rotated["feedURL"].(string)
	if code != 200 || feedPath == "" || feedURL != "https://feeds.example"+feedPath {
		t.Fatalf("incorrect default subscription after rotation: %d", code)
	}
	clientResponse := httptest.NewRecorder()
	strictFeed.ServeHTTP(clientResponse, httptest.NewRequest("GET", feedPath, nil))
	if clientResponse.Code != 200 || clientResponse.Header().Get("Profile-Web-Page-Url") != feedURL {
		t.Fatalf("default profile header did not use the dedicated origin: %d", clientResponse.Code)
	}
	browserRequest := httptest.NewRequest("GET", feedPath, nil)
	browserRequest.Header.Set("Accept", "text/html")
	browserResponse := httptest.NewRecorder()
	strictFeed.ServeHTTP(browserResponse, browserRequest)
	if browserResponse.Code != 200 || !strings.Contains(browserResponse.Body.String(), `value="`+feedURL+`" readonly`) {
		t.Fatalf("default profile page did not offer the dedicated link: %d", browserResponse.Code)
	}
}

func TestSubscriptionCustomHeadersAndGzipDelivery(t *testing.T) {
	s := subscriptionTestStore(t)
	now := time.Now()
	token := strings.Repeat("g", 43)
	output := Output{ID: "compressed-feed", Name: "Compressed", Status: "published", Token: token,
		TokenDigest: auth.Digest(token), Artifacts: []domain.Artifact{{Path: "profile.json", Content: `{"outbounds":[{"type":"direct"}]}`}}}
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
	settingsPath := "/api/admin/subscription-delivery"
	custom := map[string]string{"X-Subscription-Source": "RouteWeaver", "X-Request-Trace": "enabled"}
	if code, _ := subscriptionRequest(t, h, "PUT", settingsPath, map[string]any{"responseHeaders": custom, "gzipCompression": true, "revision": 0}, true); code != 200 {
		t.Fatalf("save custom delivery options: %d", code)
	}
	for _, invalid := range []map[string]string{
		{"Content-Type": "text/plain"},
		{"Cache-Control": "public"},
		{"Profile-Title": "spoofed"},
		{"X-Frame-Options": "ALLOWALL"},
		{"X-Test": "ok\r\nInjected: yes"},
		{"X-Test": "one", "x-test": "two"},
	} {
		if code, _ := subscriptionRequest(t, h, "PUT", settingsPath, map[string]any{"responseHeaders": invalid, "revision": 1}, true); code != http.StatusBadRequest {
			t.Fatalf("unsafe custom response headers accepted: %#v (%d)", invalid, code)
		}
	}
	path := "/feed/" + token
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Accept-Encoding", "br, gzip;q=0.8")
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Content-Encoding") != "gzip" ||
		!strings.Contains(response.Header().Get("Vary"), "Accept-Encoding") ||
		response.Header().Get("Cache-Control") != "no-store" ||
		response.Header().Get("X-Subscription-Source") != "RouteWeaver" || response.Header().Get("X-Request-Trace") != "enabled" {
		t.Fatalf("gzip/custom headers missing: status=%d headers=%v", response.Code, response.Header())
	}
	reader, err := gzip.NewReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(reader)
	if closeErr := reader.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || string(plain) != output.Artifacts[0].Content {
		t.Fatalf("compressed subscription body mismatch: %q, %v", plain, err)
	}
	request = httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Accept-Encoding", "gzip;q=0, identity")
	response = httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Content-Encoding") != "" || response.Body.String() != output.Artifacts[0].Content {
		t.Fatalf("gzip q=0 was not respected: status=%d headers=%v body=%q", response.Code, response.Header(), response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Accept-Encoding", "gzip;q=0, identity;q=0")
	response = httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusNotAcceptable || !strings.Contains(response.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("unacceptable encodings were served: status=%d headers=%v", response.Code, response.Header())
	}
	request = httptest.NewRequest(http.MethodHead, path, nil)
	request.Header.Set("Accept-Encoding", "gzip")
	response = httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.Len() != 0 || response.Header().Get("Content-Encoding") != "gzip" ||
		!strings.Contains(response.Header().Get("Vary"), "Accept-Encoding") || response.Header().Get("Cache-Control") != "no-store" ||
		response.Header().Get("X-Subscription-Source") != "RouteWeaver" {
		t.Fatalf("HEAD did not mirror gzip/custom metadata: status=%d headers=%v body=%q", response.Code, response.Header(), response.Body.String())
	}
}

func TestSubscriptionPageUsesPlatformTimezone(t *testing.T) {
	s := subscriptionTestStore(t)
	if err := s.Put("settings", "platform", Settings{Timezone: "Asia/Tokyo"}); err != nil {
		t.Fatal(err)
	}
	h := &server{s: s}
	expiry := time.Date(2030, 1, 1, 18, 30, 0, 0, time.UTC)
	overview := &Overview{}
	overview.Entitlement.ExpiresAt = &expiry
	output := Output{Name: "Fixture"}
	info := h.newSubscriptionPageInfo(output, overview, subscriptionDeliverySettings{})
	if info.ExpiryLabel != "2030-01-02 03:30 UTC+09:00" || !info.ExpiresAt.Equal(expiry) {
		t.Fatalf("expiry shown as %q", info.ExpiryLabel)
	}
	response := httptest.NewRecorder()
	serveSubscriptionPage(response, output, info, "/feed/example", false, func(format string) string { return "/feed/example/" + format })
	if response.Code != 200 ||
		!strings.Contains(html.UnescapeString(response.Body.String()), `<time datetime="2030-01-01T18:30:00Z">2030-01-02 03:30 UTC+09:00</time>`) {
		t.Fatalf("subscription page did not render the timezone-adjusted expiry: %d", response.Code)
	}
}

func TestSubscriptionPageResolvesRelativeImportURLsWithoutCanParse(t *testing.T) {
	if strings.Contains(subscriptionPageScript, "URL.canParse") {
		t.Fatal("subscription_page.js must not rely on URL.canParse for older mobile WebViews")
	}
	if !strings.Contains(subscriptionPageScript, "window.location.origin") || !strings.Contains(subscriptionPageScript, "data-import-client") {
		t.Fatal("subscription_page.js must resolve relative client import URLs against window.location.origin")
	}
	output := Output{ID: "rel-import", Name: "Rel", Mode: render.NodesOnly, ShareLinks: "vless://node.example", SingBoxAlternative: `{"outbounds":[]}`, Target: render.Target{AdapterID: "mihomo"}}
	w := httptest.NewRecorder()
	serveSubscriptionPage(w, output, subscriptionPageInfo{Title: "Rel"}, "/feed/tok", false, func(format string) string { return "/feed/tok/" + format })
	body := w.Body.String()
	for _, want := range []string{
		`data-import-client="shadowrocket" data-import-url="/feed/tok"`,
		`data-import-client="v2rayng" data-import-url="/feed/tok"`,
		`data-import-client="sing-box" data-import-url="/feed/tok/sing-box"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in subscription page", want)
		}
	}
}

func TestSubscriptionTemplateRejectsXHwidHeadersAndCachesRegexes(t *testing.T) {
	for _, header := range []string{"X-HWID", "X-Hwid-Active", "X-Hwid-Limit", "x-hwid-custom"} {
		if _, err := validateSubscriptionResponseHeaders(map[string]string{header: "1"}); err == nil {
			t.Fatalf("reserved header %q was accepted", header)
		}
	}
	tmpl := "https://sub.example.com/custom/{token}"
	srvA := &server{}
	srvB := &server{}
	first := srvA.subscriptionTemplates.get(101, tmpl)
	second := srvA.subscriptionTemplates.get(101, tmpl)
	if len(first) == 0 || len(first) != len(second) || first[0].pattern != second[0].pattern {
		t.Fatal("compiled template regexes were not cached for the same revision")
	}
	other := srvB.subscriptionTemplates.get(101, "https://other.example.com/custom/{token}")
	if len(other) == 0 || srvA.subscriptionTemplates.get(101, tmpl)[0].pattern != first[0].pattern {
		t.Fatal("separate server instances must not thrash each other's template regex cache")
	}
	third := srvA.subscriptionTemplates.get(102, tmpl)
	if third[0].pattern == first[0].pattern {
		t.Fatal("compiled template cache did not refresh on revision change")
	}
}
