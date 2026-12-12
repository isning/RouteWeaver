package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"routeweaver/internal/store"
)

const maxSubscriptionDevices = 64

type outputDeviceLimitRequest struct {
	Limit int `json:"limit" minimum:"0" maximum:"64"`
}

type subscriptionDevicesResponse struct {
	DeviceLimit int                      `json:"deviceLimit"`
	Devices     []subscriptionDeviceView `json:"devices,omitempty"`
}

type subscriptionDevicesMutationResponse struct {
	Devices []subscriptionDeviceView `json:"devices,omitempty"`
}

func (h *server) setOutputDeviceLimit(w http.ResponseWriter, r *http.Request) {
	var in outputDeviceLimitRequest
	if !decode(w, r, &in) {
		return
	}
	if in.Limit < 0 || in.Limit > maxSubscriptionDevices {
		fail(w, http.StatusUnprocessableEntity, "device limit must be between 0 and 64")
		return
	}
	owner, id := current(r).Account.ID, chi.URLParam(r, "id")
	var output Output
	if err := h.s.TenantGet(owner, "outputs", id, &output); err != nil {
		storeError(w, err)
		return
	}
	before := output
	output.DeviceLimit = in.Limit
	if err := h.s.CompareAndPutRecords(
		[]store.RecordCompare{{Kind: store.TenantKind(owner, "outputs"), ID: id, Expected: before}},
		[]store.RecordWrite{{Kind: store.TenantKind(owner, "outputs"), ID: id, Value: output}},
	); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.outputView(owner, output))
}

func (h *server) listOutputDevices(w http.ResponseWriter, r *http.Request) {
	owner, id := current(r).Account.ID, chi.URLParam(r, "id")
	var output Output
	if err := h.s.TenantGet(owner, "outputs", id, &output); err != nil {
		storeError(w, err)
		return
	}
	set, _, err := h.readSubscriptionDeviceSet(owner, id)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "subscription devices could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deviceLimit": output.DeviceLimit, "devices": subscriptionDeviceViews(set.Devices)})
}

func (h *server) clearOutputDevices(w http.ResponseWriter, r *http.Request) {
	h.mutateOutputDevices(w, r, func(set *subscriptionDeviceSet) bool {
		if len(set.Devices) == 0 {
			return false
		}
		set.Devices = nil
		return true
	})
}

func (h *server) removeOutputDevice(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "deviceId")
	h.mutateOutputDevices(w, r, func(set *subscriptionDeviceSet) bool {
		for index, device := range set.Devices {
			if device.ID == id {
				set.Devices = append(set.Devices[:index], set.Devices[index+1:]...)
				return true
			}
		}
		return false
	})
}

func (h *server) mutateOutputDevices(w http.ResponseWriter, r *http.Request, mutate func(*subscriptionDeviceSet) bool) {
	owner, id := current(r).Account.ID, chi.URLParam(r, "id")
	var output Output
	if err := h.s.TenantGet(owner, "outputs", id, &output); err != nil {
		storeError(w, err)
		return
	}
	set, expected, err := h.readSubscriptionDeviceSet(owner, id)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, "subscription devices could not be read")
		return
	}
	set.Devices = append([]subscriptionDeviceRecord(nil), set.Devices...)
	if !mutate(&set) {
		if chi.URLParam(r, "deviceId") != "" {
			fail(w, http.StatusNotFound, "subscription device not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": subscriptionDeviceViews(set.Devices)})
		return
	}
	if err := h.s.CompareAndPutRecords(
		[]store.RecordCompare{{Kind: subscriptionDeviceKind(owner), ID: id, Expected: expected}},
		[]store.RecordWrite{{Kind: subscriptionDeviceKind(owner), ID: id, Value: set}},
	); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": subscriptionDeviceViews(set.Devices)})
}

type subscriptionDeviceView struct {
	ID        string    `json:"id"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`
	UserAgent string    `json:"userAgent,omitempty"`
	OS        string    `json:"os,omitempty"`
	OSVersion string    `json:"osVersion,omitempty"`
	Model     string    `json:"model,omitempty"`
}

func subscriptionDeviceViews(records []subscriptionDeviceRecord) []subscriptionDeviceView {
	if len(records) == 0 {
		return nil
	}
	views := make([]subscriptionDeviceView, 0, len(records))
	for _, record := range records {
		views = append(views, subscriptionDeviceView{
			ID: record.ID, FirstSeen: record.FirstSeen, LastSeen: record.LastSeen,
			UserAgent: record.UserAgent, OS: record.OS, OSVersion: record.OSVersion, Model: record.Model,
		})
	}
	return views
}

// registerSubscriptionDevice serializes slot assignment with the output and
// device records. Device heartbeats never rewrite the output publication.
func (h *server) registerSubscriptionDevice(w http.ResponseWriter, r *http.Request, owner string, output *Output, expectedDigest string) bool {
	if output.Status != "published" || output.TokenDigest != expectedDigest {
		fail(w, http.StatusNotFound, "subscription unavailable")
		return false
	}
	if output.DeviceLimit == 0 || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("X-Hwid-Active", "true")
	w.Header().Set("X-Hwid-Limit", strconv.Itoa(output.DeviceLimit))
	values := r.Header.Values("X-HWID")
	raw := ""
	if len(values) == 1 {
		raw = strings.TrimSpace(values[0])
	}
	if raw == "" || len(raw) > 256 || !utf8Printable(raw) {
		w.Header().Set("X-Hwid-Not-Supported", "true")
		fail(w, http.StatusForbidden, "this subscription requires a client that sends a device ID")
		return false
	}

	material := owner + "\x00" + output.ID + "\x00" + raw
	sum := sha256.Sum256([]byte(material))
	fingerprint := hex.EncodeToString(sum[:])
	deviceID := fingerprint[:24]
	kind := subscriptionDeviceKind(owner)
	for attempt := 0; attempt < 4; attempt++ {
		if output.Status != "published" || output.TokenDigest != expectedDigest {
			fail(w, http.StatusNotFound, "subscription unavailable")
			return false
		}
		if output.DeviceLimit == 0 {
			return true
		}
		set, expectedSet, err := h.readSubscriptionDeviceSet(owner, output.ID)
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "subscription device limit could not be checked")
			return false
		}
		// Records created before the fingerprint was persisted cannot match a
		// client ID. Discard those unverifiable slots when a client registers.
		if len(set.Devices) > 0 {
			valid := make([]subscriptionDeviceRecord, 0, len(set.Devices))
			for _, device := range set.Devices {
				if device.Fingerprint != "" {
					valid = append(valid, device)
				}
			}
			set.Devices = valid
		}
		now := time.Now().UTC()
		found := false
		for index := range set.Devices {
			device := &set.Devices[index]
			if device.Fingerprint != fingerprint {
				continue
			}
			found = true
			userAgent := boundedHeader(r.UserAgent(), 256)
			osName := boundedHeader(r.Header.Get("X-Device-OS"), 64)
			osVersion := boundedHeader(r.Header.Get("X-OS-Version"), 64)
			model := boundedHeader(r.Header.Get("X-Device-Model"), 128)
			if now.Sub(device.LastSeen) < 5*time.Minute && device.UserAgent == userAgent && device.OS == osName && device.OSVersion == osVersion && device.Model == model {
				return true
			}
			device.LastSeen, device.UserAgent = now, userAgent
			device.OS, device.OSVersion, device.Model = osName, osVersion, model
		}
		if !found && len(set.Devices) >= output.DeviceLimit {
			w.Header().Set("X-Hwid-Max-Devices-Reached", "true")
			fail(w, http.StatusForbidden, "subscription device limit reached")
			return false
		}
		if !found {
			set.Devices = append(set.Devices, subscriptionDeviceRecord{
				ID: deviceID, Fingerprint: fingerprint, FirstSeen: now, LastSeen: now,
				UserAgent: boundedHeader(r.UserAgent(), 256),
				OS:        boundedHeader(r.Header.Get("X-Device-OS"), 64),
				OSVersion: boundedHeader(r.Header.Get("X-OS-Version"), 64),
				Model:     boundedHeader(r.Header.Get("X-Device-Model"), 128),
			})
		}
		compares := []store.RecordCompare{
			{Kind: store.TenantKind(owner, "outputs"), ID: output.ID, Expected: *output},
			{Kind: kind, ID: output.ID, Expected: expectedSet},
		}
		if err := h.s.CompareAndPutRecords(compares, []store.RecordWrite{{Kind: kind, ID: output.ID, Value: set}}); err == nil {
			return true
		} else if !errors.Is(err, store.ErrConflict) {
			w.Header().Set("Retry-After", "5")
			fail(w, http.StatusServiceUnavailable, "subscription device limit could not be checked")
			return false
		}
		if err := h.s.TenantGet(owner, "outputs", output.ID, output); err != nil {
			fail(w, http.StatusServiceUnavailable, "subscription device limit could not be checked")
			return false
		}
	}
	w.Header().Set("Retry-After", "5")
	fail(w, http.StatusServiceUnavailable, "subscription device limit could not be checked")
	return false
}

func (h *server) readSubscriptionDeviceSet(owner, outputID string) (subscriptionDeviceSet, any, error) {
	var set subscriptionDeviceSet
	err := h.s.TenantGet(owner, "subscription-devices", outputID, &set)
	if errors.Is(err, store.ErrNotFound) {
		return set, nil, nil
	}
	return set, set, err
}

func subscriptionDeviceKind(owner string) string {
	return store.TenantKind(owner, "subscription-devices")
}

func utf8Printable(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func boundedHeader(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		value = strings.ToValidUTF8(value[:limit], "")
	}
	if !utf8Printable(value) {
		return ""
	}
	return value
}
