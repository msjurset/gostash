package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func resetHandoffStateForTest() {
	handoffMu.Lock()
	handoffByToken = make(map[string]*HandoffEntry)
	handoffByID = make(map[string]*HandoffEntry)
	handoffOrder = nil
	handoffDevices = make(map[string]*handoffDeviceRecord)
	handoffSubscribers = make(map[*handoffSubscriber]struct{})
	handoffMu.Unlock()

	haCacheMu.Lock()
	haCachedTargets = nil
	haCachedAt = time.Time{}
	haCacheMu.Unlock()
}

func TestHandoffTargetsAndDeviceRouting(t *testing.T) {
	resetHandoffStateForTest()
	origDiscover := haDiscoverFunc
	origNotify := haNotifySendFunc
	t.Cleanup(func() {
		haDiscoverFunc = origDiscover
		haNotifySendFunc = origNotify
		resetHandoffStateForTest()
	})

	haDiscoverFunc = func(ctx context.Context) []HandoffTarget {
		return []HandoffTarget{
			{
				ID:           "notify.mobile_app_pixel_8_pro",
				Name:         "Pixel 8 Pro",
				Kind:         "phone",
				Source:       "ha",
				NotifyTarget: "notify.mobile_app_pixel_8_pro",
				Online:       true,
			},
		}
	}

	var pushedTargets [][]string
	haNotifySendFunc = func(ctx context.Context, entry *HandoffEntry, targets []string) (string, error) {
		pushedTargets = append(pushedTargets, append([]string(nil), targets...))
		if len(targets) == 0 {
			return "", nil
		}
		return "notify." + targets[0], nil
	}

	srv := &Server{Token: "test-token"}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Before tablet checks in, GET /api/v1/handoff/targets includes builtin "tablet", HA phone, and "all".
	resp, err := http.Get(ts.URL + "/api/v1/handoff/targets")
	if err != nil {
		t.Fatalf("GET targets: %v", err)
	}
	var targetsResp struct {
		Targets []HandoffTarget `json:"targets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targetsResp); err != nil {
		t.Fatalf("decode targets: %v", err)
	}
	resp.Body.Close()

	var hasBuiltinTablet, hasPhone, hasAll bool
	for _, tgt := range targetsResp.Targets {
		switch tgt.ID {
		case "tablet":
			hasBuiltinTablet = true
		case "notify.mobile_app_pixel_8_pro":
			hasPhone = true
		case "all":
			hasAll = true
		}
	}
	if !hasBuiltinTablet || !hasPhone || !hasAll {
		t.Fatalf("expected builtin tablet, phone, and all targets; got %+v", targetsResp.Targets)
	}

	// 2. Tablet checks in via GET /api/v1/handoff/pending -> registers as a Stash tablet device.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/handoff/pending?device_id=pixel_tablet_1&device_name=Pixel+Tablet&device_kind=tablet", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("tablet check-in: %v", err)
	}
	resp.Body.Close()

	// 3. Send a recipe targeted to "tablet" with auto_cook=true.
	body := `{"item_type":"recipe","item_id":"rec-123","title":"Pasta Carbonara","notify_target":"tablet","auto_cook":true}`
	resp, err = http.Post(ts.URL+"/api/v1/handoff", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST handoff: %v", err)
	}
	var created HandoffEntry
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	resp.Body.Close()

	if !created.AutoCook {
		t.Fatalf("expected auto_cook=true")
	}
	if !strings.Contains(created.DeepLink, "cook=1") {
		t.Fatalf("expected deep_link to contain cook=1, got %q", created.DeepLink)
	}
	if len(pushedTargets) != 0 {
		t.Fatalf("expected NO HA push to Pixel 8 Pro when targeting tablet without HA tablet service, got %+v", pushedTargets)
	}

	// 4. Phone polling pending must NOT steal the tablet-targeted recipe.
	phoneReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/handoff/pending?device_id=pixel_8_pro&device_name=Pixel+8+Pro&device_kind=phone", nil)
	phoneReq.Header.Set("Authorization", "Bearer test-token")
	resp, err = http.DefaultClient.Do(phoneReq)
	if err != nil {
		t.Fatalf("phone pending: %v", err)
	}
	var phonePending struct {
		Pending *HandoffEntry `json:"pending"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&phonePending)
	resp.Body.Close()
	if phonePending.Pending != nil {
		t.Fatalf("expected phone to see nil pending for tablet-targeted recipe, got %+v", phonePending.Pending)
	}

	// 5. Tablet polling pending MUST receive the recipe with auto_cook=true.
	tabReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/handoff/pending?device_id=pixel_tablet_1&device_name=Pixel+Tablet&device_kind=tablet", nil)
	tabReq.Header.Set("Authorization", "Bearer test-token")
	resp, err = http.DefaultClient.Do(tabReq)
	if err != nil {
		t.Fatalf("tablet pending: %v", err)
	}
	var tabPending struct {
		Pending *HandoffEntry `json:"pending"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&tabPending)
	resp.Body.Close()
	if tabPending.Pending == nil || tabPending.Pending.ItemID != "rec-123" || !tabPending.Pending.AutoCook {
		t.Fatalf("expected tablet to receive rec-123 with auto_cook=true, got %+v", tabPending.Pending)
	}
}

func TestHandoffLiveSSEDelivery(t *testing.T) {
	resetHandoffStateForTest()
	origDiscover := haDiscoverFunc
	origNotify := haNotifySendFunc
	t.Cleanup(func() {
		haDiscoverFunc = origDiscover
		haNotifySendFunc = origNotify
		resetHandoffStateForTest()
	})

	haDiscoverFunc = func(ctx context.Context) []HandoffTarget { return nil }
	haNotifySendFunc = func(ctx context.Context, entry *HandoffEntry, targets []string) (string, error) {
		return "", nil
	}

	srv := &Server{Token: "test-token"}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/handoff/stream?device_id=pixel_tablet_1&device_name=Pixel+Tablet&device_kind=tablet", nil)
	sseReq.Header.Set("Authorization", "Bearer test-token")
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("SSE connect: %v", err)
	}
	defer sseResp.Body.Close()

	reader := bufio.NewReader(sseResp.Body)
	// Read initial ": connected" comment line
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("expected ': connected', got %q (err=%v)", line, err)
	}
	_, _ = reader.ReadString('\n')

	// Post a recipe to the tablet
	payload := map[string]any{
		"item_type":        "recipe",
		"item_id":          "rec-live-1",
		"title":            "Sourdough Focaccia",
		"target_kind":      "tablet",
		"auto_cook":        true,
		"push_notification": false,
	}
	buf, _ := json.Marshal(payload)
	postResp, err := http.Post(ts.URL+"/api/v1/handoff", "application/json", bytes.NewReader(buf))
	if err != nil {
		t.Fatalf("POST handoff: %v", err)
	}
	var created HandoffEntry
	_ = json.NewDecoder(postResp.Body).Decode(&created)
	postResp.Body.Close()

	if !created.LiveDelivered {
		t.Fatalf("expected live_delivered=true when tablet SSE subscriber is connected")
	}

	// Read SSE event
	evLine, err := reader.ReadString('\n')
	if err != nil || strings.TrimSpace(evLine) != "event: handoff" {
		t.Fatalf("expected 'event: handoff', got %q (err=%v)", evLine, err)
	}
	dataLine, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(dataLine, "data: ") {
		t.Fatalf("expected 'data: ...', got %q (err=%v)", dataLine, err)
	}
	var streamed HandoffEntry
	if err := json.Unmarshal([]byte(strings.TrimPrefix(dataLine, "data: ")), &streamed); err != nil {
		t.Fatalf("unmarshal streamed entry: %v", err)
	}
	if streamed.ItemID != "rec-live-1" || !streamed.AutoCook {
		t.Fatalf("unexpected streamed entry: %+v", streamed)
	}
}
