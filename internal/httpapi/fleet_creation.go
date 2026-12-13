package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"routeweaver/internal/domain"
)

func (h *server) fleetCreationID(_ *http.Request, raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		return "", nil
	}
	var id string
	if json.Unmarshal(trimmed, &id) != nil || !domain.ValidID(id) {
		return "", badRequestError(errors.New("valid batch id required"))
	}
	return id, nil
}

func (h *server) fleetCreationAvailable(_ string) error {
	return nil
}

func fleetCreationError(w http.ResponseWriter, err error) {
	storeError(w, err)
}
