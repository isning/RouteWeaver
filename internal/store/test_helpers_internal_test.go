package store

import (
	"context"
	"routeweaver/internal/notifications"
	"routeweaver/internal/service"
	"time"
)

func putEntitlementTest(s *Store, v service.Entitlement) error {
	now := time.Now().UTC()
	preview, err := s.PreviewPolicyChange(service.PolicyChange{Entitlement: &v}, now)
	if err != nil {
		return err
	}
	_, err = s.ApplyPolicyChange(service.PolicyChange{Entitlement: &v}, preview.Revision, now)
	return err
}

func notificationInputsTest(s *Store, now time.Time) ([]notifications.Recipient, []notifications.UserSnapshot, error) {
	recipients := []notifications.Recipient{}
	users := []notifications.UserSnapshot{}
	after := ""
	for {
		page, err := s.NotificationInputPage(context.Background(), after, NotificationPageSize, now)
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
