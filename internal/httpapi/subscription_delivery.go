package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

const subscriptionDeliveryKey = "subscription-delivery"

const maxSubscriptionMessageBytes = 1024
const maxSubscriptionResponseHeaders = 32
const maxSubscriptionResponseHeaderBytes = 8192

type subscriptionDeliverySettings struct {
	RawLinksClientPattern string            `json:"rawLinksClientPattern,omitempty"`
	Base64ClientPattern   string            `json:"base64ClientPattern,omitempty"`
	MihomoClientPattern   string            `json:"mihomoClientPattern,omitempty"`
	SingBoxClientPattern  string            `json:"singBoxClientPattern,omitempty"`
	XrayClientPattern     string            `json:"xrayClientPattern,omitempty"`
	DetectClientFormat    bool              `json:"detectClientFormat,omitempty"`
	DefaultClientFormat   string            `json:"defaultClientFormat,omitempty"`
	ProfileTitle          string            `json:"profileTitle,omitempty"`
	Announcement          string            `json:"announcement,omitempty"`
	RefreshHours          int32             `json:"refreshHours"`
	SupportURL            string            `json:"supportURL,omitempty"`
	ProfilePageURL        string            `json:"profilePageURL,omitempty"`
	BuiltInProfilePage    bool              `json:"builtInProfilePage,omitempty"`
	ResponseHeaders       map[string]string `json:"responseHeaders,omitempty"`
	GzipCompression       bool              `json:"gzipCompression,omitempty"`
	Revision              uint64            `json:"revision"`
}

type subscriptionDeliveryUpdate struct {
	RawLinksClientPattern *string            `json:"rawLinksClientPattern,omitempty"`
	Base64ClientPattern   *string            `json:"base64ClientPattern,omitempty"`
	MihomoClientPattern   *string            `json:"mihomoClientPattern,omitempty"`
	SingBoxClientPattern  *string            `json:"singBoxClientPattern,omitempty"`
	XrayClientPattern     *string            `json:"xrayClientPattern,omitempty"`
	DetectClientFormat    *bool              `json:"detectClientFormat,omitempty"`
	DefaultClientFormat   *string            `json:"defaultClientFormat,omitempty"`
	ProfileTitle          *string            `json:"profileTitle,omitempty"`
	Announcement          *string            `json:"announcement,omitempty"`
	RefreshHours          *int32             `json:"refreshHours,omitempty" minimum:"1"`
	SupportURL            *string            `json:"supportURL,omitempty"`
	ProfilePageURL        *string            `json:"profilePageURL,omitempty"`
	BuiltInProfilePage    *bool              `json:"builtInProfilePage,omitempty"`
	ResponseHeaders       *map[string]string `json:"responseHeaders,omitempty"`
	GzipCompression       *bool              `json:"gzipCompression,omitempty"`
	Revision              uint64             `json:"revision,omitempty" default:"0" doc:"Revision from the last read or save. Omission uses revision zero."`
}

var reservedSubscriptionHeaders = map[string]struct{}{
	"accept-ranges": {}, "age": {}, "cache-control": {}, "connection": {}, "content-encoding": {},
	"content-length": {}, "content-range": {}, "content-type": {}, "date": {}, "etag": {},
	"expires": {}, "keep-alive": {}, "last-modified": {}, "location": {}, "pragma": {},
	"proxy-authenticate": {}, "proxy-authorization": {}, "set-cookie": {}, "te": {}, "trailer": {},
	"transfer-encoding": {}, "upgrade": {}, "vary": {}, "www-authenticate": {},
	"announce": {}, "profile-title": {}, "profile-update-interval": {}, "profile-web-page-url": {},
	"subscription-userinfo": {}, "support-url": {},
	"content-security-policy": {}, "referrer-policy": {}, "server": {}, "x-content-type-options": {}, "x-frame-options": {}, "x-hwid": {},
}

func validateSubscriptionResponseHeaders(input map[string]string) (map[string]string, error) {
	if len(input) > maxSubscriptionResponseHeaders {
		return nil, errors.New("too many custom response headers")
	}
	result := make(map[string]string, len(input))
	seen := make(map[string]struct{}, len(input))
	total := 0
	for name, value := range input {
		if name == "" || len(name) > 128 {
			return nil, errors.New("invalid custom response header name")
		}
		for _, ch := range name {
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", ch)) {
				return nil, errors.New("invalid custom response header name")
			}
		}
		canonical := http.CanonicalHeaderKey(name)
		lower := strings.ToLower(canonical)
		if _, exists := seen[lower]; exists {
			return nil, errors.New("duplicate custom response header name")
		}
		seen[lower] = struct{}{}
		if _, reserved := reservedSubscriptionHeaders[lower]; reserved || strings.HasPrefix(lower, "access-control-") || strings.HasPrefix(lower, "content-") || strings.HasPrefix(lower, "x-hwid-") {
			return nil, errors.New("custom response header conflicts with subscription delivery")
		}
		if len(value) > 2048 || strings.IndexFunc(value, func(ch rune) bool {
			return ch == '\r' || ch == '\n' || ch == 0 || ch < 0x20 && ch != '\t' || ch == 0x7f
		}) >= 0 {
			return nil, errors.New("invalid custom response header value")
		}
		total += len(canonical) + len(value)
		if total > maxSubscriptionResponseHeaderBytes {
			return nil, errors.New("custom response headers are too large")
		}
		result[canonical] = value
	}
	return result, nil
}

func matchesSubscriptionClientPattern(pattern, agent string) bool {
	if pattern == "" || agent == "" {
		return false
	}
	matched, _ := regexp.MatchString(pattern, agent)
	return matched
}

func (s subscriptionDeliverySettings) displayTitle(fallback string) string {
	if s.ProfileTitle != "" {
		return s.ProfileTitle
	}
	return strings.TrimSpace(fallback)
}

func (h *server) readSubscriptionDelivery() (subscriptionDeliverySettings, any, error) {
	var settings subscriptionDeliverySettings
	err := h.s.Get("settings", subscriptionDeliveryKey, &settings)
	if errors.Is(err, store.ErrNotFound) {
		return subscriptionDeliverySettings{RefreshHours: 6}, nil, nil
	}
	return settings, settings, err
}

func subscriptionMetadataURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		strings.IndexFunc(raw, unicode.IsSpace) >= 0 || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", errors.New("enter a complete HTTP or HTTPS link without credentials")
	}
	link := u.String()
	if len(link) > 2048 {
		return "", errors.New("subscription metadata link is too long")
	}
	return link, nil
}

const subscriptionDeliveryPath = "/admin/subscription-delivery"

func (h *server) registerSubscriptionDeliveryAdmin(r chi.Router) {
	const path = subscriptionDeliveryPath
	r.Get(path, func(w http.ResponseWriter, r *http.Request) {
		settings, _, err := h.readSubscriptionDelivery()
		if err != nil {
			fail(w, 500, "cannot read subscription delivery settings")
			return
		}
		writeJSON(w, 200, settings)
	})
	r.Put(path, func(w http.ResponseWriter, r *http.Request) {
		var in subscriptionDeliveryUpdate
		if !decode(w, r, &in) {
			return
		}
		if in.RefreshHours != nil && *in.RefreshHours < 1 {
			fail(w, 400, "subscription refresh interval must be a positive number of hours")
			return
		}
		settings, _, err := h.readSubscriptionDelivery()
		if err != nil {
			fail(w, 500, "cannot read subscription delivery settings")
			return
		}
		if in.RefreshHours != nil {
			settings.RefreshHours = *in.RefreshHours
		}
		for _, field := range []struct {
			input *string
			value *string
			label string
		}{
			{in.SupportURL, &settings.SupportURL, "support link"},
			{in.ProfilePageURL, &settings.ProfilePageURL, "profile page link"},
		} {
			if field.input == nil {
				continue
			}
			link, err := subscriptionMetadataURL(*field.input)
			if err != nil {
				fail(w, 400, field.label+": "+err.Error())
				return
			}
			*field.value = link
		}
		if in.BuiltInProfilePage != nil {
			settings.BuiltInProfilePage = *in.BuiltInProfilePage
		}
		if in.ResponseHeaders != nil {
			headers, err := validateSubscriptionResponseHeaders(*in.ResponseHeaders)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			settings.ResponseHeaders = headers
		}
		if in.GzipCompression != nil {
			settings.GzipCompression = *in.GzipCompression
		}
		for _, field := range []struct {
			input     *string
			value     *string
			label     string
			multiline bool
		}{
			{in.ProfileTitle, &settings.ProfileTitle, "subscription display title", false},
			{in.Announcement, &settings.Announcement, "subscription announcement", true},
		} {
			if field.input == nil {
				continue
			}
			value := strings.TrimSpace(strings.ReplaceAll(*field.input, "\r\n", "\n"))
			if len(value) > maxSubscriptionMessageBytes || strings.IndexFunc(value, func(r rune) bool {
				return unicode.IsControl(r) && !(field.multiline && r == '\n')
			}) >= 0 {
				fail(w, 400, field.label+" contains unsupported characters or is too long")
				return
			}
			*field.value = value
		}
		if in.DetectClientFormat != nil {
			settings.DetectClientFormat = *in.DetectClientFormat
		}
		if in.DefaultClientFormat != nil {
			df := strings.TrimSpace(*in.DefaultClientFormat)
			switch df {
			case "", "mihomo", "sing-box", "surge", "loon", "quanx", "shadowrocket", "xray", "links-base64", "links":
				settings.DefaultClientFormat = df
			default:
				fail(w, 400, "unsupported default client format")
				return
			}
		}
		for _, field := range []struct {
			input, value *string
			label        string
		}{
			{in.XrayClientPattern, &settings.XrayClientPattern, "Xray"},
			{in.MihomoClientPattern, &settings.MihomoClientPattern, "Mihomo"},
			{in.SingBoxClientPattern, &settings.SingBoxClientPattern, "sing-box"},
			{in.RawLinksClientPattern, &settings.RawLinksClientPattern, "plain links"},
			{in.Base64ClientPattern, &settings.Base64ClientPattern, "Base64"},
		} {
			if field.input == nil {
				continue
			}
			pattern := strings.TrimSpace(*field.input)
			if len(pattern) > 256 {
				fail(w, 400, field.label+" client pattern is too long")
				return
			}
			if _, err := regexp.Compile(pattern); err != nil {
				fail(w, 400, "invalid "+field.label+" client pattern")
				return
			}
			*field.value = pattern
		}
		settings.Revision++
		_, auditWrite, err := newAuditWrite(current(r).Account.ID, "subscription-delivery.saved", subscriptionDeliveryKey)
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "required audit unavailable")
			return
		}
		err = h.s.CompareAndPutRecords(
			nil,
			[]store.RecordWrite{{Kind: "settings", ID: subscriptionDeliveryKey, Value: settings}, auditWrite},
		)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, settings)
	})
}

func (s subscriptionDeliverySettings) defaultClientTarget() render.Target {
	switch s.DefaultClientFormat {
	case "sing-box":
		return render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}
	case "surge":
		return render.Target{AdapterID: "surge", Version: render.SurgeVersion}
	case "loon":
		return render.Target{AdapterID: "loon", Version: render.LoonVersion}
	case "quanx":
		return render.Target{AdapterID: "quanx", Version: render.QuanXVersion}
	case "shadowrocket":
		return render.Target{AdapterID: "shadowrocket", Version: render.ShadowrocketVersion}
	case "xray":
		return render.Target{AdapterID: "xray", Version: render.ClientXrayVersion}
	default:
		return render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}
	}
}
