package notifications_test

import (
	"context"
	"errors"
	"routeweaver/internal/notifications"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBoundedWorkerSlowEmailDoesNotStarveInboxOrWebhook(t *testing.T) {
	db := repo(t)
	var callsMu sync.Mutex
	calls := map[string]int{}
	emailStarted := make(chan struct{})
	n := notifications.New(db, clockDelivery(func(ctx context.Context, channel string, event notifications.Event, settings notifications.Settings, secrets notifications.Secrets) error {
		callsMu.Lock()
		calls[channel]++
		callsMu.Unlock()
		if channel == "email" {
			close(emailStarted)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}))
	settings, err := n.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Email = notifications.EmailSettings{Enabled: true, Host: "smtp.example.com", Port: 587, TLSMode: "starttls", From: "operator@example.com", To: []string{"operator@example.com"}}
	settings.Webhook = notifications.WebhookSettings{Enabled: true, URL: "https://notify.example.com/events"}
	secret := "synthetic-webhook-signing-secret-long-enough"
	if _, err = n.SaveSettings(notifications.SettingsInput{Settings: settings.Settings, WebhookSecret: &secret}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	admin := notifications.Recipient{ID: "operator", Role: "admin", Enabled: true}
	if err = db.UpdateNotifications(func(st *notifications.State) error {
		for id, channel := range map[string]string{"000-email": "email", "100-inbox": "in-app", "200-webhook": "webhook"} {
			st.Events[id] = notifications.Event{EventID: id, RecipientID: admin.ID, Title: "Synthetic worker fairness", CreatedAt: now}
			st.Deliveries[id+"/"+channel] = notifications.Delivery{EventID: id, Channel: channel, Status: "queued", CreatedAt: now, NextAttemptAt: now, SettingsRevision: st.Settings.Revision, Explicit: true}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	done := make(chan error, 1)
	go func() { done <- n.DispatchBounded(context.Background(), []notifications.Recipient{admin}, now, 1000) }()
	select {
	case <-emailStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("email fixture did not enter transport")
	}
	visible, e := n.Inbox(admin, time.Now().UTC())
	if e != nil || len(visible) != 1 {
		t.Fatalf("blocked email held back already available inbox: %+v %v", visible, e)
	}
	err = <-done
	t.Logf("bounded mixed-channel fixture duration=%s", time.Since(started))
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow email did not report its interrupted attempt: %v", err)
	}
	inbox, e := n.Inbox(admin, time.Now().UTC())
	if e != nil || len(inbox) != 1 {
		t.Fatalf("slow email starved personal inbox: %+v %v", inbox, e)
	}
	state, e := db.ReadNotifications()
	if e != nil {
		t.Fatal(e)
	}
	if state.Deliveries["200-webhook/webhook"].Status != "accepted" || calls["webhook"] != 1 {
		t.Fatalf("slow email starved independent webhook: %+v calls=%+v", state.Deliveries, calls)
	}
	emailDelivery := state.Deliveries["000-email/email"]
	if emailDelivery.Status != "retrying" || emailDelivery.Attempts != 1 || emailDelivery.LeaseToken != "" || !emailDelivery.LeaseUntil.IsZero() {
		t.Fatalf("timed-out email did not persist retry status and clear lease: %+v", emailDelivery)
	}
	if err = n.DispatchBounded(context.Background(), []notifications.Recipient{admin}, time.Now().UTC(), 1000); err != nil {
		t.Fatal(err)
	}
	if calls["email"] != 1 || calls["webhook"] != 1 {
		t.Fatalf("partial progress or unexpired lease replayed: %+v", calls)
	}
}

func TestBotProviderNotificationsUseDurableWorkerQueue(t *testing.T) {
	for _, channel := range []string{"discord", "telegram"} {
		t.Run(channel, func(t *testing.T) {
			testBotProviderNotifications(t, channel)
		})
	}
}

func testBotProviderNotifications(t *testing.T, channel string) {
	t.Helper()
	db := repo(t)
	endpoint := "https://discord.com/api/webhooks/123/fixture-only"
	token := "123:fixture-only"
	configure := func(settings notifications.Settings, automatic bool) notifications.SettingsInput {
		input := notifications.SettingsInput{Settings: settings}
		if channel == "discord" {
			input.DiscordOverride = &notifications.DiscordSettings{Enabled: true, Automatic: automatic}
			input.DiscordWebhookURL = &endpoint
		} else {
			input.TelegramOverride = &notifications.TelegramSettings{Enabled: true, Automatic: automatic, ChatID: "-100123"}
			input.TelegramBotToken = &token
		}
		return input
	}
	var kinds []string
	worker := notifications.New(db, clockDelivery(func(_ context.Context, actualChannel string, event notifications.Event, settings notifications.Settings, secrets notifications.Secrets) error {
		configured := settings.Discord.Automatic && secrets.DiscordWebhookURL == endpoint
		if channel == "telegram" {
			configured = settings.Telegram.Automatic && settings.Telegram.ChatID == "-100123" && secrets.TelegramBotToken == token
		}
		if actualChannel != channel || !event.AdminOnly || !configured {
			t.Fatal("worker received incorrect channel configuration or audience")
		}
		kinds = append(kinds, event.Kind)
		return nil
	}))
	producer := notifications.New(db, nil)
	settings, err := producer.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.InApp = false
	settings.ExpiryHours = []int{24}
	if _, err := producer.SaveSettings(configure(settings.Settings, true)); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	expires := now.Add(time.Hour)
	provider := notifications.ProviderSnapshot{
		ID: "provider", CycleID: "cycle", TotalBytes: 1000, RemainingBytes: 90,
		ObservedAt: now, ExpiresAt: &expires, Source: "provider_statement",
	}
	for range 2 {
		if err := producer.EvaluateProvider(provider, now); err != nil {
			t.Fatal(err)
		}
	}
	admin := notifications.Recipient{ID: "operator", Role: "admin", Enabled: true}
	if err := worker.DispatchBounded(context.Background(), []notifications.Recipient{admin}, now, 1000); err != nil {
		t.Fatal(err)
	}
	outbox, err := producer.Outbox()
	if err != nil || len(outbox) != 2 {
		t.Fatalf("expected exactly two outbox records: %d, %v", len(outbox), err)
	}
	for _, item := range outbox {
		if item.Status != "accepted" || item.Channel != channel || item.Attempts != 1 {
			t.Fatalf("unexpected bot delivery status: %+v", item)
		}
	}
	if !slices.Contains(kinds, "provider-quota") || !slices.Contains(kinds, "provider-expiry") {
		t.Fatalf("missing provider events: %v", kinds)
	}
	provider.CycleID = "next-cycle"
	if err := producer.EvaluateProvider(provider, now); err != nil {
		t.Fatal(err)
	}
	settings, err = producer.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := producer.SaveSettings(configure(settings.Settings, false)); err != nil {
		t.Fatal(err)
	}
	if err := worker.DispatchBounded(context.Background(), []notifications.Recipient{admin}, now, 1000); err != nil {
		t.Fatal(err)
	}
	outbox, err = producer.Outbox()
	if err != nil || len(outbox) != 3 || len(kinds) != 2 ||
		!slices.ContainsFunc(outbox, func(item notifications.OutboxItem) bool {
			return item.Channel == channel && item.Status == "cancelled" && item.Attempts == 0
		}) {
		t.Fatalf("queued reminder was not cancelled after authorization changed: %d records, %d sends, %v", len(outbox), len(kinds), err)
	}
}

func TestDispatchBoundedRejectsInsufficientRoundBudget(t *testing.T) {
	db := repo(t)
	n := notifications.New(db, nil)
	admin := notifications.Recipient{ID: "operator", Role: "admin", Enabled: true}
	for _, rounds := range []int{0, 3, 4, 1001} {
		err := n.DispatchBounded(context.Background(), []notifications.Recipient{admin}, time.Now().UTC(), rounds)
		if err == nil || !strings.Contains(err.Error(), "5-1000") {
			t.Fatalf("rounds=%d: expected 5-1000 error, got %v", rounds, err)
		}
	}
	if err := n.DispatchBounded(context.Background(), []notifications.Recipient{admin}, time.Now().UTC(), 5); err != nil {
		t.Fatalf("rounds=5 rejected: %v", err)
	}
}
