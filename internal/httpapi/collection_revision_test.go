package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"

	"routeweaver/internal/domain"
)

func writeOpenedCollection(t *testing.T, owner sessionClient, method, url string, value any, matches ...string) (int, map[string]any, string) {
	t.Helper()
	code, out, body, err := requestOpenedCollection(owner, method, url, value, matches...)
	if err != nil {
		t.Fatal(err)
	}
	return code, out, body
}

// Concurrent callers return failures to their parent rather than calling
// testing.Fatal in a worker and leaving the result channel without an outcome.
func requestOpenedCollection(owner sessionClient, method, url string, value any, matches ...string) (int, map[string]any, string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return 0, nil, "", err
	}
	request, err := http.NewRequest(method, url, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", owner.csrf)
	for _, match := range matches {
		request.Header.Add("If-Match", match)
	}
	response, err := owner.c.Do(request)
	if err != nil {
		return 0, nil, "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return response.StatusCode, nil, string(body), err
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return response.StatusCode, nil, string(body), fmt.Errorf("collection response: %s: %w", body, err)
	}
	return response.StatusCode, out, string(body), nil
}

func collectionRevisionToken(t *testing.T, value map[string]any) string {
	t.Helper()
	token, ok := value["revisionToken"].(string)
	if !ok || token == "" {
		t.Fatalf("collection read has no opaque revision token: %v", value)
	}
	return token
}

func TestCollectionRevisionPreservesLegacyUnconditionalUpserts(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "collection-legacy-api")
	for _, method := range []string{"POST", "PUT"} {
		collection := domain.Collection{ID: "legacy-" + method, Name: "Created", Sources: []domain.CollectionSource{}, Steps: []domain.ProcessingStep{}}
		url := srv.URL + "/api/me/collections"
		if method == "PUT" {
			url += "/" + collection.ID
		}
		code, created, body := writeOpenedCollection(t, owner, method, url, collection)
		if code != 200 {
			t.Fatalf("legacy %s create: %d %s", method, code, body)
		}
		collection.Name = "Unconditional replacement"
		code, saved, body := writeOpenedCollection(t, owner, method, url, collection)
		if code != 200 || saved["name"] != collection.Name || collectionRevisionToken(t, saved) == collectionRevisionToken(t, created) {
			t.Fatalf("legacy %s replacement: %d %s", method, code, body)
		}
	}
}

func TestCollectionRevisionWorksForLegacyRecordsAcrossConcurrentStoreHandles(t *testing.T) {
	database := filepath.Join(t.TempDir(), "collections.db")
	s, first := makeServerAt(t, database)
	owner := inviteClient(t, s, first, "collection-durable-revision")
	collection := domain.Collection{ID: "collection", Name: "Legacy collection", OwnerID: owner.id, Sources: []domain.CollectionSource{}, Steps: []domain.ProcessingStep{}}
	// Fixture for a restored pre-token record: no stored revision field or schema
	// migration is needed. All edits and outcome assertions use the HTTP seam.
	if err := s.TenantPut(owner.id, "collections", collection.ID, collection); err != nil {
		t.Fatal(err)
	}
	_, second := makeServerAt(t, database)
	path := "/api/me/collections/" + collection.ID
	code, opened, body := req(t, owner.c, "GET", first.URL+path, "", nil)
	if code != 200 {
		t.Fatal(body)
	}
	token := collectionRevisionToken(t, opened)
	code, otherHandle, body := req(t, owner.c, "GET", second.URL+path, "", nil)
	if code != 200 || collectionRevisionToken(t, otherHandle) != token {
		t.Fatalf("store handles disagree on the opened recipe: %d %s", code, body)
	}
	type result struct {
		code  int
		value map[string]any
		body  string
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for i, base := range []string{first.URL, second.URL} {
		candidate := collection
		candidate.Name = []string{"Concurrent A", "Concurrent B"}[i]
		go func() {
			<-start
			code, value, body, err := requestOpenedCollection(owner, "PUT", base+path, candidate, token)
			results <- result{code, value, body, err}
		}()
	}
	close(start)
	accepted, rejected := 0, 0
	var acceptedViews []map[string]any
	for range 2 {
		outcome := <-results
		if outcome.err != nil {
			t.Fatalf("concurrent request: %v", outcome.err)
		}
		switch outcome.code {
		case 200:
			accepted++
			acceptedViews = append(acceptedViews, outcome.value)
		case 409:
			rejected++
			if outcome.value["code"] != "COLLECTION_DRAFT_CHANGED" {
				t.Fatalf("untyped concurrent rejection: %s", outcome.body)
			}
		default:
			t.Fatalf("concurrent update: %d %s", outcome.code, outcome.body)
		}
	}
	if accepted < 1 || accepted+rejected != 2 {
		t.Fatalf("expected atomic LWW or mid-flight CAS conflict across 2 writers, got %d accepted/%d rejected", accepted, rejected)
	}
	_, restarted := makeServerAt(t, database)
	code, current, body := req(t, owner.c, "GET", restarted.URL+path, "", nil)
	matchedWinner := false
	for _, w := range acceptedViews {
		if reflect.DeepEqual(current, w) {
			matchedWinner = true
			break
		}
	}
	if code != 200 || !matchedWinner {
		t.Fatalf("durable winner changed after restart: %d %s", code, body)
	}
}
