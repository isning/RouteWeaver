package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"routeweaver/internal/render"
	"routeweaver/internal/resources"
	"routeweaver/internal/store"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Subscription origins only choose generated link addresses. They never alter
// the browser's trusted mutation origin, install TLS, change DNS, or redirect a
// feed credential. A successful probe is a dated observation, not uptime status.
type subscriptionOriginState struct {
	LinkTemplate          string     `json:"linkTemplate"`
	Revision              uint64     `json:"revision"`
	ConfiguredRevision    uint64     `json:"configuredRevision"`
	DraftOrigin           string     `json:"draftOrigin"`
	EffectiveRevision     uint64     `json:"effectiveRevision"`
	EffectiveOrigin       string     `json:"effectiveOrigin"`
	VerifiedAt            *time.Time `json:"verifiedAt,omitempty"`
	VerificationExpiresAt *time.Time `json:"verificationExpiresAt,omitempty"`
	LastFailure           string     `json:"lastFailure,omitempty"`
	ActivatedAt           *time.Time `json:"activatedAt,omitempty"`
}

// The persisted proof revision is not a credential, but belongs to the record
// rather than user input. The separate view prevents clients setting it.
type subscriptionOriginRecord struct {
	subscriptionOriginState
	ProofRevision uint64 `json:"proofRevision"`
	CheckedOrigin string `json:"checkedOrigin,omitempty"`
}

type subscriptionOriginView struct {
	subscriptionOriginState
	SubscriptionListener *SubscriptionListenerStatus `json:"subscriptionListener,omitempty"`
	DefaultOrigin        string                      `json:"defaultOrigin"`
	ProbeAvailable       bool                        `json:"probeAvailable"`
	VerificationStatus   string                      `json:"verificationStatus"`
	CurrentLinkExample   string                      `json:"currentLinkExample"`
	ProposedLinkExample  string                      `json:"proposedLinkExample"`
	TokensUnchanged      bool                        `json:"tokensUnchanged"`
}

var allowNonPublicSubscriptionOriginForTest bool

func CanonicalSubscriptionOrigin(raw string) (string, error) {
	return canonicalSubscriptionOrigin(raw, true)
}

func canonicalFallbackSubscriptionOrigin(raw string) (string, error) {
	return canonicalSubscriptionOrigin(raw, false)
}

func canonicalSubscriptionOrigin(raw string, requirePublicHost bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 2048 {
		return "", errors.New("subscription origin is too long")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("subscription origin must be an HTTP or HTTPS address without credentials, path, query or fragment")
	}
	origin, err := CanonicalPublicOrigin("https://" + u.Host)
	if err != nil {
		return "", errors.New("invalid subscription address")
	}
	if requirePublicHost && !allowNonPublicSubscriptionOriginForTest {
		parsedOrigin, parseErr := url.Parse(origin)
		if parseErr != nil || resources.PublicHostname(parsedOrigin.Hostname()) != nil {
			return "", errors.New("subscription origin must use a public hostname or IP address")
		}
	}
	if u.Scheme == "http" {
		origin = "http://" + strings.TrimPrefix(origin, "https://")
		if u.Port() == "443" {
			origin += ":443"
		}
		if u.Port() == "80" {
			origin = strings.TrimSuffix(origin, ":80")
		}
	}
	return origin, nil
}
func (h *server) readSubscriptionOrigin() (subscriptionOriginRecord, any, error) {
	var v subscriptionOriginRecord
	err := h.s.Get("settings", "subscription-origin", &v)
	if errors.Is(err, store.ErrNotFound) {
		return v, nil, nil
	}
	return v, v, err
}
func (h *server) saveSubscriptionOrigin(previous any, v subscriptionOriginRecord, extra ...store.RecordWrite) error {
	compares := []store.RecordCompare{{Kind: "settings", ID: "subscription-origin", Expected: previous}}
	writes := make([]store.RecordWrite, 0, 1+len(extra))
	writes = append(writes, store.RecordWrite{Kind: "settings", ID: "subscription-origin", Value: v})
	for _, w := range extra {
		if w.Kind == "audit" {
			compares = append(compares, store.RecordCompare{Kind: w.Kind, ID: w.ID, Expected: nil})
		}
		writes = append(writes, w)
	}
	return h.s.CompareAndPutRecords(compares, writes)
}
func (h *server) defaultSubscriptionOrigin() string {
	if h.opts.SubscriptionPublicOrigin != "" {
		return h.opts.SubscriptionPublicOrigin
	}
	return h.opts.PublicOrigin
}

func (h *server) subscriptionOriginView(v subscriptionOriginRecord) subscriptionOriginView {
	status := "unverified"
	usingDefault := v.DraftOrigin == "" && v.LinkTemplate == ""
	probeAvailable := !usingDefault || h.opts.SubscriptionPublicOrigin != ""
	if usingDefault && v.CheckedOrigin != h.opts.SubscriptionPublicOrigin {
		v.LastFailure = ""
		v.VerifiedAt = nil
		v.VerificationExpiresAt = nil
	}
	if !probeAvailable {
		status = "not-required"
	} else if v.LastFailure != "" {
		status = "failed"
	} else if v.ProofRevision == v.ConfiguredRevision && v.VerificationExpiresAt != nil {
		if h.subscriptionVerification.now().Before(*v.VerificationExpiresAt) {
			status = "verified"
		} else {
			status = "expired"
		}
	}
	effective := v.EffectiveOrigin
	if effective == "" {
		effective = h.defaultSubscriptionOrigin()
	}
	proposed := v.DraftOrigin
	if proposed == "" {
		proposed = h.defaultSubscriptionOrigin()
	}
	return subscriptionOriginView{SubscriptionListener: h.opts.SubscriptionListener, subscriptionOriginState: v.subscriptionOriginState, DefaultOrigin: h.defaultSubscriptionOrigin(), VerificationStatus: status, ProbeAvailable: probeAvailable, CurrentLinkExample: subscriptionTemplateURL(v.LinkTemplate, effective, "{existing-token}", ""), ProposedLinkExample: proposed + "/feed/{existing-token}", TokensUnchanged: true}
}

const subscriptionOriginPath = "/admin/subscription-origin"

type subscriptionOriginUpdate struct {
	Origin           string  `json:"origin,omitempty" doc:"Legacy origin. Omit when saving a link template."`
	LinkTemplate     *string `json:"linkTemplate,omitempty" doc:"Complete HTTP or HTTPS URL with one {token} placeholder. An empty string restores the default link."`
	ApplyImmediately bool    `json:"applyImmediately,omitempty" doc:"Set to true when saving a link template."`
	ExpectedRevision uint64  `json:"expectedRevision,omitempty" default:"0"`
}

type subscriptionOriginRevision struct {
	ExpectedRevision uint64 `json:"expectedRevision,omitempty" default:"0"`
}

func (h *server) registerSubscriptionOriginAdmin(r chi.Router) {
	const path = subscriptionOriginPath
	r.Get(path, func(w http.ResponseWriter, r *http.Request) {
		v, _, err := h.readSubscriptionOrigin()
		if err != nil {
			fail(w, 500, "cannot read subscription origin")
			return
		}
		writeJSON(w, 200, h.subscriptionOriginView(v))
	})
	r.Put(path, func(w http.ResponseWriter, r *http.Request) {
		var in subscriptionOriginUpdate
		if !decode(w, r, &in) {
			return
		}
		origin, err := CanonicalSubscriptionOrigin(in.Origin)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		v, previous, err := h.readSubscriptionOrigin()
		if err != nil {
			fail(w, 500, "cannot read subscription origin")
			return
		}
		if in.ExpectedRevision != v.Revision {
			fail(w, 409, "settings changed; reload before saving")
			return
		}
		if in.ApplyImmediately && origin != "" && origin != v.EffectiveOrigin {
			fail(w, 400, "custom subscription origin must be verified before activation")
			return
		}
		if in.LinkTemplate != nil {
			if !in.ApplyImmediately {
				fail(w, 400, "save link templates directly")
				return
			}
			template, templateErr := canonicalSubscriptionTemplate(*in.LinkTemplate)
			if templateErr != nil {
				fail(w, 400, templateErr.Error())
				return
			}
			v.LinkTemplate = template
		}
		v.Revision++
		v.ConfiguredRevision = v.Revision
		v.DraftOrigin = origin
		v.ProofRevision = 0
		v.VerifiedAt = nil
		v.VerificationExpiresAt = nil
		v.LastFailure = ""
		v.CheckedOrigin = ""
		if in.ApplyImmediately {
			now := time.Now().UTC()
			v.EffectiveOrigin = origin
			v.EffectiveRevision = v.ConfiguredRevision
			v.ActivatedAt = &now
		}
		action := "subscription-origin.staged"
		if in.ApplyImmediately {
			action = "subscription-origin.activated"
		}
		_, auditWrite, err := newAuditWrite(current(r).Account.ID, action, "subscription-origin")
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "required audit unavailable")
			return
		}
		if err = h.saveSubscriptionOrigin(previous, v, auditWrite); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, h.subscriptionOriginView(v))
	})
	r.Post(path+"/verify", h.verifySubscriptionOrigin)
	r.Post(path+"/activate", h.activateSubscriptionOrigin)
}

func (h *server) reviewedSubscriptionOrigin(w http.ResponseWriter, r *http.Request, allowDefault bool) (subscriptionOriginRecord, any, bool) {
	var in subscriptionOriginRevision
	if !decode(w, r, &in) {
		return subscriptionOriginRecord{}, nil, false
	}
	v, previous, err := h.readSubscriptionOrigin()
	if err != nil {
		fail(w, 500, "cannot read subscription origin")
		return v, nil, false
	}
	if in.ExpectedRevision != v.Revision || v.ConfiguredRevision == 0 && !allowDefault {
		fail(w, 409, "settings changed or no draft exists; reload before continuing")
		return v, nil, false
	}
	return v, previous, true
}
func (h *server) verifySubscriptionOrigin(w http.ResponseWriter, r *http.Request) {
	v, previous, ok := h.reviewedSubscriptionOrigin(w, r, h.opts.SubscriptionPublicOrigin != "")
	if !ok {
		return
	}
	probeOrigin := v.DraftOrigin
	if v.LinkTemplate != "" {
		u, parseErr := url.Parse(strings.ReplaceAll(v.LinkTemplate, "{token}", templateMarker))
		if parseErr != nil {
			fail(w, 500, "invalid saved subscription link template")
			return
		}
		origin, originErr := CanonicalSubscriptionOrigin(u.Scheme + "://" + u.Host)
		if originErr != nil {
			fail(w, 500, "invalid saved subscription link origin")
			return
		}
		probeOrigin = origin
	}
	if probeOrigin == "" {
		probeOrigin = h.opts.SubscriptionPublicOrigin
	}
	if probeOrigin == "" {
		fail(w, 400, "no explicit subscription origin to check")
		return
	}
	err := h.subscriptionVerification.verify(r.Context(), probeOrigin)
	v.CheckedOrigin = probeOrigin
	now := h.subscriptionVerification.now().UTC()
	v.Revision++
	v.ProofRevision = 0
	v.VerifiedAt = nil
	v.VerificationExpiresAt = nil
	if err != nil {
		v.LastFailure = "Could not verify this instance. Check the subscription address and /feed routing, then try again."
	} else {
		expiry := now.Add(5 * time.Minute)
		v.ProofRevision = v.ConfiguredRevision
		v.VerifiedAt = &now
		v.VerificationExpiresAt = &expiry
		v.LastFailure = ""
	}
	action := "subscription-origin.verified"
	if err != nil {
		action = "subscription-origin.verification-failed"
	}
	_, auditWrite, auditErr := newAuditWrite(current(r).Account.ID, action, "subscription-origin")
	if auditErr != nil {
		fail(w, http.StatusServiceUnavailable, "required audit unavailable")
		return
	}
	if saveErr := h.saveSubscriptionOrigin(previous, v, auditWrite); saveErr != nil {
		storeError(w, saveErr)
		return
	}
	if err != nil {
		fail(w, 422, v.LastFailure)
		return
	}
	writeJSON(w, 200, h.subscriptionOriginView(v))
}
func (h *server) activateSubscriptionOrigin(w http.ResponseWriter, r *http.Request) {
	v, previous, ok := h.reviewedSubscriptionOrigin(w, r, false)
	if !ok {
		return
	}
	now := h.subscriptionVerification.now().UTC()
	if v.DraftOrigin != "" && (v.ProofRevision != v.ConfiguredRevision || v.VerificationExpiresAt == nil || !now.Before(*v.VerificationExpiresAt) || v.LastFailure != "") {
		fail(w, 409, "verify the saved draft again before activating; verification expires after five minutes")
		return
	}
	v.Revision++
	v.EffectiveOrigin = v.DraftOrigin
	v.EffectiveRevision = v.ConfiguredRevision
	v.ActivatedAt = &now
	_, auditWrite, err := newAuditWrite(current(r).Account.ID, "subscription-origin.activated", "subscription-origin")
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "required audit unavailable")
		return
	}
	if err := h.saveSubscriptionOrigin(previous, v, auditWrite); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, 200, h.subscriptionOriginView(v))
}

func (h *server) writeOutputAccess(w http.ResponseWriter, v Output) {
	record, _, err := h.readSubscriptionOrigin()
	if err != nil {
		fail(w, 500, "cannot read subscription link settings")
		return
	}
	origin := record.EffectiveOrigin
	usingPublicOriginFallback := false
	if origin == "" {
		if h.opts.SubscriptionPublicOrigin != "" {
			origin = h.opts.SubscriptionPublicOrigin
		} else {
			origin = h.opts.PublicOrigin
			usingPublicOriginFallback = true
		}
	}
	var originErr error
	if usingPublicOriginFallback {
		_, originErr = canonicalFallbackSubscriptionOrigin(origin)
	} else {
		_, originErr = CanonicalSubscriptionOrigin(origin)
	}
	if originErr != nil {
		fail(w, 500, "invalid subscription origin")
		return
	}
	if _, err := canonicalSubscriptionTemplate(record.LinkTemplate); err != nil {
		fail(w, 500, "invalid subscription link template")
		return
	}
	feedURL := subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "")
	bundleURL := subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "bundle")
	parsed, _ := url.Parse(feedURL)
	bundleParsed, _ := url.Parse(bundleURL)
	path := parsed.RequestURI()
	delivery := "feed"
	if len(v.ResourceFiles) > 0 {
		delivery = "bundle"
	}
	access := map[string]string{"feedPath": path, "feedURL": feedURL, "bundlePath": bundleParsed.RequestURI(), "bundleURL": bundleURL, "downloadPath": "/api/me/outputs/" + v.ID + "/bundle", "delivery": delivery}
	if delivery == "feed" {
		access["configURL"] = subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "config")
	}
	if v.Mode == render.NodesOnly && v.ShareLinks != "" {
		access["shareLinksURL"] = subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "links")
		access["encodedLinksURL"] = subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "links-base64")
		access["happURL"] = subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "happ")
	}
	if v.hasXrayConfig() {
		access["xrayURL"] = subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "xray")
	}
	if delivery == "feed" && v.MihomoAlternative != "" {
		access["mihomoURL"] = subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "mihomo")
	}
	if delivery == "feed" && v.SingBoxAlternative != "" {
		access["singBoxURL"] = subscriptionTemplateURL(record.LinkTemplate, origin, v.Token, "sing-box")
	}
	writeJSON(w, 200, access)
}
