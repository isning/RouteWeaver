package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// The caller supplies the exact revision it opened. This helper never reloads
// or repairs a rejected review on the caller's behalf.
func validateOpenedServer(t *testing.T, client *http.Client, url, revision string) (int, map[string]any, string) {
	t.Helper()
	r, _ := http.NewRequest("POST", url+"/validate", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	if revision != "" {
		r.Header.Set("If-Match", revision)
	}
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	out := map[string]any{}
	_ = json.Unmarshal(body, &out)
	return response.StatusCode, out, string(body)
}

func openServerDraft(t *testing.T, client *http.Client, url string) map[string]any {
	t.Helper()
	code, opened, raw := req(t, client, "GET", url, "", nil)
	if code != 200 || opened["revisionToken"] == "" || opened["revisionToken"] == nil {
		t.Fatalf("open server draft: %d %s", code, raw)
	}
	return opened
}

func requireServerValidation(t *testing.T, client *http.Client, url, openedRevision string) map[string]any {
	t.Helper()
	code, checked, raw := validateOpenedServer(t, client, url, openedRevision)
	if code != 200 {
		t.Fatalf("validate opened draft: %d %s", code, raw)
	}
	return checked
}
