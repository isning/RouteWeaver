package httpapi

import (
	"context"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"os"
	"routeweaver/internal/backup"
	"routeweaver/internal/domain"
	"routeweaver/internal/notifications"
	"routeweaver/internal/store"
	"strings"
	"time"
)

var notificationWorkerWakeup = make(chan struct{}, 1)

func signalNotificationWorker() {
	select {
	case notificationWorkerWakeup <- struct{}{}:
	default:
	}
}

func (h *server) notificationService() *notifications.Service { return notifications.New(h.s, nil) }
func notificationRecipient(r *http.Request) notifications.Recipient {
	p := current(r)
	return notifications.Recipient{ID: p.Account.ID, Role: p.Account.Role, Enabled: !p.Account.Disabled}
}
func isNotificationValidationError(e error) bool {
	msg := e.Error()
	if strings.HasSuffix(msg, " allows at most ten thresholds") || strings.HasSuffix(msg, " contains an invalid or duplicate threshold") {
		return true
	}
	switch msg {
	case "daily report hour must be between 0 and 23 UTC",
		"repeatHours must be 1–720",
		"automatic delivery requires the channel to be enabled",
		"SMTP host must be a public hostname",
		"SMTP requires valid port and verified tls or starttls",
		"invalid SMTP authentication settings",
		"invalid sender address",
		"at most ten explicit email recipients are allowed",
		"invalid or duplicate email recipient",
		"enabled email requires SMTP host, sender, recipients and authentication secret when a username is set",
		"webhook requires a public HTTPS URL without query, fragment or credentials",
		"enabled webhook requires a destination and signing secret of at least 32 bytes",
		"webhook signing secret is too long",
		"automatic Discord notifications require an enabled channel",
		"Discord requires a valid incoming webhook URL",
		"automatic Telegram notifications require an enabled channel",
		"Telegram requires a numeric chat ID or @username",
		"Telegram bot token is invalid",
		"enabled Telegram requires a chat and bot token",
		"valid id, title (160 bytes) and body (8000 bytes) required",
		"announcement requires a validity window of at most 366 days",
		"audience must be all, admins or selected users",
		"selected audience requires 1–500 user IDs",
		"user IDs are only valid for a selected users audience",
		"invalid or duplicate audience user",
		"administrator required",
		"unsupported channel",
		"channel must be configured and enabled before an explicit test":
		return true
	default:
		return false
	}
}

func notificationError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, notifications.ErrNotFound):
		fail(w, 404, "notification not found")
	case errors.Is(e, notifications.ErrConflict):
		fail(w, 409, e.Error())
	case errors.Is(e, store.ErrConflict):
		fail(w, 409, "notification settings changed; reload before saving")
	case isNotificationValidationError(e):
		fail(w, 400, e.Error())
	default:
		fail(w, 500, "notification operation failed")
	}
}

func (h *server) registerNotifications(r chi.Router) {
	r.Get("/me/notifications", func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UTC()
		v, e := h.notificationService().InboxContext(r.Context(), notificationRecipient(r), now)
		if e != nil {
			fail(w, 500, "cannot read notification inbox")
			return
		}
		writeJSON(w, 200, v)
	})
	r.Post("/me/notifications/{id}/read", func(w http.ResponseWriter, r *http.Request) {
		if e := h.notificationService().MarkRead(notificationRecipient(r), chi.URLParam(r, "id"), time.Now().UTC()); e != nil {
			notificationError(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
}

const (
	notificationSettingsPath = "/admin/notification-settings"
	notificationOutboxPath   = "/admin/notifications/outbox"
	notificationTestPath     = "/admin/notifications/test"
)

type notificationTestRequest struct {
	Channel                  string  `json:"channel" enum:"in-app,email,webhook,discord,telegram"`
	ExpectedSettingsRevision *uint64 `json:"expectedSettingsRevision,omitempty"`
}

func (h *server) registerNotificationAdmin(r chi.Router) {
	r.Get("/admin/announcements", func(w http.ResponseWriter, r *http.Request) {
		v, e := h.notificationService().Announcements()
		if e != nil {
			fail(w, 500, "cannot list announcements")
			return
		}
		writeJSON(w, 200, v)
	})
	save := func(w http.ResponseWriter, r *http.Request) {
		var in notifications.Announcement
		if !decode(w, r, &in) {
			return
		}
		if id := chi.URLParam(r, "id"); id != "" && id != in.ID {
			fail(w, 400, "announcement id mismatch")
			return
		}
		if in.Audience == "users" {
			st, e := h.s.State()
			if e != nil {
				fail(w, 500, "cannot check audience")
				return
			}
			known := map[string]bool{}
			for _, u := range st.Users {
				known[u.ID] = true
			}
			for _, id := range in.UserIDs {
				if !known[id] {
					fail(w, 400, "announcement audience contains an unknown user")
					return
				}
			}
		}
		if e := h.notificationService().SaveAnnouncement(in); e != nil {
			notificationError(w, e)
			return
		}
		signalNotificationWorker()
		if e := h.s.Audit(current(r).Account.ID, "announcement.saved", in.ID); e != nil {
			fail(w, 500, "announcement saved, but audit could not be recorded")
			return
		}
		writeJSON(w, 200, in)
	}
	r.Post("/admin/announcements", save)
	r.Put("/admin/announcements/{id}", save)
	r.Delete("/admin/announcements/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if !domain.ValidID(id) {
			fail(w, 400, "invalid announcement id")
			return
		}
		if e := h.notificationService().DeleteAnnouncement(id); e != nil {
			notificationError(w, e)
			return
		}
		_ = h.s.Audit(current(r).Account.ID, "announcement.deleted", id)
		writeJSON(w, 200, map[string]any{"deleted": true, "id": id})
	})
	r.Get(notificationSettingsPath, func(w http.ResponseWriter, r *http.Request) {
		v, e := h.notificationService().Settings()
		if e != nil {
			fail(w, 500, "cannot read notification settings")
			return
		}
		writeJSON(w, 200, v)
	})
	r.Put(notificationSettingsPath, func(w http.ResponseWriter, r *http.Request) {
		var in notifications.SettingsInput
		if !decode(w, r, &in) {
			return
		}
		n := h.notificationService()
		var v notifications.SettingsView
		var e error
		for attempt := 0; attempt < 4; attempt++ {
			cur, readErr := n.Settings()
			if readErr != nil {
				fail(w, 500, "cannot read notification settings")
				return
			}
			in.Revision = cur.Revision
			v, e = n.SaveSettings(in)
			if !errors.Is(e, notifications.ErrConflict) && !errors.Is(e, store.ErrConflict) {
				break
			}
		}
		if e != nil {
			notificationError(w, e)
			return
		}
		if e = h.s.Audit(current(r).Account.ID, "notification-settings.saved", fmt.Sprintf("revision-%d", v.Revision)); e != nil {
			fail(w, 500, "settings saved, but audit could not be recorded")
			return
		}
		writeJSON(w, 200, v)
	})
	r.Get(notificationOutboxPath, func(w http.ResponseWriter, r *http.Request) {
		v, e := h.notificationService().Outbox()
		if e != nil {
			fail(w, 500, "cannot read notification outbox")
			return
		}
		writeJSON(w, 200, v)
	})
	r.Post(notificationTestPath, func(w http.ResponseWriter, r *http.Request) {
		var in notificationTestRequest
		if !decode(w, r, &in) {
			return
		}
		n := h.notificationService()
		now := time.Now().UTC()
		recipient := notificationRecipient(r)
		var eventID string
		var e error
		for attempt := 0; attempt < 4; attempt++ {
			cur, readErr := n.Settings()
			if readErr != nil {
				fail(w, 500, "cannot read notification settings")
				return
			}
			rev := cur.Revision
			eventID, e = n.TestWithSettingsRevision(in.Channel, recipient, now, &rev)
			if !errors.Is(e, notifications.ErrConflict) && !errors.Is(e, store.ErrConflict) {
				break
			}
		}
		if e != nil {
			notificationError(w, e)
			return
		}
		if e = h.s.Audit(current(r).Account.ID, "notification.test-requested", eventID); e != nil {
			fail(w, 500, "test queued, but audit could not be recorded")
			return
		}
		dispatchCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		dispatchErr := n.DispatchEvent(dispatchCtx, []notifications.Recipient{recipient}, time.Now().UTC(), eventID)
		cancel()
		outbox, e := n.Outbox()
		if e != nil {
			if dispatchErr != nil {
				fail(w, 503, "test remains queued; check outbox status")
				return
			}
			fail(w, 500, "test attempted; cannot read outbox status")
			return
		}
		for _, d := range outbox {
			if d.EventID == eventID {
				status := http.StatusOK
				if dispatchErr != nil {
					status = http.StatusAccepted
				}
				writeJSON(w, status, d)
				return
			}
		}
		if dispatchErr != nil {
			fail(w, 503, "test remains queued; check outbox status")
			return
		}
		fail(w, 500, "test result could not be found")
	})
}

// RunNotificationBatch advances one keyset page. Evaluation failure does not
// suppress already-durable delivery, and dispatch uses the COMPLETE current
// audience rather than accidentally cancelling recipients outside this page.
func RunNotificationBatch(ctx context.Context, s *store.Store, after string, now time.Time) (string, error) {
	return runNotificationBatchWithBudget(ctx, s, after, now, 5*time.Second, store.DefaultNotificationColdBudget())
}

func runNotificationBatch(ctx context.Context, s *store.Store, after string, now time.Time, evaluationBudget time.Duration) (string, error) {
	return runNotificationBatchWithBudget(ctx, s, after, now, evaluationBudget, store.DefaultNotificationColdBudget())
}
func runNotificationBatchWithBudget(ctx context.Context, s *store.Store, after string, now time.Time, evaluationBudget time.Duration, budget store.NotificationColdBudget) (string, error) {
	return (&server{s: s}).runNotificationBatch(ctx, after, now, evaluationBudget, budget)
}

func (h *server) runNotificationBatch(ctx context.Context, after string, now time.Time, evaluationBudget time.Duration, budget store.NotificationColdBudget) (string, error) {
	s := h.s
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	evaluationCtx, finishEvaluation := context.WithTimeout(ctx, evaluationBudget)
	defer finishEvaluation()
	started := time.Now()
	inputCtx, finishInput := context.WithTimeout(evaluationCtx, 2*time.Second)
	page, inputErr := s.NotificationInputPageWithBudget(inputCtx, after, store.NotificationPageSize, now, budget)
	inputErr = errors.Join(inputErr, inputCtx.Err())
	finishInput()
	if errors.Is(inputErr, context.DeadlineExceeded) && evaluationCtx.Err() == nil {
		// A slow host can make the maximum page impossible to commit. Retry a
		// smaller atomic input page inside the same evaluation budget; successful
		// keyset advancement reflects only that committed page, never skipped IDs.
		page, inputErr = s.NotificationInputPageWithBudget(evaluationCtx, after, 10, now, budget)
	}
	n := h.notificationService()
	// Usage-bearing snapshots require a committed projection transaction. A cold
	// refusal can also return explicitly usage-unknown policy/expiry snapshots.
	users := page.Users
	next, evaluateErr := evaluateNotificationRecipients(evaluationCtx, page.Recipients, users, after, page.Next, now, n.EvaluateContext)

	var providerErr, reportErr error
	if after == "" && evaluationCtx.Err() == nil {
		providerErr = h.evaluateProviderAllowancesContext(evaluationCtx, now)
		reportErr = h.evaluateDailyNotificationReport(evaluationCtx, n, now)
	}
	evaluateErr = errors.Join(evaluateErr, evaluationCtx.Err())
	finishEvaluation()
	recipients, recipientErr := s.NotificationRecipients(ctx)
	var dispatchErr error
	if recipientErr == nil {
		dispatchErr = n.DispatchBounded(ctx, recipients, now.Add(time.Since(started)), 1000)
	}
	return next, notificationBatchError(inputErr, evaluateErr, providerErr, reportErr, recipientErr, dispatchErr)
}

func (h *server) evaluateDailyNotificationReport(ctx context.Context, service *notifications.Service, now time.Time) error {
	due, err := service.DailyReportDue(ctx, now)
	if err != nil || !due {
		return err
	}
	inventory, err := h.s.NotificationInventoryCounts(ctx)
	if err != nil {
		return err
	}
	if dir := h.opts.BackupScheduleDir; dir != "" {
		state, err := backup.ReadScheduleState(dir)
		switch {
		case errors.Is(err, os.ErrNotExist):
			inventory.BackupStatus = "No scheduled backup recorded"
		case err != nil:
			inventory.BackupStatus = "Scheduled backup status unavailable"
		case state.LastAttempt != nil:
			inventory.BackupStatus = "Last scheduled backup attempt " + state.LastAttempt.Outcome + " at " + state.LastAttempt.FinishedAt.UTC().Format(time.RFC3339)
		default:
			inventory.BackupStatus = "No scheduled backup attempt recorded"
		}
		if err == nil {
			if !state.Complete.IsZero() {
				inventory.BackupStatus += "\nLast delivered backup interval: " + state.Complete.UTC().Format(time.RFC3339)
			}
			if !state.Pending.IsZero() {
				inventory.BackupStatus += "\nPending backup interval: " + state.Pending.UTC().Format(time.RFC3339)
			}
		}
		if settings, err := backup.ReadScheduleSettings(dir); err == nil && settings.Paused {
			inventory.BackupStatus += "\nScheduled backups paused"
		}
	}
	return service.EvaluateDailyReport(ctx, now, inventory)
}

// Pending is normal incomplete work, not a replacement for a real evaluation or
// delivery failure. Preserve actual failures when a batch has both outcomes.
func notificationBatchError(inputErr error, others ...error) error {
	otherErr := errors.Join(others...)
	if otherErr != nil && errors.Is(inputErr, store.ErrNotificationRebuildPending) {
		return otherErr
	}
	return errors.Join(inputErr, otherErr)
}

// Partial enqueue must resume after the last committed user, not after the
// entire input page: otherwise a repeatedly expensive prefix can starve its tail.
func evaluateNotificationRecipients(ctx context.Context, recipients []notifications.Recipient, users []notifications.UserSnapshot, after, pageNext string, now time.Time, evaluate func(context.Context, []notifications.Recipient, []notifications.UserSnapshot, time.Time) error) (string, error) {
	completed := after
	for offset := 0; offset < len(recipients); offset += 10 {
		end := offset + 10
		if end > len(recipients) {
			end = len(recipients)
		}
		chunk := recipients[offset:end]
		if err := evaluate(ctx, chunk, users, now); err != nil {
			return completed, err
		}
		for _, recipient := range chunk {
			if !(recipient.ID == "operator" && recipient.Role == "admin") {
				completed = recipient.ID
			}
		}
	}
	return pageNext, nil
}

// RunNotifications is the same-process bounded worker. One current-user page
// per tick gives a finite full-sweep delay; restarting at page zero is safe
// because event identities and dedupe facts are durable. No network broker.
func RunNotifications(ctx context.Context, s *store.Store, interval time.Duration, report func(error)) {
	RunNotificationsWithBudget(ctx, s, interval, store.DefaultNotificationColdBudget(), "", report)
}
func RunNotificationsWithBudget(ctx context.Context, s *store.Store, interval time.Duration, budget store.NotificationColdBudget, backupScheduleDir string, report func(error)) {
	if err := budget.Validate(); err != nil {
		if report != nil {
			report(err)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	if interval < time.Second {
		interval = time.Minute
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	after := ""
	h := &server{s: s, opts: Options{BackupScheduleDir: backupScheduleDir}}
	run := func() time.Duration {
		next, err := h.runNotificationBatch(ctx, after, time.Now().UTC(), 5*time.Second, budget)
		after = next
		if err != nil && ctx.Err() == nil && report != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				report(errors.New("notification batch reached its time budget; durable partial progress is retained for later ticks"))
			case errors.Is(err, store.ErrNotificationRebuildPending):
				report(errors.New("notification quota totals are rebuilding in bounded steps; expiry and retained outbox processing continue"))
			case errors.Is(err, store.ErrNotificationColdBudget):
				report(errors.New("notification quota reconstruction encountered a record exceeding the step budget; retained outbox processing continues; review notification maintenance guidance"))
			default:
				report(errors.New("notification evaluation or dispatch failed; retained facts were not discarded"))
			}
		}
		return notificationContinuationDelay(interval, err)
	}
	timer.Reset(run())
	for {
		select {
		case <-ctx.Done():
			return
		case <-notificationWorkerWakeup:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(run())
		case <-timer.C:
			timer.Reset(run())
		}
	}
}

// Only a committed, otherwise successful incomplete chunk gets accelerated.
// Delay starts after completion, leaving admission/other writers headroom; real
// errors, oversized records and stalled deadlines use the ordinary backoff.
func notificationContinuationDelay(interval time.Duration, err error) time.Duration {
	if errors.Is(err, store.ErrNotificationRebuildPending) {
		return min(interval, time.Second)
	}
	return interval
}
