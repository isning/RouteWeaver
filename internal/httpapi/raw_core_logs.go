package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"routeweaver/internal/diagnostics"
)

const rawCoreLogsPath = "/admin/instances/{instanceId}/core-logs"
const rawCoreLogSettingsPath = rawCoreLogsPath + "/settings"

type rawCoreLogSettingsUpdate struct {
	ExpectedRevision string `json:"expectedRevision" doc:"Use the latest revision, or an empty string for initial settings."`
	Enabled          bool   `json:"enabled" required:"false"`
	RetentionSeconds int64  `json:"retentionSeconds" enum:"3600,86400,604800"`
}

// Keep the wire fields without promoting the settings validation method.
type RawCoreLogSettings diagnostics.RawCoreSettings

type rawCoreLogView struct {
	RawCoreLogSettings
	CollectionState string                      `json:"collectionState" enum:"disabled,not_reported,recent,stale"`
	LastReceivedAt  *time.Time                  `json:"lastReceivedAt" nullable:"true"`
	Events          []diagnostics.RawCoreRecord `json:"events" nullable:"false"`
	Dropped         uint32                      `json:"dropped"`
}

func rawCoreError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, diagnostics.ErrRawCoreConflict):
		fail(w, 409, "raw core log sequence conflict")
	case errors.Is(e, diagnostics.ErrRawCoreRate):
		fail(w, 429, "raw core log reporting is rate limited")
	case errors.Is(e, diagnostics.ErrRawCoreCapacity):
		fail(w, 503, "raw core log capacity reached")
	default:
		coreDiagnosticError(w, e)
	}
}
func (h *server) registerRawCoreLogAgent(r chi.Router) {
	r.Get("/agent/instances/{instanceId}/core-logs/settings", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		enrollment, ok := h.agentIdentity(w, r)
		if !ok {
			return
		}
		settings, e := h.s.AgentRawCoreSettings(enrollment.Scope, time.Now().UTC())
		if e != nil {
			rawCoreError(w, e)
			return
		}
		writeJSON(w, 200, settings)
	})
	r.Post("/agent/instances/{instanceId}/core-logs", func(w http.ResponseWriter, r *http.Request) {
		enrollment, ok := h.agentIdentity(w, r)
		if !ok {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
		var report diagnostics.RawCoreReport
		if !decode(w, r, &report) {
			return
		}
		if report.Scope != enrollment.Scope {
			fail(w, 403, "raw core log scope mismatch")
			return
		}
		receipt, e := h.s.AcceptRawCoreLogs(report, time.Now().UTC())
		if e != nil {
			rawCoreError(w, e)
			return
		}
		writeJSON(w, 200, receipt)
	})
}
func (h *server) registerRawCoreLogAdmin(r chi.Router) {
	r.Get(rawCoreLogSettingsPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		settings, e := h.s.RawCoreSettings(chi.URLParam(r, "instanceId"))
		if e != nil {
			rawCoreError(w, e)
			return
		}
		writeJSON(w, 200, settings)
	})
	r.Put(rawCoreLogSettingsPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var in rawCoreLogSettingsUpdate
		if !decode(w, r, &in) {
			return
		}
		id := chi.URLParam(r, "instanceId")
		var settings diagnostics.RawCoreSettings
		var e error
		for attempt := 0; attempt < 4; attempt++ {
			cur, readErr := h.s.RawCoreSettings(id)
			if readErr != nil {
				rawCoreError(w, readErr)
				return
			}
			settings, e = h.s.SetRawCoreSettings(id, cur.Revision, in.Enabled, in.RetentionSeconds)
			if !errors.Is(e, diagnostics.ErrRawCoreConflict) {
				break
			}
		}
		if e != nil {
			rawCoreError(w, e)
			return
		}
		writeJSON(w, 200, settings)
	})
	r.Get(rawCoreLogsPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		query := r.URL.Query()
		stream, q, format := query.Get("stream"), query.Get("q"), query.Get("format")
		if (stream != "" && stream != "stdout" && stream != "stderr") || len(q) > 128 || !utf8.ValidString(q) || (format != "" && format != "ndjson") {
			fail(w, 400, "invalid raw core log filter")
			return
		}
		now := time.Now().UTC()
		since := time.Time{}
		if v := query.Get("since"); v != "" {
			var e error
			since, e = time.Parse(time.RFC3339, v)
			if e != nil || since.After(now.Add(time.Minute)) {
				fail(w, 400, "invalid log time filter")
				return
			}
		}
		id := chi.URLParam(r, "instanceId")
		history, settings, e := h.s.RawCoreLogsWithSettings(id, now)
		if e != nil {
			rawCoreError(w, e)
			return
		}
		events := []diagnostics.RawCoreRecord{}
		for _, event := range history.Events {
			if (stream == "" || event.Stream == stream) && (q == "" || strings.Contains(event.Text, q)) && !event.ObservedAt.Before(since) {
				events = append(events, event)
			}
		}
		if format == "ndjson" {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Content-Disposition", `attachment; filename="core-logs.ndjson"`)
			enc := json.NewEncoder(w)
			for _, event := range events {
				if enc.Encode(event) != nil {
					return
				}
			}
			return
		}
		state := "not_reported"
		if history.LastReceivedAt != nil {
			state = "stale"
			if now.Sub(*history.LastReceivedAt) < 30*time.Second {
				state = "recent"
			}
		}
		if !settings.Enabled {
			state = "disabled"
		}
		writeJSON(w, 200, rawCoreLogView{
			RawCoreLogSettings: RawCoreLogSettings(settings), CollectionState: state,
			LastReceivedAt: history.LastReceivedAt, Events: events, Dropped: history.Dropped,
		})
	})
}
