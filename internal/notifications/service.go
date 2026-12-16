package notifications

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

func (s *Service) Settings() (SettingsView, error) {
	st, e := s.read(Scope{})
	if e != nil {
		return SettingsView{}, e
	}
	return settingsView(st), nil
}
func settingsView(st State) SettingsView {
	return SettingsView{Settings: st.Settings, SMTPPasswordSet: st.Secrets.SMTPPassword != "", WebhookSecretSet: st.Secrets.WebhookSecret != "", DiscordWebhookSet: st.Secrets.DiscordWebhookURL != "", TelegramBotTokenSet: st.Secrets.TelegramBotToken != ""}
}
func (s *Service) SaveSettings(in SettingsInput) (SettingsView, error) {
	var out SettingsView
	err := s.update(Scope{}, func(st *State) error {
		if in.Revision != st.Settings.Revision {
			return ErrConflict
		}
		if in.DiscordOverride != nil {
			in.Settings.Discord = *in.DiscordOverride
		} else {
			in.Settings.Discord = st.Settings.Discord
		}
		if in.TelegramOverride != nil {
			in.Settings.Telegram = *in.TelegramOverride
			in.Settings.Telegram.ChatID = strings.TrimSpace(in.Settings.Telegram.ChatID)
		} else {
			in.Settings.Telegram = st.Settings.Telegram
		}
		secret := st.Secrets
		if in.TelegramBotToken != nil {
			secret.TelegramBotToken = strings.TrimSpace(*in.TelegramBotToken)
		}
		if in.SMTPPassword != nil {
			secret.SMTPPassword = *in.SMTPPassword
		}
		if in.WebhookSecret != nil {
			secret.WebhookSecret = *in.WebhookSecret
		}
		if in.DiscordWebhookURL != nil {
			secret.DiscordWebhookURL = strings.TrimSpace(*in.DiscordWebhookURL)
		}
		if e := validateSettings(in.Settings, secret); e != nil {
			return e
		}
		st.Settings = in.Settings
		st.Settings.Revision++
		st.Secrets = secret
		out = settingsView(*st)
		return nil
	})
	return out, err
}
func (s *Service) SaveAnnouncement(a Announcement) error {
	if e := validateAnnouncement(a); e != nil {
		return e
	}
	return s.update(Scope{}, func(st *State) error { st.Announcements[a.ID] = a; return nil })
}
func (s *Service) DeleteAnnouncement(id string) error {
	if strings.TrimSpace(id) == "" {
		return ErrNotFound
	}
	return s.update(Scope{Announcements: true}, func(st *State) error {
		if _, ok := st.Announcements[id]; !ok {
			return ErrNotFound
		}
		delete(st.Announcements, id)
		return nil
	})
}
func (s *Service) Announcements() ([]Announcement, error) {
	st, e := s.read(Scope{Announcements: true})
	if e != nil {
		return nil, e
	}
	out := []Announcement{}
	for _, a := range st.Announcements {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func enqueue(st *State, e Event, channels []string, explicit bool) {
	if _, ok := st.Events[e.EventID]; ok {
		// An operator may restore the audience of an unpublished/cancelled in-app
		// notice. Reuse its identity/read receipt; never replay external delivery.
		if e.AnnouncementID != "" {
			k := deliveryKey(e.EventID, "in-app")
			d, exists := st.Deliveries[k]
			if exists && d.Status == "cancelled" {
				d.Status = "queued"
				d.Attempts = 0
				d.NextAttemptAt = e.CreatedAt
				d.LastError = ""
				st.Deliveries[k] = d
			}
		}
		return
	}
	st.Events[e.EventID] = e
	for _, channel := range channels {
		st.Deliveries[deliveryKey(e.EventID, channel)] = Delivery{EventID: e.EventID, Channel: channel, Status: "queued", NextAttemptAt: e.CreatedAt, CreatedAt: e.CreatedAt, SettingsRevision: st.Settings.Revision, Explicit: explicit}
	}
}
func reminderChannels(st *State, operator bool) []string {
	channels := []string{}
	if st.Settings.InApp {
		channels = append(channels, "in-app")
	}
	// Account reminders stay in the owner's inbox. External destinations are
	// explicit operator endpoints, never assumed to be a user's email address.
	if operator && st.Settings.Email.Enabled && st.Settings.Email.Automatic {
		channels = append(channels, "email")
	}
	if operator && st.Settings.Webhook.Enabled && st.Settings.Webhook.Automatic {
		channels = append(channels, "webhook")
	}
	if operator && st.Settings.Discord.Enabled && st.Settings.Discord.Automatic {
		channels = append(channels, "discord")
	}
	if operator && st.Settings.Telegram.Enabled && st.Settings.Telegram.Automatic {
		channels = append(channels, "telegram")
	}
	return channels
}

// Evaluate uses server-derived snapshots. A stable cycle ID prevents a repeated
// evaluation or process restart from duplicating a threshold notification.
func (s *Service) Evaluate(recipients []Recipient, users []UserSnapshot, now time.Time) error {
	return s.EvaluateContext(context.Background(), recipients, users, now)
}
func (s *Service) EvaluateContext(ctx context.Context, recipients []Recipient, users []UserSnapshot, now time.Time) error {
	change := func(st *State) error {
		for _, a := range st.Announcements {
			for _, r := range recipients {
				if err := ctx.Err(); err != nil {
					return err
				}
				if eligible(a, r, now) {
					expiry := a.ExpiresAt
					enqueue(st, Event{EventID: key("announcement", a.ID, r.ID), Kind: "announcement", RecipientID: r.ID, Title: a.Title, Body: a.Body, CreatedAt: a.StartsAt, ExpiresAt: &expiry, AnnouncementID: a.ID}, []string{"in-app"}, false)
				}
			}
		}
		enabled := map[string]bool{}
		for _, r := range recipients {
			if err := ctx.Err(); err != nil {
				return err
			}
			enabled[r.ID] = r.Enabled
		}
		for _, u := range users {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !u.Enabled || !enabled[u.UserID] || u.CycleID == "" || u.UsedBytes < 0 || u.QuotaBytes < 0 {
				continue
			}
			channels := reminderChannels(st, false)
			if len(channels) == 0 {
				continue
			}
			if !u.UsageUnknown && u.QuotaBytes > 0 {
				for _, threshold := range st.Settings.QuotaPercent {
					// Split arithmetic preserves exact byte boundaries without overflow.
					if u.UsedBytes >= percentCeiling(u.QuotaBytes, threshold) {
						enqueue(st, Event{EventID: key("quota", u.UserID, u.CycleID, threshold), Kind: "quota", RecipientID: u.UserID, Title: "Usage reminder", Body: fmt.Sprintf("Your usage has reached %d%% of the allowance for this cycle.", threshold), CreatedAt: now}, channels, false)
					}
				}
			}
			if u.ExpiresAt != nil && now.Before(*u.ExpiresAt) {
				for _, hours := range st.Settings.ExpiryHours {
					if u.ExpiresAt.Sub(now) <= time.Duration(hours)*time.Hour {
						// Repeat buckets are anchored to expiry, rather than wall-clock midnight.
						bucket := int64(u.ExpiresAt.Sub(now) / (time.Duration(st.Settings.RepeatHours) * time.Hour))
						enqueue(st, Event{EventID: key("expiry", u.UserID, u.ExpiresAt.UTC(), hours, bucket), Kind: "expiry", RecipientID: u.UserID, Title: "Service expiry reminder", Body: fmt.Sprintf("Your service expires within %d hours.", hours), CreatedAt: now, ExpiresAt: u.ExpiresAt}, channels, false)
					}
				}
			}
		}
		return nil
	}
	return s.update(Scope{Context: ctx, Announcements: true, SelectEventIDs: selectNotificationEvents(change)}, change)
}

// EvaluateProvider only accepts fresh, explicit inventory observations. It is
// not wired to tenant traffic meters, which are not a provider billing source.
func (s *Service) EvaluateProvider(p ProviderSnapshot, now time.Time) error {
	return s.EvaluateProviderContext(context.Background(), p, now)
}
func (s *Service) EvaluateProviderContext(ctx context.Context, p ProviderSnapshot, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.ID == "" || p.CycleID == "" || p.ObservedAt.IsZero() || p.ObservedAt.After(now.Add(time.Minute)) || now.Sub(p.ObservedAt) > 15*time.Minute || p.TotalBytes <= 0 || p.RemainingBytes < 0 || p.RemainingBytes > p.TotalBytes {
		return fmt.Errorf("fresh provider allowance observation required")
	}
	source := "recorded allowance"
	switch p.Source {
	case "nic_estimate":
		source = "NIC estimate, operator-reconciled"
	case "provider_statement":
		source = "operator-entered provider statement"
	case "":
	default:
		return fmt.Errorf("unknown provider allowance source")
	}
	change := func(st *State) error {
		channels := reminderChannels(st, true)
		if len(channels) == 0 {
			return nil
		}
		for _, percent := range st.Settings.ProviderRemainingPercent {
			if p.RemainingBytes <= percentFloor(p.TotalBytes, percent) {
				enqueue(st, Event{EventID: key("provider-quota", p.ID, p.CycleID, percent), Kind: "provider-quota", AdminOnly: true, Title: "Provider allowance reminder", Body: fmt.Sprintf("Provider resource %s has at most %d%% of its recorded allowance remaining (%s).", p.ID, percent, source), CreatedAt: now}, channels, false)
			}
		}
		if p.ExpiresAt != nil && now.Before(*p.ExpiresAt) {
			for _, hours := range st.Settings.ExpiryHours {
				if p.ExpiresAt.Sub(now) <= time.Duration(hours)*time.Hour {
					bucket := int64(p.ExpiresAt.Sub(now) / (time.Duration(st.Settings.RepeatHours) * time.Hour))
					enqueue(st, Event{EventID: key("provider-expiry", p.ID, p.ExpiresAt.UTC(), hours, bucket), Kind: "provider-expiry", AdminOnly: true, Title: "Provider expiry reminder", Body: fmt.Sprintf("Provider resource %s expires within %d hours.", p.ID, hours), CreatedAt: now, ExpiresAt: p.ExpiresAt}, channels, false)
				}
			}
		}
		return nil
	}
	return s.update(Scope{Context: ctx, Announcements: false, SelectEventIDs: selectNotificationEvents(change)}, change)
}

func (s *Service) DailyReportDue(ctx context.Context, now time.Time) (bool, error) {
	now = now.UTC()
	id := key("daily-report", now.Format(time.DateOnly))
	state, err := s.read(Scope{Context: ctx, EventIDs: []string{id}})
	if err != nil {
		return false, err
	}
	hour := state.Settings.DailyReportUTCHour
	_, exists := state.Events[id]
	return hour != nil && now.Hour() >= *hour && !exists && len(reminderChannels(&state, true)) != 0, nil
}

type InventoryCounts struct {
	Hosts, Cores, Listeners, Users, DisabledUsers, Deployments, PublishedRoutes int
	BackupStatus                                                                string
}

// EvaluateDailyReport queues at most one operator digest per UTC day.
func (s *Service) EvaluateDailyReport(ctx context.Context, now time.Time, inventory InventoryCounts) error {
	now = now.UTC()
	change := func(st *State) error {
		hour := st.Settings.DailyReportUTCHour
		if hour == nil || now.Hour() < *hour {
			return nil
		}
		channels := reminderChannels(st, true)
		if len(channels) == 0 {
			return nil
		}
		day := now.Format(time.DateOnly)
		expires := now.AddDate(0, 0, 7)
		body := fmt.Sprintf("%s UTC\nRegistered servers: %d\nRegistered cores: %d\nRegistered listeners: %d\nRegistered users: %d\nDisabled users: %d\nSaved deployments: %d\nPublished routes: %d",
			day, inventory.Hosts, inventory.Cores, inventory.Listeners, inventory.Users, inventory.DisabledUsers, inventory.Deployments, inventory.PublishedRoutes)
		if inventory.BackupStatus != "" {
			body += "\n" + inventory.BackupStatus
		}
		enqueue(st, Event{
			EventID: key("daily-report", day), Kind: "daily-report", AdminOnly: true,
			Title:     "RouteWeaver daily inventory report",
			Body:      body,
			CreatedAt: now, ExpiresAt: &expires,
		}, channels, false)
		return nil
	}
	return s.update(Scope{Context: ctx, SelectEventIDs: selectNotificationEvents(change)}, change)
}

func visible(st State, e Event, r Recipient, now time.Time) bool {
	if !r.Enabled || e.AdminOnly && r.Role != "admin" || !e.AdminOnly && e.RecipientID != r.ID {
		return false
	}
	if e.AnnouncementID != "" {
		a, ok := st.Announcements[e.AnnouncementID]
		return ok && eligible(a, r, now)
	}
	return e.ExpiresAt == nil || now.Before(*e.ExpiresAt)
}
func (s *Service) Inbox(r Recipient, now time.Time) ([]InboxItem, error) {
	return s.InboxContext(context.Background(), r, now)
}
func (s *Service) InboxContext(ctx context.Context, r Recipient, now time.Time) ([]InboxItem, error) {
	st, e := s.read(Scope{Context: ctx, Inbox: &r, InboxAt: now})
	if e != nil {
		return nil, e
	}
	out := []InboxItem{}
	for _, event := range st.Events {
		d, ok := st.Deliveries[deliveryKey(event.EventID, "in-app")]
		if !ok || d.Status != "available" || !visible(st, event, r, now) {
			continue
		}
		if event.AnnouncementID != "" {
			a := st.Announcements[event.AnnouncementID]
			event.Title = a.Title
			event.Body = a.Body
			expiry := a.ExpiresAt
			event.ExpiresAt = &expiry
		}
		item := InboxItem{Event: event}
		if read, ok := st.Reads[r.ID+"/"+event.EventID]; ok {
			item.ReadAt = &read
		}
		out = append(out, item)
	}
	sortedEvents(out)
	if len(out) > 200 {
		out = out[:200]
	}
	return out, nil
}
func (s *Service) MarkRead(r Recipient, eventID string, now time.Time) error {
	return s.update(Scope{EventIDs: []string{eventID}, ReceiptOwner: r.ID}, func(st *State) error {
		event, ok := st.Events[eventID]
		d := st.Deliveries[deliveryKey(eventID, "in-app")]
		if !ok || d.Status != "available" || !visible(*st, event, r, now) {
			return ErrNotFound
		}
		readKey := r.ID + "/" + eventID
		if _, ok := st.Reads[readKey]; !ok {
			st.Reads[readKey] = now
		}
		return nil
	})
}
func (s *Service) Outbox() ([]OutboxItem, error) {
	st, e := s.read(Scope{History: true})
	if e != nil {
		return nil, e
	}
	out := []OutboxItem{}
	for _, d := range st.Deliveries {
		event := st.Events[d.EventID]
		item := OutboxItem{EventID: d.EventID, Channel: d.Channel, Status: d.Status, Attempts: d.Attempts, NextAttemptAt: d.NextAttemptAt, LastError: d.LastError, CreatedAt: d.CreatedAt, Kind: event.Kind, Title: event.Title}
		if d.Status == "queued" || d.Status == "retrying" {
			until := st.ChannelCooldowns[d.Channel]
			if !until.IsZero() && !until.Before(item.NextAttemptAt) {
				item.NextAttemptAt = until
				item.ChannelCooldownUntil = &until
			}
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].EventID+out[i].Channel < out[j].EventID+out[j].Channel
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if len(out) > 500 {
		out = out[:500]
	}
	return out, nil
}

// TestWithSettingsRevision records explicit permission for exactly this
// event/channel and binds external channel tests to the configuration revision
// reviewed by the caller inside the enqueue transaction.
func (s *Service) TestWithSettingsRevision(channel string, r Recipient, now time.Time, expected *uint64) (string, error) {
	if r.Role != "admin" || !r.Enabled {
		return "", fmt.Errorf("administrator required")
	}
	idBytes := make([]byte, 16)
	if _, e := rand.Read(idBytes); e != nil {
		return "", e
	}
	id := hex.EncodeToString(idBytes)
	err := s.update(Scope{EventIDs: []string{id}}, func(st *State) error {
		if channel != "in-app" && channel != "email" && channel != "webhook" && channel != "discord" && channel != "telegram" {
			return fmt.Errorf("unsupported channel")
		}
		if channel != "in-app" && (expected == nil || *expected != st.Settings.Revision) {
			return ErrConflict
		}
		if channel == "email" && !st.Settings.Email.Enabled || channel == "webhook" && !st.Settings.Webhook.Enabled || channel == "discord" && !st.Settings.Discord.Enabled || channel == "telegram" && !st.Settings.Telegram.Enabled {
			return fmt.Errorf("channel must be configured and enabled before an explicit test")
		}
		enqueue(st, Event{EventID: id, Kind: "test", RecipientID: r.ID, Title: "RouteWeaver notification test", Body: "This is an explicitly requested notification-channel test.", CreatedAt: now}, []string{channel}, true)
		return nil
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// Dispatch resumes durable queued/retrying/expired-lease work. The same eventId
// is retained after crashes and retries. Receiver idempotency is necessary:
// acceptance followed by a lost response can produce another delivery attempt.
func (s *Service) Dispatch(ctx context.Context, recipients []Recipient, now time.Time) error {
	return s.dispatch(ctx, recipients, now, "", "")
}

// DispatchBounded is the worker's larger, time-bounded drain budget. Channel
// authorization and per-message leases remain identical to ordinary dispatch.
func (s *Service) DispatchBounded(ctx context.Context, recipients []Recipient, now time.Time, maxRounds int) error {
	external := maxRounds / 10
	if external < 1 {
		external = 1
	}
	channels := []struct {
		name   string
		rounds int
	}{{"in-app", 0}, {"email", external}, {"webhook", external}, {"discord", external}, {"telegram", external}}
	if maxRounds < len(channels) || maxRounds > 1000 {
		return fmt.Errorf("dispatch round budget must be 5-1000")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	started := time.Now()
	channels[0].rounds = maxRounds - (len(channels)-1)*external
	failures := make([]error, len(channels))
	// Deliver local in-app notifications first so slow external channels never delay inbox visibility.
	inAppCtx, stopInApp := context.WithTimeout(ctx, 10*time.Second)
	errInApp := s.dispatchWithClockBudget(inAppCtx, recipients, func() time.Time { return now.Add(time.Since(started)) }, "", channels[0].name, channels[0].rounds)
	failures[0] = errors.Join(errInApp, inAppCtx.Err())
	stopInApp()
	var wg sync.WaitGroup
	for i := 1; i < len(channels); i++ {
		channel := channels[i]
		wg.Add(1)
		go func(idx int, name string, rounds int) {
			defer wg.Done()
			channelCtx, stop := context.WithTimeout(ctx, 10*time.Second)
			defer stop()
			err := s.dispatchWithClockBudget(channelCtx, recipients, func() time.Time { return now.Add(time.Since(started)) }, "", name, rounds)
			failures[idx] = errors.Join(err, channelCtx.Err())
		}(i, channel.name, channel.rounds)
	}
	wg.Wait()
	return errors.Join(failures...)
}
func (s *Service) DispatchEvent(ctx context.Context, recipients []Recipient, now time.Time, eventID string) error {
	return s.dispatch(ctx, recipients, now, eventID, "")
}
func (s *Service) DeliverInApp(ctx context.Context, recipients []Recipient, now time.Time) error {
	return s.dispatch(ctx, recipients, now, "", "in-app")
}
func (s *Service) dispatch(ctx context.Context, recipients []Recipient, now time.Time, eventID, onlyChannel string) error {
	started := time.Now()
	return s.dispatchWithClock(ctx, recipients, func() time.Time {
		return now.Add(time.Since(started))
	}, eventID, onlyChannel)
}

// dispatchWithClock keeps time as an internal system seam. Callers supply the
// initial logical time; production advances it monotonically during transport I/O.
func (s *Service) dispatchWithClock(ctx context.Context, recipients []Recipient, clock func() time.Time, eventID, onlyChannel string) error {
	return s.dispatchWithClockBudget(ctx, recipients, clock, eventID, onlyChannel, 100)
}
func (s *Service) dispatchWithClockBudget(ctx context.Context, recipients []Recipient, clock func() time.Time, eventID, onlyChannel string, maxRounds int) error {
	for n := 0; n < maxRounds; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		var delivery Delivery
		var event Event
		var config Settings
		var secrets Secrets
		claimed := false
		progressed := false
		claimAt := clock()
		err := s.update(Scope{Context: ctx, PendingAt: &claimAt, PendingLimit: 16, PendingEventID: eventID, OnlyChannel: onlyChannel}, func(st *State) error {
			keys := make([]string, 0, len(st.Deliveries))
			for k := range st.Deliveries {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				d := st.Deliveries[k]
				if onlyChannel != "" && d.Channel != onlyChannel {
					continue
				}
				if eventID != "" && d.EventID != eventID {
					continue
				}
				if d.Status != "queued" && d.Status != "retrying" && d.Status != "sending" {
					continue
				}
				now := clock()
				if d.Status == "sending" && now.Before(d.LeaseUntil) || now.Before(d.NextAttemptAt) || now.Before(st.ChannelCooldowns[d.Channel]) {
					continue
				}
				ev, ok := st.Events[d.EventID]
				allowed := false
				for _, r := range recipients {
					if visible(*st, ev, r, now) {
						allowed = true
						break
					}
				}
				// Keep available reports readable for seven days, but do not deliver
				// an old inventory snapshot after the next UTC day starts.
				staleReport := ev.Kind == "daily-report" && now.UTC().Truncate(24*time.Hour).After(ev.CreatedAt.UTC().Truncate(24*time.Hour))
				if !ok || !allowed || staleReport {
					d.Status = "cancelled"
					d.LastError = "recipient or validity is no longer eligible"
					st.Deliveries[k] = d
					progressed = true
					continue
				}
				if d.Channel != "in-app" {
					enabled := d.Channel == "email" && st.Settings.Email.Enabled && (d.Explicit || st.Settings.Email.Automatic) || d.Channel == "webhook" && st.Settings.Webhook.Enabled && (d.Explicit || st.Settings.Webhook.Automatic) || d.Channel == "discord" && st.Settings.Discord.Enabled && (d.Explicit || st.Settings.Discord.Automatic) || d.Channel == "telegram" && st.Settings.Telegram.Enabled && (d.Explicit || st.Settings.Telegram.Automatic)
					if !enabled || (d.Explicit && d.SettingsRevision != st.Settings.Revision) {
						d.Status = "cancelled"
						d.LastError = "channel settings or authorization changed; create a new explicit test"
						st.Deliveries[k] = d
						progressed = true
						continue
					}
				}
				if d.Attempts >= MaxAttempts {
					d.Status = "failed"
					d.LastError = "delivery attempts exhausted; receiver acceptance may be unknown"
					st.Deliveries[k] = d
					progressed = true
					continue
				}
				nonce := make([]byte, 16)
				if _, e := rand.Read(nonce); e != nil {
					return e
				}
				d.Attempts++
				d.Status = "sending"
				d.LeaseUntil = now.Add(time.Minute)
				d.LeaseToken = hex.EncodeToString(nonce)
				st.Deliveries[k] = d
				delivery = d
				event = ev
				config = st.Settings
				secrets = st.Secrets
				claimed = true
				break
			}
			return nil
		})
		if err != nil {
			return err
		}
		if !claimed {
			if progressed {
				continue
			}
			return nil
		}
		var sendErr error
		if delivery.Channel != "in-app" {
			sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			sendErr = s.transport.Send(sendCtx, delivery.Channel, event, config, secrets)
			cancel()
		}
		commitCtx, cancelCommit := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = s.update(Scope{Context: commitCtx, EventIDs: []string{delivery.EventID}}, func(st *State) error {
			k := deliveryKey(delivery.EventID, delivery.Channel)
			d, ok := st.Deliveries[k]
			if !ok || d.LeaseToken != delivery.LeaseToken {
				return nil
			}
			d.LeaseUntil = time.Time{}
			d.LeaseToken = ""
			if sendErr == nil {
				d.Status = "accepted"
				if d.Channel == "in-app" {
					d.Status = "available"
				}
				d.LastError = ""
			} else {
				// Adapter errors can contain credentials and destinations; persist only
				// bounded, actionable classification, never raw transport strings.
				d.LastError = "channel delivery failed; verify destination, credentials and TLS, then test again"
				d.Status = "retrying"
				now := clock()
				delay := time.Duration(1<<uint(d.Attempts-1)) * time.Minute
				var limit rateLimited
				if errors.As(sendErr, &limit) {
					delay = max(delay, limit.wait)
					until := now.Add(delay)
					if until.After(st.ChannelCooldowns[d.Channel]) {
						if st.ChannelCooldowns == nil {
							st.ChannelCooldowns = make(map[string]time.Time)
						}
						st.ChannelCooldowns[d.Channel] = until
					}
					d.LastError = "channel rate limited delivery; automatic retry is delayed"
				}
				d.NextAttemptAt = now.Add(delay)
				if d.Attempts >= MaxAttempts {
					d.Status = "failed"
				}
			}
			st.Deliveries[k] = d
			return nil
		})
		cancelCommit()
		if err != nil {
			return err
		}
	}
	return nil
}

func percentFloor(total int64, percent int) int64 {
	return total/100*int64(percent) + (total%100)*int64(percent)/100
}
func percentCeiling(total int64, percent int) int64 {
	return total/100*int64(percent) + ((total%100)*int64(percent)+99)/100
}
