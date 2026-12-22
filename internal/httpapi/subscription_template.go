package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
)

const templateMarker = "routeweavertokenplaceholder"

func canonicalSubscriptionTemplate(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	invalid := errors.New("subscription link template must be an HTTP or HTTPS URL containing exactly one {token} in its path or query")
	if strings.Contains(raw, templateMarker) || strings.ContainsAny(raw, " \t\r\n") || len(raw) > 2048 || strings.Count(raw, "{token}") != 1 {
		return "", invalid
	}
	replaced := strings.ReplaceAll(raw, "{token}", templateMarker)
	if strings.ContainsAny(replaced, "{}") {
		return "", invalid
	}
	u, err := url.Parse(replaced)
	if err != nil || u.User != nil || u.Fragment != "" || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || strings.Contains(u.Host, templateMarker) {
		return "", invalid
	}
	if _, err = CanonicalSubscriptionOrigin(u.Scheme + "://" + u.Host); err != nil {
		return "", invalid
	}
	// Application and challenge routes retain their existing authorization and behavior.
	if strings.HasPrefix(u.Path, "/feed/") && u.Path != "/feed/"+templateMarker && !strings.HasPrefix(u.Path, "/feed/"+templateMarker+"/") {
		return "", invalid
	}
	if u.Path == "" || u.Path == "/" || u.Path == "/api" || strings.HasPrefix(u.Path, "/api/") || u.Path == "/healthz" || u.Path == "/readyz" || strings.HasPrefix(u.Path, "/feed/verify/") {
		return "", invalid
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", invalid
	}
	for key := range query {
		if strings.Contains(key, templateMarker) {
			return "", invalid
		}
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", invalid
		}
	}
	return raw, nil
}

func subscriptionTemplateURL(template, origin, token, suffix string) string {
	if template == "" {
		path := origin + "/feed/" + token
		if suffix != "" {
			path += "/" + suffix
		}
		return path
	}
	if suffix == "" {
		return strings.ReplaceAll(template, "{token}", token)
	}
	u, _ := url.Parse(strings.ReplaceAll(template, "{token}", templateMarker))
	escapedPath := u.EscapedPath()
	if u.Path == "/feed" {
		// The extra segment keeps query-token links clear of /feed/{token}.
		escapedPath += "/" + suffix + "/download"
	} else {
		escapedPath = strings.TrimSuffix(escapedPath, "/") + "/" + suffix
	}
	u.RawPath = escapedPath
	u.Path, _ = url.PathUnescape(escapedPath)
	return strings.ReplaceAll(u.String(), templateMarker, token)
}

type customSubscriptionFeedKey struct{}

// Custom links reuse the existing feed handlers, token lookup, revocation and accounting.
func (h *server) withCustomSubscriptionFeed(fallback http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.tryCustomSubscriptionFeed(w, r, true) {
			fallback(w, r)
		}
	}
}

func (h *server) withoutCustomSubscriptionFeed(fallback http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.tryCustomSubscriptionFeed(w, r, false) {
			fallback(w, r)
		}
	}
}

type compiledSubscriptionTemplateVariant struct {
	suffix         string
	hasFormatQuery bool
	pattern        *regexp.Regexp
	serve          func(*server, http.ResponseWriter, *http.Request)
}

type subscriptionTemplateCacheKey struct {
	revision uint64
	template string
}

type subscriptionTemplateRegexCache struct {
	mu       sync.RWMutex
	key      subscriptionTemplateCacheKey
	variants []compiledSubscriptionTemplateVariant
}

var subscriptionTemplateHandlers = []struct {
	suffix string
	serve  func(*server, http.ResponseWriter, *http.Request)
}{
	{"", (*server).feed},
	{"bundle", (*server).feedBundle},
	{"config", (*server).feedConfig},
	{"info", (*server).feedInfo},
	{"links", (*server).feedLinks},
	{"links-base64", (*server).feedEncodedLinks},
	{"xray", (*server).feedXray},
	{"mihomo", (*server).feedMihomo},
	{"sing-box", (*server).feedSingBox},
	{"happ", (*server).feedHapp},
	{"surge", (*server).feedSurge},
	{"loon", (*server).feedLoon},
	{"quanx", (*server).feedQuanX},
	{"shadowrocket", (*server).feedShadowrocket},
	{"shadowrocket-links", (*server).feedShadowrocketLinks},
}

func (c *subscriptionTemplateRegexCache) get(revision uint64, linkTemplate string) []compiledSubscriptionTemplateVariant {
	key := subscriptionTemplateCacheKey{revision: revision, template: linkTemplate}
	c.mu.RLock()
	if c.variants != nil && c.key == key {
		variants := c.variants
		c.mu.RUnlock()
		return variants
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.variants != nil && c.key == key {
		return c.variants
	}
	variants := make([]compiledSubscriptionTemplateVariant, 0, len(subscriptionTemplateHandlers))
	for _, handler := range subscriptionTemplateHandlers {
		u, _ := url.Parse(subscriptionTemplateURL(linkTemplate, "", templateMarker, handler.suffix))
		pattern := u.EscapedPath()
		if u.RawQuery != "" {
			pattern += "?" + u.Query().Encode()
		}
		expression := "^" + strings.Replace(regexp.QuoteMeta(pattern), templateMarker, "([A-Za-z0-9_-]{43})", 1) + "$"
		variants = append(variants, compiledSubscriptionTemplateVariant{
			suffix:         handler.suffix,
			hasFormatQuery: len(u.Query()["format"]) > 0,
			pattern:        regexp.MustCompile(expression),
			serve:          handler.serve,
		})
	}
	c.key = key
	c.variants = variants
	return variants
}

func (h *server) tryCustomSubscriptionFeed(w http.ResponseWriter, r *http.Request, serve bool) bool {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.Path == "/" {
		return false
	}
	record, _, err := h.readSubscriptionOrigin()
	if err != nil {
		if !serve {
			return false
		}
		fail(w, 500, "cannot read subscription link template")
		return true
	}
	if record.LinkTemplate == "" {
		return false
	}
	if _, err = canonicalSubscriptionTemplate(record.LinkTemplate); err != nil {
		if !serve {
			return false
		}
		fail(w, 500, "invalid subscription link template")
		return true
	}
	actual := r.URL.EscapedPath()
	actualWithoutFormat := actual
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	hasFormatQuery := queryErr == nil && len(query["format"]) > 0
	if hasFormatQuery {
		delete(query, "format")
		if encoded := query.Encode(); encoded != "" {
			actualWithoutFormat += "?" + encoded
		}
	}
	if r.URL.RawQuery != "" {
		actual += "?" + r.URL.Query().Encode()
	}
	for _, variant := range h.subscriptionTemplates.get(record.Revision, record.LinkTemplate) {
		candidateActual := actual
		if variant.suffix == "" && hasFormatQuery && !variant.hasFormatQuery {
			candidateActual = actualWithoutFormat
		}
		match := variant.pattern.FindStringSubmatch(candidateActual)
		if len(match) != 2 {
			continue
		}
		if !serve {
			http.NotFound(w, r)
			return true
		}
		chi.RouteContext(r.Context()).URLParams.Add("token", match[1])
		variant.serve(h, w, r.WithContext(context.WithValue(r.Context(), customSubscriptionFeedKey{}, true)))
		return true
	}
	return false
}
