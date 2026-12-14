package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"routeweaver/internal/domain"
)

var errFleetCreationConflict = errors.New("batch ID already exists; retrieve it before deciding how to continue")

func (h *server) fleetCreationID(_ *http.Request, raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		return "", nil
	}
	var id string
	if json.Unmarshal(trimmed, &id) != nil || !domain.ValidID(id) {
		return "", badRequestError(errors.New("valid batch id required"))
	}
	return id, h.fleetCreationAvailable(id)
}

func (h *server) fleetCreationAvailable(id string) error {
	exists, err := h.s.RecordExists("fleet-batches", id)
	if err != nil {
		return err
	}
	if exists {
		return errFleetCreationConflict
	}
	return nil
}

func fleetCreationError(w http.ResponseWriter, err error) {
	if errors.Is(err, errFleetCreationConflict) {
		writeJSON(w, http.StatusPreconditionFailed, map[string]string{
			"code":   "FLEET_CREATION_CONFLICT",
			"detail": errFleetCreationConflict.Error(),
		})
		return
	}
	storeError(w, err)
}
