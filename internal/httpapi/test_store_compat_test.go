package httpapi_test

import (
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
)

func putTestEntitlement(s *store.Store, ent service.Entitlement) error {
	return s.Put("entitlements", ent.UserID, ent)
}

func recordTestUsage(s *store.Store, userID, batchID string, bytes int64) error {
	var user domain.User
	if err := s.Get("users", userID, &user); err != nil {
		return err
	}
	user.UsedBytes += bytes
	return s.CompareAndPutRecords(nil, []store.RecordWrite{
		{Kind: "usage", ID: userID + ":" + batchID, Value: bytes},
		{Kind: "users", ID: userID, Value: user},
	})
}
