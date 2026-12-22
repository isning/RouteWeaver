package httpapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"log"
	"net/http"
	"net/url"
	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/resources"
	"routeweaver/internal/store"
	"strconv"
	"strings"
	"time"
)

type EntryDependency struct {
	ID                string `json:"id"`
	RouteID           string `json:"routeId"`
	CredentialVersion string `json:"credentialVersion"`
	ConnectionDigest  string `json:"connectionDigest"`
}
type Output struct {
	SingBoxAlternative      string                           `json:"singBoxAlternative,omitempty"`
	MihomoAlternative       string                           `json:"mihomoAlternative,omitempty"`
	SurgeAlternative        string                           `json:"surgeAlternative,omitempty"`
	LoonAlternative         string                           `json:"loonAlternative,omitempty"`
	QuanXAlternative        string                           `json:"quanxAlternative,omitempty"`
	ShadowrocketAlternative string                           `json:"shadowrocketAlternative,omitempty"`
	XrayFullConfig         string                           `json:"xrayFullConfig,omitempty"`
	XrayNodeConfigs        string                           `json:"xrayNodeConfigs,omitempty"`
	ShareLinks             string                           `json:"shareLinks,omitempty"`
	ShadowrocketShareLinks string                           `json:"shadowrocketShareLinks,omitempty"`
	Attribution            *outputAttribution               `json:"attribution,omitempty"`
	SemanticSnapshot       *render.SemanticSnapshot         `json:"semanticSnapshot,omitempty"`
	RoutingIntent          *FrozenRoutingIntent             `json:"routingIntent,omitempty"`
	RoutingSummary         *RoutingSummary                  `json:"routingSummary,omitempty"`
	CreationReviewDigest   string                           `json:"creationReviewDigest,omitempty"`
	ResourceFiles          []resources.RuleFile             `json:"resourceFiles,omitempty"`
	NameAllocations        map[string]domain.NameAllocation `json:"nameAllocations,omitempty"`
	PlatformDependencies   []EntryDependency                `json:"platformDependencies,omitempty"`
	ID                     string                           `json:"id"`
	Name                   string                           `json:"name"`
	ProfileID              string                           `json:"profileId"`
	Target                 render.Target                    `json:"target"`
	Mode                   render.OutputMode                `json:"mode"`
	Status                 string                           `json:"status"`
	PublishedAt            *time.Time                       `json:"publishedAt,omitempty"`
	Revision               string                           `json:"revision,omitempty"`
	Token                  string                           `json:"token,omitempty"`
	TokenDigest            string                           `json:"tokenDigest,omitempty"`
	Artifacts              []domain.Artifact                `json:"artifacts,omitempty"`
	DeviceLimit            int                              `json:"deviceLimit,omitempty"`
}

type subscriptionDeviceSet struct {
	Devices []subscriptionDeviceRecord `json:"devices,omitempty"`
}

// subscriptionDeviceRecord stores only a one-way fingerprint of a client-provided
// subscription device ID. Raw IDs are never persisted or returned by the API;
// the fingerprint is internal storage data and is projected out of API views.
type subscriptionDeviceRecord struct {
	ID          string    `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	FirstSeen   time.Time `json:"firstSeen"`
	LastSeen    time.Time `json:"lastSeen"`
	UserAgent   string    `json:"userAgent,omitempty"`
	OS          string    `json:"os,omitempty"`
	OSVersion   string    `json:"osVersion,omitempty"`
	Model       string    `json:"model,omitempty"`
}

func (o Output) hasXrayConfig() bool {
	return o.xrayConfig() != ""
}

func (o Output) xrayConfig() string {
	var config string
	switch o.Mode {
	case render.NodesOnly:
		config = o.XrayNodeConfigs
	case render.FullConfig:
		config = o.XrayFullConfig
	default:
		return ""
	}
	if config == "" && o.Target.AdapterID == "xray" && len(o.Artifacts) == 1 {
		return o.Artifacts[0].Content
	}
	return config
}

func (h *server) outputView(owner string, o Output) map[string]any {
	view := map[string]any{"id": o.ID, "name": o.Name, "profileId": o.ProfileID, "target": o.Target, "mode": o.Mode, "status": o.Status, "publishedAt": o.PublishedAt, "revision": o.Revision}
	if o.Attribution != nil {
		view["trafficAttribution"] = "independent-managed"
	} else {
		view["trafficAttribution"] = "unattributed"
	}
	if o.CreationReviewDigest != "" {
		view["creationReviewDigest"] = o.CreationReviewDigest
	}
	if o.RoutingSummary != nil {
		view["routingSummary"] = o.RoutingSummary
	}
	view["accessRevision"] = h.outputAccessRevision(owner, o)
	view["delivery"] = "feed"
	view["deviceLimit"] = o.DeviceLimit
	view["downloadPath"] = "/api/me/outputs/" + o.ID + "/bundle"
	if len(o.ResourceFiles) > 0 {
		view["delivery"] = "bundle"
	}
	return view
}
func (h *server) registerOutputs(r chi.Router) {
	r.Put("/outputs/{id}/device-limit", h.setOutputDeviceLimit)
	r.Get("/outputs/{id}/devices", h.listOutputDevices)
	r.Delete("/outputs/{id}/devices", h.clearOutputDevices)
	r.Delete("/outputs/{id}/devices/{deviceId}", h.removeOutputDevice)
	r.Get("/output-usage", h.myOutputUsage)
	r.Get("/subscription-fetches", h.subscriptionFetches)
	r.Put("/subscription-fetches/tracking", h.setSubscriptionFetchTracking)
	r.Get("/outputs/{id}/bundle", h.outputBundle)
	r.Get("/outputs/{id}/status", h.outputStatus)
	r.Get("/outputs/{id}/comparison", h.outputComparison)
	r.Post("/outputs/preview", h.previewNewOutput)
	r.Get("/outputs", func(w http.ResponseWriter, r *http.Request) {
		all, e := h.s.TenantList(current(r).Account.ID, "outputs")
		if e != nil {
			fail(w, 500, "cannot list outputs")
			return
		}
		out := []map[string]any{}
		for _, b := range all {
			var v Output
			if e = json.Unmarshal(b, &v); e != nil {
				fail(w, 500, "cannot read output")
				return
			}
			out = append(out, h.outputView(current(r).Account.ID, v))
		}
		writeJSON(w, 200, out)
	})
	r.Get("/outputs/{id}/access", func(w http.ResponseWriter, r *http.Request) {
		var v Output
		if e := h.s.TenantGet(current(r).Account.ID, "outputs", chi.URLParam(r, "id"), &v); e != nil {
			if errors.Is(e, store.ErrNotFound) {
				storeError(w, e)
			} else {
				fail(w, 503, "Subscription availability could not be checked. Please try again.")
			}
			return
		}
		if v.Status != "published" || v.Token == "" {
			fail(w, 409, "subscription is not published")
			return
		}
		_ = h.reconcileOutputAttributionIfNeeded(current(r).Account.ID, &v)
		_, err := h.outputAccessReadiness(current(r).Account.ID, v)
		if errors.Is(err, errOutputAccessUnavailable) && h.reconcileForwardingPathOutputIfEligible(current(r).Account.ID, &v) {
			_, err = h.outputAccessReadiness(current(r).Account.ID, v)
		}
		if err != nil {
			if errors.Is(err, errOutputAccessUnknown) {
				fail(w, 503, "Subscription availability could not be checked. Please try again.")
			} else {
				fail(w, 409, "This subscription is currently unavailable. Please check your access.")
			}
			return
		}
		h.writeOutputAccess(w, current(r).Account.ID, v)
	})
	r.Post("/outputs", func(w http.ResponseWriter, r *http.Request) {
		var in outputCreationRequest
		if !decode(w, r, &in) {
			return
		}
		if e := ensureID(&in.ID); e != nil {
			storeError(w, e)
			return
		}
		owner := current(r).Account.ID
		var old Output
		if e := h.s.TenantGet(owner, "outputs", in.ID, &old); e == nil {
			fail(w, 409, "output id already exists")
			return
		} else if !errors.Is(e, store.ErrNotFound) {
			storeError(w, e)
			return
		}
		v := in.output()
		inputs := newTemplateInputs(h.s)
		var reviewDigest string
		if in.PreviewDigest != nil {
			baseInputs := newTemplateInputs(h.s)
			basePrepared, baseErr := h.prepareOutput(owner, v, baseInputs)
			if baseErr != nil {
				fail(w, 422, baseErr.Error())
				return
			}
			reviewDigest = basePrepared.digest
		}
		attrPlan, err := h.planOutputAttribution(owner, v, nil, inputs)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		v.Attribution = attrPlan.Attribution
		prepared, e := h.prepareOutputWithAttribution(owner, v, inputs, attrPlan.Overlay, attrPlan.BestEffortUnapplied)
		if e != nil {
			fail(w, 422, e.Error())
			return
		}
		v = prepared.output
		if in.PreviewDigest != nil {
			v.CreationReviewDigest = reviewDigest
		}
		if e = stampPublishedOutput(&v); e != nil {
			fail(w, 500, "cannot prepare publication")
			return
		}
		v.Token, e = auth.Token()
		if e != nil {
			fail(w, 500, "cannot issue feed link")
			return
		}
		v.TokenDigest = auth.Digest(v.Token)
		attrRev := ""
		if v.Attribution != nil {
			attrRev = v.Attribution.Revision
		}
		allCompares := append(inputs.compares(), attrPlan.ExtraCompares...)
		if e = h.s.CompareOutputWithAttributionAndToken(owner, v.ID, nil, v, "feeds", "", v.TokenDigest, owner+"/"+v.ID, attrPlan.ExpectedPolicy, attrRev, attrPlan.NewBindings, allCompares, inputs.sets, attrPlan.ExtraWrites); e != nil {
			storeError(w, e)
			return
		}
		h.applyOutputAttributionRollout(owner, v.ID, attrPlan)
		out := h.outputView(current(r).Account.ID, v)
		out["feedPath"] = "/feed/" + v.Token
		out["bundlePath"] = "/feed/" + v.Token + "/bundle"
		writeJSON(w, 201, out)
	})
	r.Post("/outputs/{id}/publish", func(w http.ResponseWriter, r *http.Request) {
		owner := current(r).Account.ID
		var in struct {
			PreviewDigest *string           `json:"previewDigest,omitempty"`
			Mode          render.OutputMode `json:"mode,omitempty"`
		}
		if _, ok := decodeOptional(w, r, &in); !ok {
			return
		}
		inputs := newTemplateInputs(h.s)
		var expected Output
		if e := inputs.TenantGet(owner, "outputs", chi.URLParam(r, "id"), &expected); e != nil {
			storeError(w, e)
			return
		}
		attrPlan, err := h.planOutputAttribution(owner, expected, expected.Attribution, inputs)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		candidate := expected
		candidate.Attribution = attrPlan.Attribution
		if h.isSoleProfileOutput(owner, expected.ProfileID, expected.ID, inputs) {
			var owningProfile Profile
			if inputs.TenantGet(owner, "profiles", expected.ProfileID, &owningProfile) == nil {
				if strings.TrimSpace(owningProfile.Name) != "" {
					candidate.Name = owningProfile.Name
				}
				if in.Mode == render.FullConfig || in.Mode == render.NodesOnly {
					candidate.Mode = in.Mode
				} else if candidate.Mode == "" && (owningProfile.Mode == render.FullConfig || owningProfile.Mode == render.NodesOnly) {
					candidate.Mode = owningProfile.Mode
				}
			}
		}
		prepared, e := h.prepareOutputWithAttribution(owner, candidate, inputs, attrPlan.Overlay, attrPlan.BestEffortUnapplied)
		if e != nil {
			fail(w, 422, e.Error())
			return
		}
		v := prepared.output
		v.CreationReviewDigest = "" // A later publication is not the reviewed creation.
		if e = stampPublishedOutput(&v); e != nil {
			fail(w, 500, "cannot prepare publication")
			return
		}
		if v.Token == "" {
			v.Token, e = auth.Token()
			if e != nil {
				fail(w, 500, "cannot issue feed link")
				return
			}
			v.TokenDigest = auth.Digest(v.Token)
		}
		attrRev := ""
		if v.Attribution != nil {
			attrRev = v.Attribution.Revision
		}
		oldDigest := expected.TokenDigest
		newDigest := v.TokenDigest
		if oldDigest == newDigest {
			oldDigest, newDigest = "", ""
		}
		allCompares := append(inputs.compares(), attrPlan.ExtraCompares...)
		if e = h.s.CompareOutputWithAttributionAndToken(owner, v.ID, expected, v, "feeds", oldDigest, newDigest, owner+"/"+v.ID, attrPlan.ExpectedPolicy, attrRev, attrPlan.NewBindings, allCompares, inputs.sets, attrPlan.ExtraWrites); e != nil {
			storeError(w, e)
			return
		}
		h.applyOutputAttributionRollout(owner, v.ID, attrPlan)
		writeJSON(w, 200, h.outputView(current(r).Account.ID, v))
	})
	r.Post("/outputs/{id}/rotate", func(w http.ResponseWriter, r *http.Request) {
		owner := current(r).Account.ID
		var v Output
		if e := h.s.TenantGet(owner, "outputs", chi.URLParam(r, "id"), &v); e != nil {
			storeError(w, e)
			return
		}
		if !h.checkOutputAccessRevision(w, r, owner, v) {
			return
		}
		if v.Status != "published" {
			fail(w, 409, "publish the output first")
			return
		}
		expected := v
		if e := h.rotate(owner, &v, &expected); e != nil {
			outputAccessMutationError(w, e)
			return
		}
		out := h.outputView(current(r).Account.ID, v)
		out["feedPath"] = "/feed/" + v.Token
		out["bundlePath"] = "/feed/" + v.Token + "/bundle"
		writeJSON(w, 200, out)
	})
	r.Post("/outputs/{id}/revoke", func(w http.ResponseWriter, r *http.Request) {
		owner := current(r).Account.ID
		var v Output
		if e := h.s.TenantGet(owner, "outputs", chi.URLParam(r, "id"), &v); e != nil {
			storeError(w, e)
			return
		}
		if !h.checkOutputAccessRevision(w, r, owner, v) {
			return
		}
		expected := v
		old := v.TokenDigest
		revCompares, revWrites, affectedInstances, err := h.planOutputAttributionRevocation(owner, expected)
		if err != nil {
			storeError(w, err)
			return
		}
		v.Status = "revoked"
		v.Token = ""
		v.TokenDigest = ""
		v.Attribution = nil
		if e := h.s.CompareMutateWithToken(store.TenantKind(owner, "outputs"), v.ID, expected, v, false, "feeds", old, "", owner+"/"+v.ID, revCompares, nil, revWrites, nil); e != nil {
			outputAccessMutationError(w, e)
			return
		}
		h.enqueueForwardingPathInstances(affectedInstances)
		writeJSON(w, 200, h.outputView(current(r).Account.ID, v))
	})
	r.Delete("/outputs/{id}", func(w http.ResponseWriter, r *http.Request) {
		owner, id := current(r).Account.ID, chi.URLParam(r, "id")
		var v Output
		if e := h.s.TenantGet(owner, "outputs", id, &v); e != nil {
			storeError(w, e)
			return
		}
		if !h.checkOutputAccessRevision(w, r, owner, v) {
			return
		}
		outputKind := store.TenantKind(owner, "outputs")
		devicesKind := subscriptionDeviceKind(owner)
		revCompares, revWrites, affectedInstances, err := h.planOutputAttributionRevocation(owner, v)
		if err != nil {
			storeError(w, err)
			return
		}
		var devicesRaw json.RawMessage
		var expectedDevices any
		hasDevices := false
		if err := h.s.Get(devicesKind, v.ID, &devicesRaw); err == nil {
			expectedDevices = devicesRaw
			hasDevices = true
		} else if !errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
			return
		}
		var optionalDeletes []store.RecordDelete
		if hasDevices {
			optionalDeletes = append(optionalDeletes, store.RecordDelete{Kind: devicesKind, ID: v.ID})
		}
		extraCompares := append(revCompares, store.RecordCompare{Kind: devicesKind, ID: v.ID, Expected: expectedDevices})
		if e := h.s.CompareMutateWithToken(outputKind, v.ID, v, nil, true, "feeds", v.TokenDigest, "", owner+"/"+v.ID, extraCompares, nil, revWrites, optionalDeletes); e != nil {
			outputAccessMutationError(w, e)
			return
		}
		h.enqueueForwardingPathInstances(affectedInstances)
		writeJSON(w, 200, map[string]any{"ok": true, "id": v.ID})
	})
}
func stampPublishedOutput(v *Output) error {
	now := time.Now().UTC()
	rev, e := auth.Token()
	if e != nil {
		return e
	}
	v.PublishedAt = &now
	v.Revision = rev
	v.Status = "published"
	return nil
}
func (h *server) rotate(owner string, v *Output, expected *Output) error {
	old := v.TokenDigest
	token, e := auth.Token()
	if e != nil {
		return e
	}
	v.Token = token
	v.TokenDigest = auth.Digest(token)
	var previous any
	if expected != nil {
		previous = *expected
	}
	return h.s.CompareAndPutWithToken(store.TenantKind(owner, "outputs"), v.ID, previous, v, "feeds", old, v.TokenDigest, owner+"/"+v.ID)
}

type feedRepresentation uint8

const (
	feedNegotiated feedRepresentation = iota
	feedConfiguration
	feedMetadata
	feedShareLinks
	feedBase64Links
	feedShadowrocketBase64Links
	feedXrayConfig
	feedMihomoAlternative
	feedSingBoxAlternative
	feedHappLinks
	feedSurgeAlternative
	feedLoonAlternative
	feedQuanXAlternative
	feedShadowrocketAlternative
)

func (h *server) feed(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedNegotiated)
}

func (h *server) feedConfig(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedConfiguration)
}

func (h *server) feedInfo(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedMetadata)
}

func (h *server) feedLinks(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedShareLinks)
}

func (h *server) feedEncodedLinks(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedBase64Links)
}

func (h *server) feedXray(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedXrayConfig)
}

func (h *server) feedMihomo(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedMihomoAlternative)
}

func (h *server) feedSingBox(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedSingBoxAlternative)
}

func (h *server) feedHapp(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedHappLinks)
}

func (h *server) feedSurge(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedSurgeAlternative)
}

func (h *server) feedLoon(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedLoonAlternative)
}

func (h *server) feedQuanX(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedQuanXAlternative)
}

func (h *server) feedShadowrocket(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedShadowrocketAlternative)
}

func (h *server) feedShadowrocketLinks(w http.ResponseWriter, r *http.Request) {
	h.deliverFeed(w, r, feedShadowrocketBase64Links)
}

func (h *server) surgeManagedFeedURL(token string, negotiated bool, r *http.Request) string {
	origin, _, err := h.readSubscriptionOrigin()
	if err != nil {
		return ""
	}
	baseURL := origin.EffectiveOrigin
	if baseURL == "" {
		baseURL = h.defaultSubscriptionOrigin()
	}
	if baseURL == "" && origin.LinkTemplate == "" && r != nil && r.Host != "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if canonical, cErr := canonicalFallbackSubscriptionOrigin(scheme + "://" + r.Host); cErr == nil {
			baseURL = canonical
		}
	}
	if baseURL == "" && origin.LinkTemplate == "" {
		return ""
	}
	if negotiated {
		return subscriptionTemplateURL(origin.LinkTemplate, baseURL, token, "")
	}
	if r != nil && r.URL != nil && r.URL.Query().Get("format") != "" {
		u := subscriptionTemplateURL(origin.LinkTemplate, baseURL, token, "")
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		return u + sep + "format=" + url.QueryEscape(r.URL.Query().Get("format"))
	}
	return subscriptionTemplateURL(origin.LinkTemplate, baseURL, token, "surge")
}

func subscriptionUserinfo(overview Overview, upload, download int64, directionsKnown bool) string {
	expires := int64(0)
	if overview.Entitlement.ExpiresAt != nil {
		expires = overview.Entitlement.ExpiresAt.Unix()
	}
	if directionsKnown {
		return fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", upload, download, overview.QuotaBytes, expires)
	}
	return fmt.Sprintf("total=%d; expire=%d", overview.QuotaBytes, expires)
}

func (h *server) deliverFeed(w http.ResponseWriter, r *http.Request, representation feedRepresentation) {
	if representation == feedNegotiated {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid subscription format")
			return
		}
		if formats, exists := query["format"]; exists {
			if len(formats) != 1 {
				fail(w, http.StatusBadRequest, "subscription format must be specified once")
				return
			}
			switch formats[0] {
			case "config":
				representation = feedConfiguration
			case "links", "plain":
				representation = feedShareLinks
			case "base64":
				representation = feedBase64Links
			case "happ":
				representation = feedHappLinks
			case "json", "sing-box", "hiddify":
				representation = feedSingBoxAlternative
			case "clash", "mihomo", "stash":
				representation = feedMihomoAlternative
			case "xray":
				representation = feedXrayConfig
			case "surge":
				representation = feedSurgeAlternative
			case "loon":
				representation = feedLoonAlternative
			case "quanx", "quantumultx":
				representation = feedQuanXAlternative
			case "shadowrocket":
				representation = feedShadowrocketAlternative
			case "shadowrocket-links":
				representation = feedShadowrocketBase64Links
			default:
				fail(w, http.StatusBadRequest, "unsupported subscription format")
				return
			}
		}
	}
	token := chi.URLParam(r, "token")
	if len(token) != 43 {
		fail(w, 404, "subscription unavailable")
		return
	}
	digest := auth.Digest(token)
	ref, e := h.s.LookupToken("feeds", digest)
	if e != nil {
		fail(w, 404, "subscription unavailable")
		return
	}
	parts := strings.SplitN(ref, "/", 2)
	if len(parts) != 2 {
		fail(w, 404, "subscription unavailable")
		return
	}
	var storedOutput Output
	if e = h.s.TenantGet(parts[0], "outputs", parts[1], &storedOutput); e != nil || storedOutput.Status != "published" || storedOutput.TokenDigest != digest || len(storedOutput.Artifacts) != 1 {
		fail(w, 404, "subscription unavailable")
		return
	}
	delivery, _, err := h.readSubscriptionDelivery()
	if err != nil {
		fail(w, 500, "cannot read subscription delivery settings")
		return
	}
	_ = h.reconcileOutputAttributionIfNeeded(parts[0], &storedOutput)
	if (representation == feedMihomoAlternative && storedOutput.Target.AdapterID == "mihomo") ||
		(representation == feedSingBoxAlternative && storedOutput.Target.AdapterID == "sing-box") ||
		(representation == feedSurgeAlternative && storedOutput.Target.AdapterID == "surge") ||
		(representation == feedLoonAlternative && storedOutput.Target.AdapterID == "loon") ||
		(representation == feedQuanXAlternative && storedOutput.Target.AdapterID == "quanx") ||
		(representation == feedShadowrocketAlternative && storedOutput.Target.AdapterID == "shadowrocket") {
		representation = feedConfiguration
	}
	if representation == feedMetadata {
		rendered := storedOutput
		if liveOut, liveErr := h.renderFeedLive(parts[0], storedOutput, feedMetadata); liveErr == nil {
			if len(liveOut.PlatformDependencies) == 0 && len(storedOutput.PlatformDependencies) > 0 {
				liveOut.PlatformDependencies = storedOutput.PlatformDependencies
			}
			rendered = liveOut
		} else if err := h.canFallbackToStoredOutput(parts[0], storedOutput); err != nil {
			fail(w, 403, err.Error())
			return
		}
		overview, authErr := h.authorizeOutputDelivery(parts[0], rendered)
		if authErr != nil && h.reconcileForwardingPathOutputIfEligible(parts[0], &storedOutput) {
			rendered = storedOutput
			if liveOut, liveErr := h.renderFeedLive(parts[0], storedOutput, feedMetadata); liveErr == nil {
				rendered = liveOut
			}
			overview, authErr = h.authorizeOutputDelivery(parts[0], rendered)
		}
		if authErr != nil {
			fail(w, 403, authErr.Error())
			return
		}
		if !delivery.BuiltInProfilePage {
			fail(w, 404, "subscription information unavailable")
			return
		}
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		writeJSON(w, 200, h.newSubscriptionPageInfo(rendered, overview, delivery))
		return
	}
	pageURL := delivery.ProfilePageURL
	negotiated := representation == feedNegotiated
	var localTemplate string
	if delivery.BuiltInProfilePage {
		if representation == feedNegotiated {
			w.Header().Add("Vary", "Accept")
		}
		origin, _, err := h.readSubscriptionOrigin()
		if err != nil {
			fail(w, 500, "cannot read subscription link settings")
			return
		}
		baseURL := origin.EffectiveOrigin
		if baseURL == "" {
			baseURL = h.defaultSubscriptionOrigin()
		}
		pageURL = subscriptionTemplateURL(origin.LinkTemplate, baseURL, token, "")
		localTemplate = origin.LinkTemplate
	}
	capSource := storedOutput
	var preRenderedMeta *Output
	if representation == feedNegotiated {
		if liveMeta, liveErr := h.renderFeedLive(parts[0], storedOutput, feedMetadata); liveErr == nil {
			if len(liveMeta.PlatformDependencies) == 0 && len(storedOutput.PlatformDependencies) > 0 {
				liveMeta.PlatformDependencies = storedOutput.PlatformDependencies
			}
			capSource = liveMeta
			preRenderedMeta = &liveMeta
		}
	}
	negotiatedXray := false
	hasLinks := capSource.Mode == render.NodesOnly && capSource.ShareLinks != ""
	if representation == feedNegotiated && len(capSource.ResourceFiles) == 0 && hasLinks {
		addVaryHeader(w.Header(), "User-Agent")
	}
	if representation == feedNegotiated && len(capSource.ResourceFiles) == 0 && hasLinks && subscriptionClientMatches(r.UserAgent(), "Happ") {
		representation = feedHappLinks
	} else if representation == feedNegotiated && delivery.DetectClientFormat && len(capSource.ResourceFiles) == 0 {
		hasXray := capSource.hasXrayConfig() && delivery.XrayClientPattern != ""
		hasMihomo := capSource.MihomoAlternative != ""
		hasSingBox := capSource.SingBoxAlternative != ""
		hasSurge := capSource.SurgeAlternative != ""
		hasLoon := capSource.LoonAlternative != ""
		hasQuanX := capSource.QuanXAlternative != ""
		hasShadowrocket := capSource.Mode == render.FullConfig && capSource.ShadowrocketAlternative != ""
		if hasLinks || hasXray || hasMihomo || hasSingBox || hasSurge || hasLoon || hasQuanX || hasShadowrocket {
			addVaryHeader(w.Header(), "User-Agent")
		}
		agent := r.UserAgent()
		if hasXray && matchesSubscriptionClientPattern(delivery.XrayClientPattern, agent) {
			representation = feedXrayConfig
			negotiatedXray = true
		} else if (capSource.Target.AdapterID == "mihomo" || hasMihomo) && matchesSubscriptionClientPattern(delivery.MihomoClientPattern, agent) {
			representation = feedConfiguration
			if capSource.Target.AdapterID != "mihomo" {
				representation = feedMihomoAlternative
			}
		} else if (capSource.Target.AdapterID == "sing-box" || hasSingBox) && matchesSubscriptionClientPattern(delivery.SingBoxClientPattern, agent) {
			representation = feedConfiguration
			if capSource.Target.AdapterID != "sing-box" {
				representation = feedSingBoxAlternative
			}
		} else if hasLinks && matchesSubscriptionClientPattern(delivery.RawLinksClientPattern, agent) {
			representation = feedShareLinks
		} else if hasLinks && matchesSubscriptionClientPattern(delivery.Base64ClientPattern, agent) {
			representation = feedBase64Links
		} else if hasLinks && nekoBoxPreferredSubscriptionClient(agent, "(Prefer share links Format)") {
			representation = feedShareLinks
		} else if hasLinks && subscriptionClientMatches(agent, "Shadowrocket") && capSource.ShadowrocketShareLinks != "" {
			representation = feedShadowrocketBase64Links
		} else if (capSource.Mode == render.FullConfig && (capSource.Target.AdapterID == "shadowrocket" || hasShadowrocket)) && subscriptionClientMatches(agent, "Shadowrocket") {
			representation = feedConfiguration
			if capSource.Target.AdapterID != "shadowrocket" {
				representation = feedShadowrocketAlternative
			}
		} else if (capSource.Target.AdapterID == "surge" || hasSurge) && surgeSubscriptionClient(agent) {
			representation = feedConfiguration
			if capSource.Target.AdapterID != "surge" {
				representation = feedSurgeAlternative
			}
		} else if (capSource.Target.AdapterID == "loon" || hasLoon) && loonSubscriptionClient(agent) {
			representation = feedConfiguration
			if capSource.Target.AdapterID != "loon" {
				representation = feedLoonAlternative
			}
		} else if (capSource.Target.AdapterID == "quanx" || hasQuanX) && quanxSubscriptionClient(agent) {
			representation = feedConfiguration
			if capSource.Target.AdapterID != "quanx" {
				representation = feedQuanXAlternative
			}
		} else if hasSingBox && nekoBoxPreferredSubscriptionClient(agent, "(Prefer sing-box Format)") {
			representation = feedSingBoxAlternative
		} else if hasMihomo && mihomoSubscriptionClient(agent) {
			representation = feedMihomoAlternative
		} else if hasSingBox && singBoxSubscriptionClient(agent) {
			representation = feedSingBoxAlternative
		} else if hasLinks && shareLinkSubscriptionClient(agent) {
			representation = feedBase64Links
		}
	}
	if representation == feedNegotiated && len(capSource.ResourceFiles) == 0 && delivery.DefaultClientFormat != "" {
		switch delivery.DefaultClientFormat {
		case "mihomo":
			if capSource.Target.AdapterID == "mihomo" {
				representation = feedConfiguration
			} else if capSource.MihomoAlternative != "" {
				representation = feedMihomoAlternative
			}
		case "sing-box":
			if capSource.Target.AdapterID == "sing-box" {
				representation = feedConfiguration
			} else if capSource.SingBoxAlternative != "" {
				representation = feedSingBoxAlternative
			}
		case "surge":
			if capSource.Target.AdapterID == "surge" {
				representation = feedConfiguration
			} else if capSource.SurgeAlternative != "" {
				representation = feedSurgeAlternative
			}
		case "loon":
			if capSource.Target.AdapterID == "loon" {
				representation = feedConfiguration
			} else if capSource.LoonAlternative != "" {
				representation = feedLoonAlternative
			}
		case "quanx":
			if capSource.Target.AdapterID == "quanx" {
				representation = feedConfiguration
			} else if capSource.QuanXAlternative != "" {
				representation = feedQuanXAlternative
			}
		case "shadowrocket":
			if capSource.Target.AdapterID == "shadowrocket" {
				representation = feedConfiguration
			} else if capSource.Mode == render.FullConfig && capSource.ShadowrocketAlternative != "" {
				representation = feedShadowrocketAlternative
			}
		case "xray":
			if capSource.hasXrayConfig() {
				representation = feedXrayConfig
				negotiatedXray = true
			}
		case "links-base64":
			if hasLinks {
				representation = feedBase64Links
			}
		case "links":
			if hasLinks {
				representation = feedShareLinks
			}
		}
	}
	share := representation == feedShareLinks || representation == feedBase64Links || representation == feedShadowrocketBase64Links || representation == feedHappLinks
	plainConfig := representation == feedSurgeAlternative || representation == feedLoonAlternative ||
		representation == feedQuanXAlternative || representation == feedShadowrocketAlternative ||
		((representation == feedConfiguration || representation == feedNegotiated) &&
			(storedOutput.Target.AdapterID == "surge" || storedOutput.Target.AdapterID == "loon" ||
				storedOutput.Target.AdapterID == "quanx" || storedOutput.Target.AdapterID == "shadowrocket"))
	configMediaType := "application/json"
	if share || plainConfig {
		configMediaType = "text/plain"
	}
	servePage := negotiated && delivery.BuiltInProfilePage && acceptsSubscriptionPage(r.Header.Values("Accept"), configMediaType)
	renderRep := representation
	if servePage {
		renderRep = feedMetadata
	}
	// Dynamically render only the single negotiated format on GET requests,
	// and refresh ResourceFiles and PlatformDependencies via feedMetadata on HEAD.
	// Fall back smoothly to storedOutput on error.
	rendered := storedOutput
	if servePage && preRenderedMeta != nil {
		rendered = *preRenderedMeta
	} else if liveOut, liveErr := h.renderFeedLive(parts[0], storedOutput, renderRep); liveErr == nil {
		if len(liveOut.PlatformDependencies) == 0 && len(storedOutput.PlatformDependencies) > 0 {
			liveOut.PlatformDependencies = storedOutput.PlatformDependencies
		}
		rendered = liveOut
	} else {
		if fbErr := h.canFallbackToStoredOutput(parts[0], storedOutput); fbErr != nil {
			fail(w, 403, fbErr.Error())
			return
		}
		log.Printf("live feed render fallback for %s/%s: %v", parts[0], storedOutput.ID, liveErr)
	}
	// Authorize using the latest rendered PlatformDependencies so overview and
	// Subscription-Userinfo always reflect the active routes being delivered.
	overview, e := h.authorizeOutputDelivery(parts[0], rendered)
	if e != nil && h.reconcileForwardingPathOutputIfEligible(parts[0], &storedOutput) {
		rendered = storedOutput
		if liveOut, liveErr := h.renderFeedLive(parts[0], storedOutput, renderRep); liveErr == nil {
			rendered = liveOut
		}
		overview, e = h.authorizeOutputDelivery(parts[0], rendered)
	}
	if e != nil {
		fail(w, 403, e.Error())
		return
	}
	if servePage {
		if matched, _ := r.Context().Value(customSubscriptionFeedKey{}).(bool); !matched && localTemplate != "" {
			localTemplate = ""
			pageURL = subscriptionTemplateURL("", "", token, "")
		}
		serveSubscriptionPage(w, rendered, h.newSubscriptionPageInfo(rendered, overview, delivery), pageURL, r.Method == http.MethodHead, func(format string) string {
			if localTemplate != "" {
				u, err := url.Parse(subscriptionTemplateURL(localTemplate, "", token, format))
				if err == nil && !strings.HasPrefix(u.EscapedPath(), "//") {
					return u.RequestURI()
				}
			}
			return subscriptionTemplateURL("", "", token, format)
		})
		return
	}
	if negotiated && ((representation == feedXrayConfig && !rendered.hasXrayConfig()) ||
		(representation == feedMihomoAlternative && rendered.MihomoAlternative == "") ||
		(representation == feedSingBoxAlternative && rendered.SingBoxAlternative == "") ||
		(representation == feedSurgeAlternative && rendered.SurgeAlternative == "") ||
		(representation == feedLoonAlternative && rendered.LoonAlternative == "") ||
		(representation == feedQuanXAlternative && rendered.QuanXAlternative == "") ||
		(representation == feedShadowrocketAlternative && rendered.ShadowrocketAlternative == "")) {
		representation = feedConfiguration
		negotiatedXray = false
		if liveOut, liveErr := h.renderFeedLive(parts[0], storedOutput, feedConfiguration); liveErr == nil && len(liveOut.Artifacts) == 1 {
			rendered = liveOut
		}
	}
	if representation == feedXrayConfig && !rendered.hasXrayConfig() {
		fail(w, 404, "subscription Xray JSON unavailable")
		return
	}
	if (representation == feedMihomoAlternative && rendered.MihomoAlternative == "") ||
		(representation == feedSingBoxAlternative && rendered.SingBoxAlternative == "") ||
		(representation == feedSurgeAlternative && rendered.SurgeAlternative == "") ||
		(representation == feedLoonAlternative && rendered.LoonAlternative == "") ||
		(representation == feedQuanXAlternative && rendered.QuanXAlternative == "") ||
		(representation == feedShadowrocketAlternative && rendered.ShadowrocketAlternative == "") {
		fail(w, 404, "alternate subscription format unavailable")
		return
	}
	if share && (rendered.Mode != render.NodesOnly || rendered.ShareLinks == "") {
		fail(w, 404, "subscription share links unavailable")
		return
	}
	happContent := ""
	if representation == feedHappLinks {
		var err error
		happContent, err = happSubscription(rendered.ShareLinks)
		if err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
	}
	if len(rendered.ResourceFiles) > 0 {
		fail(w, 409, "this output includes local rule files; download its configuration and file bundle")
		return
	}
	if !h.registerSubscriptionDevice(w, r, parts[0], &storedOutput, digest) {
		return
	}
	v := rendered
	contentType, filename, content := configMediaType+"; charset=utf-8", "routeweaver.json", v.Artifacts[0].Content
	if share {
		filename, content = "routeweaver-links.txt", v.ShareLinks
		if representation == feedShadowrocketBase64Links {
			filename, content = "routeweaver-shadowrocket-links-base64.txt", v.ShadowrocketShareLinks
			if r.Method != http.MethodHead {
				content = base64.StdEncoding.EncodeToString([]byte(content))
			}
		} else if representation == feedBase64Links {
			filename = "routeweaver-links-base64.txt"
			if r.Method != http.MethodHead {
				content = base64.StdEncoding.EncodeToString([]byte(content))
			}
		} else if representation == feedHappLinks {
			filename, content = "routeweaver-happ.txt", happContent
			if r.Method == http.MethodHead {
				content = ""
			} else {
				content = base64.StdEncoding.EncodeToString([]byte(content))
			}
		}
	} else if representation == feedMihomoAlternative {
		filename, content = "mihomo.json", v.MihomoAlternative
		if v.Mode == render.NodesOnly {
			filename = "mihomo-nodes.json"
		}
	} else if representation == feedSingBoxAlternative {
		filename, content = "sing-box.json", v.SingBoxAlternative
		if v.Mode == render.NodesOnly {
			filename = "sing-box-nodes.json"
		}
	} else if representation == feedSurgeAlternative {
		filename, content = "surge.conf", v.SurgeAlternative
		if v.Mode == render.NodesOnly {
			filename = "surge-nodes.list"
		} else if managedURL := h.surgeManagedFeedURL(token, negotiated, r); managedURL != "" && !strings.HasPrefix(content, "#!MANAGED-CONFIG") {
			intervalSec := int(delivery.RefreshHours) * 3600
			if intervalSec <= 0 {
				intervalSec = 21600
			}
			content = fmt.Sprintf("#!MANAGED-CONFIG %s interval=%d strict=false\n%s", managedURL, intervalSec, content)
		}
	} else if representation == feedLoonAlternative {
		filename, content = "loon.conf", v.LoonAlternative
		if v.Mode == render.NodesOnly {
			filename = "loon-nodes.txt"
		}
	} else if representation == feedQuanXAlternative {
		filename, content = "quanx.conf", v.QuanXAlternative
		if v.Mode == render.NodesOnly {
			filename = "quanx-nodes.txt"
		}
	} else if representation == feedShadowrocketAlternative {
		filename, content = "shadowrocket.conf", v.ShadowrocketAlternative
		if v.Mode == render.NodesOnly {
			filename = "routeweaver-shadowrocket-links-base64.txt"
			if r.Method == http.MethodHead {
				content = ""
			} else {
				content = base64.StdEncoding.EncodeToString([]byte(content))
			}
		}
	} else if representation == feedXrayConfig {
		content = v.xrayConfig()
		if v.Mode == render.NodesOnly {
			filename = "xray-nodes.json"
		} else {
			filename = "xray.json"
			if negotiatedXray {
				content = "[" + content + "]"
			}
		}
	} else {
		switch v.Artifacts[0].Path {
		case "mihomo.json", "mihomo-nodes.json", "sing-box.json", "sing-box-nodes.json", "xray-nodes.json", "xray.json",
			"surge.conf", "surge-nodes.list", "loon.conf", "loon-nodes.txt", "quanx.conf", "quanx-nodes.txt", "shadowrocket.conf":
			filename = v.Artifacts[0].Path
			if v.Artifacts[0].Path == "surge.conf" && !strings.HasPrefix(content, "#!MANAGED-CONFIG") {
				if managedURL := h.surgeManagedFeedURL(token, negotiated, r); managedURL != "" {
					intervalSec := int(delivery.RefreshHours) * 3600
					if intervalSec <= 0 {
						intervalSec = 21600
					}
					content = fmt.Sprintf("#!MANAGED-CONFIG %s interval=%d strict=false\n%s", managedURL, intervalSec, content)
				}
			}
		case "shadowrocket-nodes.txt":
			filename = "routeweaver-shadowrocket-links-base64.txt"
			if r.Method == http.MethodHead {
				content = ""
			} else {
				content = base64.StdEncoding.EncodeToString([]byte(content))
			}
		}
	}
	var userinfoHeader string
	if overview != nil {
		upload, download, directionsKnown, usageErr := h.s.UsageDirections(r.Context(), overview.User.ID, overview.Cycle.Start, time.Now().Add(time.Nanosecond))
		if usageErr != nil {
			fail(w, http.StatusInternalServerError, "cannot read subscription usage")
			return
		}
		userinfoHeader = subscriptionUserinfo(*overview, upload, download, directionsKnown)
	}
	body := []byte(content)
	useGzip := false
	if delivery.GzipCompression {
		addVaryHeader(w.Header(), "Accept-Encoding")
		gzipAccepted, identityAccepted := acceptedSubscriptionEncodings(r.Header.Values("Accept-Encoding"))
		if !gzipAccepted && !identityAccepted {
			fail(w, http.StatusNotAcceptable, "no acceptable subscription encoding")
			return
		}
		if gzipAccepted {
			if r.Method != http.MethodHead {
				var compressed bytes.Buffer
				writer := gzip.NewWriter(&compressed)
				if _, err := writer.Write(body); err != nil {
					_ = writer.Close()
					fail(w, http.StatusInternalServerError, "cannot compress subscription")
					return
				}
				if err := writer.Close(); err != nil {
					fail(w, http.StatusInternalServerError, "cannot compress subscription")
					return
				}
				body = compressed.Bytes()
			}
			useGzip = true
		}
	}
	if useGzip {
		w.Header().Set("Content-Encoding", "gzip")
	}
	for name, value := range delivery.ResponseHeaders {
		w.Header().Set(name, value)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	if title := delivery.displayTitle(v.Name); title != "" && len(title) <= maxSubscriptionMessageBytes {
		w.Header().Set("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte(title)))
	}
	if delivery.Announcement != "" {
		w.Header().Set("Announce", "base64:"+base64.StdEncoding.EncodeToString([]byte(delivery.Announcement)))
	}
	w.Header().Set("Profile-Update-Interval", strconv.FormatInt(int64(delivery.RefreshHours), 10))
	if delivery.SupportURL != "" {
		w.Header().Set("Support-Url", delivery.SupportURL)
	}
	if strings.HasPrefix(pageURL, "https://") || strings.HasPrefix(pageURL, "http://") {
		w.Header().Set("Profile-Web-Page-Url", pageURL)
	}
	if userinfoHeader != "" {
		w.Header().Set("Subscription-Userinfo", userinfoHeader)
	}
	w.WriteHeader(200)
	if r.Method == http.MethodHead {
		return
	}
	if n, err := w.Write(body); err == nil && n == len(body) {
		h.recordSubscriptionFetch(r, parts[0], v.ID, "feed")
	}
}

func acceptedSubscriptionEncodings(values []string) (gzipAccepted, identityAccepted bool) {
	qualityByCoding := make(map[string]float64, 4)
	for _, line := range values {
		for _, item := range strings.Split(line, ",") {
			parts := strings.Split(item, ";")
			coding := strings.ToLower(strings.TrimSpace(parts[0]))
			if coding == "" {
				continue
			}
			quality := 1.0
			for _, parameter := range parts[1:] {
				key, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
				if ok && strings.EqualFold(strings.TrimSpace(key), "q") {
					parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
					if err != nil || parsed < 0 || parsed > 1 {
						quality = 0
					} else {
						quality = parsed
					}
					break
				}
			}
			if current, exists := qualityByCoding[coding]; !exists || quality > current {
				qualityByCoding[coding] = quality
			}
		}
	}
	if quality, explicit := qualityByCoding["gzip"]; explicit {
		gzipAccepted = quality > 0
	} else {
		gzipAccepted = qualityByCoding["*"] > 0
	}
	if quality, explicit := qualityByCoding["identity"]; explicit {
		identityAccepted = quality > 0
	} else {
		wildcard, declared := qualityByCoding["*"]
		identityAccepted = !declared || wildcard > 0
	}
	return gzipAccepted, identityAccepted
}

func addVaryHeader(header http.Header, name string) {
	for _, value := range header.Values("Vary") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), name) {
				return
			}
		}
	}
	header.Add("Vary", name)
}

// happSubscription follows Happ's line-oriented subscription format. HTTP proxy
// URIs cannot be represented, so reject the whole feed instead of silently
// removing nodes. Happ expects socks:// where our canonical link uses socks5://.
func happSubscription(links string) (string, error) {
	lines := strings.Split(links, "\n")
	result := make([]string, 0, len(lines))
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		scheme, rest, ok := strings.Cut(line, "://")
		if !ok {
			return "", errors.New("Happ subscription contains an unsupported node link")
		}
		switch strings.ToLower(scheme) {
		case "http", "https":
			return "", errors.New("Happ does not support HTTP proxy nodes")
		case "socks5":
			line = "socks://" + rest
		case "vless", "vmess", "trojan", "ss", "hysteria2", "hy2", "socks":
		default:
			return "", errors.New("Happ subscription contains an unsupported node type")
		}
		result = append(result, line)
	}
	if len(result) == 0 {
		return "", errors.New("Happ subscription has no supported nodes")
	}
	return strings.Join(result, "\n"), nil
}

func subscriptionClientMatches(agent, name string) bool {
	product, version, ok := strings.Cut(strings.TrimSpace(agent), "/")
	if !ok || !strings.EqualFold(product, name) {
		return false
	}
	version = strings.TrimPrefix(strings.ToLower(version), "v")
	return len(version) > 0 && version[0] >= '0' && version[0] <= '9'
}

func mihomoSubscriptionClient(agent string) bool {
	return nekoBoxClashMetaSubscriptionClient(agent) ||
		strings.EqualFold(strings.TrimSpace(agent), "clash.meta") ||
		subscriptionClientMatches(agent, "clash.meta") ||
		subscriptionClientMatches(agent, "clash-verge") ||
		subscriptionClientMatches(agent, "clash-verge-rev") ||
		strings.EqualFold(strings.TrimSpace(agent), "stash") ||
		subscriptionClientMatches(agent, "stash") ||
		subscriptionClientMatches(agent, "mihomo") ||
		subscriptionClientMatches(agent, "mihomo-party") ||
		subscriptionClientMatches(agent, "clash-party") ||
		subscriptionClientMatches(agent, "Sparkle") ||
		subscriptionClientMatches(agent, "FlClash")
}

func surgeSubscriptionClient(agent string) bool {
	return subscriptionClientMatches(agent, "Surge") ||
		subscriptionClientMatches(agent, "Surge iOS") ||
		subscriptionClientMatches(agent, "Surge Mac") ||
		subscriptionClientMatches(agent, "Surge-iOS") ||
		subscriptionClientMatches(agent, "Surge-Mac")
}

func loonSubscriptionClient(agent string) bool {
	return subscriptionClientMatches(agent, "Loon")
}

func quanxSubscriptionClient(agent string) bool {
	return subscriptionClientMatches(agent, "Quantumult X") ||
		subscriptionClientMatches(agent, "Quantumult%20X")
}

func shareLinkSubscriptionClient(agent string) bool {
	return subscriptionClientMatches(agent, "v2rayN") ||
		subscriptionClientMatches(agent, "v2rayNG") ||
		subscriptionClientMatches(agent, "Nekoray") ||
		subscriptionClientMatches(agent, "Streisand")
}

func nekoBoxClashMetaSubscriptionClient(agent string) bool {
	return nekoBoxPreferredSubscriptionClient(agent, "(Prefer ClashMeta Format)")
}

func nekoBoxPreferredSubscriptionClient(agent, expectedPreference string) bool {
	identity, preference, ok := strings.Cut(strings.TrimSpace(agent), " ")
	if !ok || !strings.EqualFold(preference, expectedPreference) {
		return false
	}
	parts := strings.Split(identity, "/")
	if len(parts) != 3 || !strings.EqualFold(parts[0], "NekoBox") ||
		!(strings.EqualFold(parts[1], "Android") || strings.EqualFold(parts[1], "PC")) {
		return false
	}
	version := parts[2]
	if version == "" || version[0] < '0' || version[0] > '9' {
		return false
	}
	for _, r := range version {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

func singBoxSubscriptionClient(agent string) bool {
	agent = strings.TrimSpace(agent)
	if strings.EqualFold(agent, "Hiddify") || subscriptionClientMatches(agent, "Hiddify") ||
		strings.EqualFold(agent, "HiddifyNext") || subscriptionClientMatches(agent, "HiddifyNext") ||
		subscriptionClientMatches(agent, "sing-box") || subscriptionClientMatches(agent, "SFA") ||
		subscriptionClientMatches(agent, "SFI") || subscriptionClientMatches(agent, "SFM") ||
		subscriptionClientMatches(agent, "SFT") {
		return true
	}
	// The official desktop apps identify themselves as `SFL (sing-box ...` or
	// `SFW (sing-box ...`; the app version is omitted from this prefix.
	for _, name := range []string{"SFL", "SFW"} {
		prefix := name + " (sing-box "
		if len(agent) > len(prefix) && strings.EqualFold(agent[:len(prefix)], prefix) {
			version := agent[len(prefix)]
			if version >= '0' && version <= '9' {
				return true
			}
		}
	}
	name, version, ok := strings.Cut(agent, " ")
	return ok && strings.EqualFold(name, "sing-box") && len(version) > 0 && version[0] >= '0' && version[0] <= '9'
}

func connectionDigest(v domain.Connection) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
