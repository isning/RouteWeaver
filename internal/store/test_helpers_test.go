package store_test

import (
	"context"
	"routeweaver/internal/domain"
	"routeweaver/internal/notifications"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"time"
)

func putEntitlementTest(s *store.Store, v service.Entitlement) error {
	now := time.Now().UTC()
	preview, err := s.PreviewPolicyChange(service.PolicyChange{Entitlement: &v}, now)
	if err != nil {
		return err
	}
	_, err = s.ApplyPolicyChange(service.PolicyChange{Entitlement: &v}, preview.Revision, now)
	return err
}

func notificationInputsTest(s *store.Store, now time.Time) ([]notifications.Recipient, []notifications.UserSnapshot, error) {
	recipients := []notifications.Recipient{}
	users := []notifications.UserSnapshot{}
	after := ""
	for {
		page, err := s.NotificationInputPage(context.Background(), after, store.NotificationPageSize, now)
		if err != nil {
			return nil, nil, err
		}
		recipients = append(recipients, page.Recipients...)
		users = append(users, page.Users...)
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	return recipients, users, nil
}

func seedUsageTest(s *store.Store, userID, batchID string, n int64) error {
	var u domain.User
	if err := s.Get("users", userID, &u); err != nil {
		return err
	}
	u.UsedBytes += n
	if err := s.Put("users", userID, u); err != nil {
		return err
	}
	return s.Put("usage", userID+":"+batchID, map[string]any{"userId": userID, "batchId": batchID, "bytes": n})
}
