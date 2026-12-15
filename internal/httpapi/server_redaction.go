package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
)

// Summary objects are intentionally not writable drafts. Secrets are omitted,
// not replaced with plausible credentials; explicit reveal returns an editable
// record and the server always fingerprints the full persisted deployment.
func serverSummary(value any) any {
	raw, e := json.Marshal(value)
	if e != nil {
		return nil
	}
	var tree any
	if json.Unmarshal(raw, &tree) != nil {
		return nil
	}
	omitServerSecrets(tree)
	return tree
}
func omitServerSecrets(tree any) {
	switch value := tree.(type) {
	case map[string]any:
		matchValue := false
		if op, ok := value["op"].(string); ok {
			switch op {
			case "and", "or", "not", "domain", "domain-suffix", "domain-keyword", "domain-regex", "ip-cidr", "source-ip-cidr", "interface-address", "destination-port", "source-port", "ip-version", "network", "application-protocol", "geoip", "geosite", "resource":
				matchValue = true
			}
		}
		for key, child := range value {
			normalized := strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(key))
			switch normalized {
			case "token", "psk", "userkey", "username", "password", "passwd", "uuid", "privatekey", "secretkey", "secret", "cookie", "pin", "value", "clientkey", "clientkeypassword", "mcakey", "mcakeypassword", "presharedkey", "privatekeypem", "sshprivatekey", "sshprivatekeypassphrase", "privatekeypassphrase", "tlsechkeypem", "certificatepem", "shortid", "shortids", "statickey", "authkey", "authstr", "headerprotectionkey", "headers", "tcphttpresponseheaders", "tcphttprequestheadervalues", "tcphttpresponseheadervalues", "extraheaders", "naiveheaders", "apitoken", "origincakey", "accountkey", "mackey", "accesskeysecret", "securitytoken", "zonetoken":
				if normalized == "value" && matchValue {
					continue
				}
				delete(value, key)
			case "obfs":
				if _, ok := child.(string); ok {
					delete(value, key)
				} else {
					omitServerSecrets(child)
				}
			case "nativeoverride":
				if m, ok := child.(map[string]any); ok {
					delete(m, "content")
					m["redacted"] = true
				}
			default:
				if str, ok := child.(string); ok {
					switch normalized {
					case "url", "sourceurl", "testurl", "path", "tcphttppath", "servicename", "authority", "host":
						value[key] = redactURL(str)
					}
					continue
				}
				if normalized == "httphosts" {
					if list, ok := child.([]any); ok {
						for i, item := range list {
							if str, ok := item.(string); ok {
								list[i] = redactURL(str)
							}
						}
					}
				}
				if normalized == "controlwrap" {
					if wrap, ok := child.(map[string]any); ok {
						delete(wrap, "key")
					}
				}
				hadFields := false
				if m, ok := child.(map[string]any); ok && len(m) > 0 {
					hadFields = true
				}
				omitServerSecrets(child)
				if normalized == "tls" && hadFields {
					if m, ok := child.(map[string]any); ok && len(m) == 0 {
						delete(value, key)
					}
				}
			}
		}
	case []any:
		for _, child := range value {
			omitServerSecrets(child)
		}
	}
}
func (h *server) registerSecretInventoryRead(r chi.Router, kind string) {
	r.Get("/"+kind, func(w http.ResponseWriter, r *http.Request) {
		records, e := h.s.List(kind)
		if e != nil {
			storeError(w, e)
			return
		}
		views := []any{}
		for _, raw := range records {
			var identity struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &identity) != nil {
				fail(w, 500, "cannot read inventory")
				return
			}
			views = append(views, h.revisionView(kind, identity.ID, raw, false))
		}
		writeJSON(w, 200, views)
	})
	r.Get("/"+kind+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		var record json.RawMessage
		if e := h.s.Get(kind, chi.URLParam(r, "id"), &record); e != nil {
			storeError(w, e)
			return
		}
		writeJSON(w, 200, h.revisionView(kind, chi.URLParam(r, "id"), record, false))
	})
	r.Get("/"+kind+"/{id}/reveal", func(w http.ResponseWriter, r *http.Request) {
		var record json.RawMessage
		id := chi.URLParam(r, "id")
		if e := h.s.Get(kind, id, &record); e != nil {
			storeError(w, e)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if e := h.s.Audit(current(r).Account.ID, "inventory.secret-revealed", kind+"/"+id); e != nil {
			fail(w, 503, "required audit unavailable")
			return
		}
		writeJSON(w, 200, h.revisionView(kind, id, record, true))
	})
}
