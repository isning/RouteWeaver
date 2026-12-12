package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"routeweaver/internal/render"
)

func TestSubscriptionDeviceLimitCoversFeedVariantsAndCanBeManaged(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "device-limit-owner")
	profile := templateTestProfile("device-limit-profile", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	profile.Mode = render.NodesOnly
	if code, _, raw := req(t, owner.c, "POST", srv.URL+"/api/me/profiles", owner.csrf, profile); code != http.StatusOK {
		t.Fatalf("save profile: %d %s", code, raw)
	}
	code, created, raw := req(t, owner.c, "POST", srv.URL+"/api/me/outputs", owner.csrf, map[string]any{"id": "limited-feed", "name": "Limited feed", "profileId": profile.ID})
	if code != http.StatusCreated {
		t.Fatalf("publish feed: %d %s", code, raw)
	}
	feedURL := srv.URL + created["feedPath"].(string)
	if code, _, raw = req(t, owner.c, "PUT", srv.URL+"/api/me/outputs/limited-feed/device-limit", owner.csrf, map[string]int{"limit": 1}); code != http.StatusOK {
		t.Fatalf("set device limit: %d %s", code, raw)
	}
	if err := s.TenantPut(owner.id, "subscription-devices", "limited-feed", map[string]any{"devices": []any{map[string]any{
		"id": "legacy-device", "fingerprint": "", "firstSeen": time.Now().Add(-time.Hour), "lastSeen": time.Now().Add(-time.Minute), "model": "old registration",
	}}}); err != nil {
		t.Fatal(err)
	}
	readAccessRevision := func() string {
		t.Helper()
		code, _, raw := req(t, owner.c, "GET", srv.URL+"/api/me/outputs", "", nil)
		if code != http.StatusOK {
			t.Fatalf("list outputs: %d %s", code, raw)
		}
		var outputs []map[string]any
		if err := json.Unmarshal([]byte(raw), &outputs); err != nil {
			t.Fatalf("decode output list: %v", err)
		}
		for _, output := range outputs {
			if output["id"] == "limited-feed" {
				return output["accessRevision"].(string)
			}
		}
		t.Fatal("limited output missing")
		return ""
	}
	accessRevision := readAccessRevision()
	request := func(path, hwid, accept string) (*http.Response, string) {
		t.Helper()
		request, err := http.NewRequest(http.MethodGet, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if hwid != "" {
			request.Header.Set("X-HWID", hwid)
			request.Header.Set("X-Device-OS", "linux")
			request.Header.Set("X-Device-Model", "local test")
		}
		if accept != "" {
			request.Header.Set("Accept", accept)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return response, string(body)
	}

	head, err := http.NewRequest(http.MethodHead, feedURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	headResponse, err := http.DefaultClient.Do(head)
	if err != nil {
		t.Fatal(err)
	}
	headResponse.Body.Close()
	if headResponse.StatusCode != http.StatusOK {
		t.Fatalf("HEAD should not consume or require a device slot: %d", headResponse.StatusCode)
	}
	response, _ := request(feedURL, "", "")
	if response.StatusCode != http.StatusForbidden || response.Header.Get("X-Hwid-Not-Supported") != "true" {
		t.Fatalf("request without a device ID bypassed the limit: %d %#v", response.StatusCode, response.Header)
	}
	response, body := request(feedURL, "device-fixture-one", "")
	if response.StatusCode != http.StatusOK || response.Header.Get("X-Hwid-Active") != "true" || !strings.Contains(body, "192.0.2.9") {
		t.Fatalf("first device did not receive the feed: %d %s", response.StatusCode, body)
	}
	response, _ = request(feedURL, "device-fixture-one", "")
	if response.StatusCode != http.StatusOK || response.Header.Get("X-Hwid-Active") != "true" || response.Header.Get("X-Hwid-Limit") != "1" {
		t.Fatalf("repeat request did not report the active device limit: %d %#v", response.StatusCode, response.Header)
	}
	if next := readAccessRevision(); next != accessRevision {
		t.Fatalf("device heartbeat changed the subscription access revision: %s => %s", accessRevision, next)
	}
	response, _ = request(feedURL+"/links", "device-fixture-two", "")
	if response.StatusCode != http.StatusForbidden || response.Header.Get("X-Hwid-Max-Devices-Reached") != "true" {
		t.Fatalf("alternate format bypassed the limit: %d %#v", response.StatusCode, response.Header)
	}
	response, _ = request(feedURL+"/bundle", "device-fixture-two", "")
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("configuration bundle bypassed the limit: %d", response.StatusCode)
	}
	response, _ = request(feedURL, "", "text/html")
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("HTML negotiation bypassed the device gate: %d", response.StatusCode)
	}

	code, devices, raw := req(t, owner.c, "GET", srv.URL+"/api/me/outputs/limited-feed/devices", "", nil)
	list := devices["devices"].([]any)
	if code != http.StatusOK || len(list) != 1 {
		t.Fatalf("device listing mismatch: %d %s", code, raw)
	}
	device := list[0].(map[string]any)
	if device["model"] != "local test" || device["os"] != "linux" || device["fingerprint"] != nil || strings.Contains(raw, "device-fixture-one") {
		t.Fatalf("device metadata or privacy boundary mismatch: %s", raw)
	}
	other := inviteClient(t, s, srv, "device-limit-other")
	if code, _, _ = req(t, other.c, "GET", srv.URL+"/api/me/outputs/limited-feed/devices", "", nil); code != http.StatusNotFound {
		t.Fatalf("another account read device records: %d", code)
	}
	deviceID := device["id"].(string)
	if code, _, raw = req(t, owner.c, "DELETE", srv.URL+"/api/me/outputs/limited-feed/devices/"+deviceID, owner.csrf, nil); code != http.StatusOK {
		t.Fatalf("remove device: %d %s", code, raw)
	}
	response, _ = request(feedURL, "device-fixture-two", "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("freed device slot was not reusable: %d", response.StatusCode)
	}
}

func TestSubscriptionDeviceLimitSerializesConcurrentRegistration(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "device-race-owner")
	profile := templateTestProfile("device-race-profile", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	profile.Mode = render.NodesOnly
	if code, _, raw := req(t, owner.c, "POST", srv.URL+"/api/me/profiles", owner.csrf, profile); code != http.StatusOK {
		t.Fatalf("save profile: %d %s", code, raw)
	}
	code, created, raw := req(t, owner.c, "POST", srv.URL+"/api/me/outputs", owner.csrf, map[string]any{"id": "raced-feed", "name": "Raced feed", "profileId": profile.ID})
	if code != http.StatusCreated {
		t.Fatalf("publish feed: %d %s", code, raw)
	}
	feedURL := srv.URL + created["feedPath"].(string)
	if code, _, raw = req(t, owner.c, "PUT", srv.URL+"/api/me/outputs/raced-feed/device-limit", owner.csrf, map[string]int{"limit": 1}); code != http.StatusOK {
		t.Fatalf("set device limit: %d %s", code, raw)
	}
	statuses := make(chan int, 2)
	var wait sync.WaitGroup
	for _, id := range []string{"race-device-a", "race-device-b"} {
		wait.Add(1)
		go func(id string) {
			defer wait.Done()
			request, err := http.NewRequest(http.MethodGet, feedURL, nil)
			if err != nil {
				statuses <- 0
				return
			}
			request.Header.Set("X-HWID", id)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				statuses <- 0
				return
			}
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
			statuses <- response.StatusCode
		}(id)
	}
	wait.Wait()
	close(statuses)
	successes, rejected := 0, 0
	for status := range statuses {
		if status == http.StatusOK {
			successes++
		} else if status == http.StatusForbidden {
			rejected++
		}
	}
	if successes != 1 || rejected != 1 {
		t.Fatalf("concurrent requests exceeded the limit: success=%d rejected=%d", successes, rejected)
	}
	code, devices, raw := req(t, owner.c, "GET", srv.URL+"/api/me/outputs/raced-feed/devices", "", nil)
	if code != http.StatusOK || len(devices["devices"].([]any)) != 1 {
		t.Fatalf("concurrent registration persisted too many devices: %d %s", code, raw)
	}
}

func TestOutputDeviceEmptyListSerializesAsEmptyArray(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "empty-devices-owner")
	profile := templateTestProfile("empty-devices-profile", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	profile.Mode = render.NodesOnly
	if code, _, raw := req(t, owner.c, "POST", srv.URL+"/api/me/profiles", owner.csrf, profile); code != http.StatusOK {
		t.Fatalf("save profile: %d %s", code, raw)
	}
	if code, _, raw := req(t, owner.c, "POST", srv.URL+"/api/me/outputs", owner.csrf, map[string]any{
		"id": "empty-devices-feed", "name": "Empty devices", "profileId": profile.ID,
	}); code != http.StatusCreated {
		t.Fatalf("publish feed: %d %s", code, raw)
	}
	code, _, raw := req(t, owner.c, "GET", srv.URL+"/api/me/outputs/empty-devices-feed/devices", "", nil)
	if code != http.StatusOK || !strings.Contains(raw, `"devices":[]`) {
		t.Fatalf("empty devices did not serialize as []: HTTP %d %s", code, raw)
	}
	code, _, raw = req(t, owner.c, "DELETE", srv.URL+"/api/me/outputs/empty-devices-feed/devices", owner.csrf, nil)
	if code != http.StatusOK || !strings.Contains(raw, `"devices":[]`) {
		t.Fatalf("clear empty devices did not serialize as []: HTTP %d %s", code, raw)
	}
}
