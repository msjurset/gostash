package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	handoffTTL             = 30 * time.Minute
	haTargetsCacheTTL      = 60 * time.Second
	stashDeviceOnlineGrace = 5 * time.Minute
)

// HandoffRequest is the payload accepted by POST /api/v1/handoff.
type HandoffRequest struct {
	ItemType         string            `json:"item_type"`
	ItemID           string            `json:"item_id"`
	Title            string            `json:"title,omitempty"`
	Subtitle         string            `json:"subtitle,omitempty"`
	Summary          string            `json:"summary,omitempty"`
	Body             string            `json:"body,omitempty"`
	URL              string            `json:"url,omitempty"`
	WebURL           string            `json:"web_url,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
	PushNotification *bool             `json:"push_notification,omitempty"`
	Push             *bool             `json:"push,omitempty"`
	NotifyTarget     string            `json:"notify_target,omitempty"`
	TargetKind       string            `json:"target_kind,omitempty"`
	TargetDeviceID   string            `json:"target_device_id,omitempty"`
	AutoCook         bool              `json:"auto_cook,omitempty"`
}

// HandoffEntry represents an active handoff item stored in memory.
type HandoffEntry struct {
	HandoffID          string            `json:"handoff_id"`
	Token              string            `json:"token"`
	App                string            `json:"app"`
	ItemType           string            `json:"item_type"`
	ItemID             string            `json:"item_id"`
	Title              string            `json:"title"`
	Subtitle           string            `json:"subtitle,omitempty"`
	Summary            string            `json:"summary,omitempty"`
	Body               string            `json:"body,omitempty"`
	WebURL             string            `json:"web_url,omitempty"`
	MimeType           string            `json:"mime_type,omitempty"`
	HasBlob            bool              `json:"has_blob"`
	Tags               []string          `json:"tags,omitempty"`
	Collections        []string          `json:"collections,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	AutoCook           bool              `json:"auto_cook,omitempty"`
	TargetKind         string            `json:"target_kind,omitempty"`
	TargetDeviceID     string            `json:"target_device_id,omitempty"`
	TargetName         string            `json:"target_name,omitempty"`
	DeepLink           string            `json:"deep_link"`
	LanReaderURL       string            `json:"lan_reader_url,omitempty"`
	TailscaleReaderURL string            `json:"tailscale_reader_url,omitempty"`
	PreferredReaderURL string            `json:"preferred_reader_url"`
	PushSent           bool              `json:"push_sent"`
	PushTarget         string            `json:"push_target,omitempty"`
	PushError          string            `json:"push_error,omitempty"`
	LiveDelivered      bool              `json:"live_delivered,omitempty"`
	Acknowledged       bool              `json:"acknowledged"`
	CreatedAt          time.Time         `json:"created_at"`
	ExpiresAt          time.Time         `json:"expires_at"`

	ackedDevices map[string]bool
}

// HandoffTarget describes a device or delivery channel that can receive a handoff.
type HandoffTarget struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`   // "tablet", "phone", "watch", "all"
	Source       string    `json:"source"` // "ha", "stash", "ha+stash", "builtin"
	NotifyTarget string    `json:"notify_target,omitempty"`
	DeviceID     string    `json:"device_id,omitempty"`
	LastSeen     time.Time `json:"last_seen,omitempty"`
	Online       bool      `json:"online"`
}

type handoffDeviceRecord struct {
	DeviceID   string
	DeviceName string
	DeviceKind string
	LastSeen   time.Time
}

type handoffSubscriber struct {
	deviceID   string
	deviceName string
	deviceKind string
	ch         chan *HandoffEntry
}

var (
	handoffMu          sync.RWMutex
	handoffByToken     = make(map[string]*HandoffEntry)
	handoffByID        = make(map[string]*HandoffEntry)
	handoffOrder       []string
	handoffDevices     = make(map[string]*handoffDeviceRecord)
	handoffSubscribers = make(map[*handoffSubscriber]struct{})

	haCacheMu        sync.Mutex
	haCachedTargets  []HandoffTarget
	haCachedAt       time.Time
	haDiscoverFunc   = discoverHANotifyTargetsHTTP // swappable in tests
	haNotifySendFunc = sendHomeAssistantHandoff    // swappable in tests
)

func generateRandomHex(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func pruneExpiredHandoffsLocked(now time.Time) {
	var kept []string
	for _, tok := range handoffOrder {
		entry, ok := handoffByToken[tok]
		if !ok || now.After(entry.ExpiresAt) {
			if ok {
				delete(handoffByID, entry.HandoffID)
				delete(handoffByToken, tok)
			}
			continue
		}
		kept = append(kept, tok)
	}
	if len(kept) > 50 {
		for _, tok := range kept[:len(kept)-50] {
			if e, ok := handoffByToken[tok]; ok {
				delete(handoffByID, e.HandoffID)
			}
			delete(handoffByToken, tok)
		}
		kept = kept[len(kept)-50:]
	}
	handoffOrder = kept
}

func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) isAuthorizedOrLoopback(r *http.Request) bool {
	got := extractBearer(r.Header.Get("Authorization"))
	if got != "" && s.Token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1 {
		return true
	}
	return isLoopbackRequest(r)
}

func resolveServerPort(r *http.Request, defaultPort int) int {
	if _, portStr, err := net.SplitHostPort(r.Host); err == nil {
		if p, err := strconv.Atoi(portStr); err == nil && p > 0 {
			return p
		}
	}
	return defaultPort
}

func normalizeDeviceSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(s, "notify.")
	s = strings.TrimPrefix(s, "mobile_app_")
	var b strings.Builder
	lastUnderscore := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

func inferDeviceKind(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "tablet"),
		strings.Contains(lower, "ipad"),
		strings.Contains(lower, "galaxy_tab"),
		strings.Contains(lower, "tab_"):
		return "tablet"
	case strings.Contains(lower, "watch"):
		return "watch"
	default:
		return "phone"
	}
}

func prettyServiceName(raw string) string {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "notify.")
	s = strings.TrimPrefix(s, "mobile_app_")
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

func registerHandoffDeviceLocked(deviceID, deviceName, deviceKind string, now time.Time) {
	deviceID = strings.TrimSpace(deviceID)
	deviceName = strings.TrimSpace(deviceName)
	deviceKind = strings.ToLower(strings.TrimSpace(deviceKind))
	if deviceID == "" {
		return
	}
	if deviceName == "" {
		deviceName = prettyServiceName(deviceID)
	}
	if deviceKind != "tablet" && deviceKind != "phone" && deviceKind != "watch" {
		deviceKind = inferDeviceKind(deviceName + " " + deviceID)
	}
	handoffDevices[deviceID] = &handoffDeviceRecord{
		DeviceID:   deviceID,
		DeviceName: deviceName,
		DeviceKind: deviceKind,
		LastSeen:   now,
	}
}

func entryMatchesDevice(entry *HandoffEntry, deviceID, deviceKind string) bool {
	if entry == nil {
		return false
	}
	deviceID = strings.TrimSpace(deviceID)
	deviceKind = strings.ToLower(strings.TrimSpace(deviceKind))

	if entry.TargetDeviceID != "" {
		return deviceID != "" && strings.EqualFold(entry.TargetDeviceID, deviceID)
	}
	if entry.TargetKind != "" && entry.TargetKind != "all" {
		switch entry.TargetKind {
		case "tablet":
			return deviceKind == "tablet"
		case "watch":
			return deviceKind == "watch"
		case "phone":
			return deviceKind == "" || deviceKind == "phone"
		default:
			return deviceKind == entry.TargetKind
		}
	}
	return true
}

func isEntryAckedForDevice(entry *HandoffEntry, deviceID string) bool {
	if entry.TargetKind == "all" && deviceID != "" {
		return entry.ackedDevices != nil && entry.ackedDevices[deviceID]
	}
	return entry.Acknowledged
}

func broadcastHandoffLocked(entry *HandoffEntry) (int, []string) {
	var delivered int
	var names []string
	seen := make(map[string]bool)
	for sub := range handoffSubscribers {
		if !entryMatchesDevice(entry, sub.deviceID, sub.deviceKind) {
			continue
		}
		select {
		case sub.ch <- entry:
			delivered++
			name := sub.deviceName
			if name == "" {
				name = sub.deviceID
			}
			if name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		default:
			// Subscriber buffer full; it will pick up via pending on next resume.
		}
	}
	return delivered, names
}

func discoverHANotifyTargets(ctx context.Context) []HandoffTarget {
	haCacheMu.Lock()
	if !haCachedAt.IsZero() && time.Since(haCachedAt) < haTargetsCacheTTL {
		out := append([]HandoffTarget(nil), haCachedTargets...)
		haCacheMu.Unlock()
		return out
	}
	haCacheMu.Unlock()

	targets := haDiscoverFunc(ctx)

	if len(targets) > 0 {
		haCacheMu.Lock()
		haCachedTargets = append([]HandoffTarget(nil), targets...)
		haCachedAt = time.Now()
		haCacheMu.Unlock()
	}
	return targets
}

func discoverHANotifyTargetsHTTP(ctx context.Context) []HandoffTarget {
	baseURL, haToken := resolveHomeAssistantCredentials()
	if baseURL == "" || haToken == "" {
		log.Printf("[handoff] HA discovery skipped: missing credentials (url=%q)", baseURL)
		return nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+"/api/services", nil)
	if err != nil {
		log.Printf("[handoff] HA discovery request build failed: %v", err)
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+haToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("[handoff] HA discovery HTTP error (%s): %v", baseURL, err)
		return fallbackHATargets()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		log.Printf("[handoff] HA discovery HTTP %d from %s", resp.StatusCode, baseURL)
		return fallbackHATargets()
	}

	var domains []struct {
		Domain   string                     `json:"domain"`
		Services map[string]json.RawMessage `json:"services"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&domains); err != nil {
		log.Printf("[handoff] HA discovery decode error: %v", err)
		return nil
	}

	var targets []HandoffTarget
	for _, d := range domains {
		if d.Domain != "notify" {
			continue
		}
		for svcName := range d.Services {
			if !strings.HasPrefix(svcName, "mobile_app_") {
				continue
			}
			targets = append(targets, HandoffTarget{
				ID:           "notify." + svcName,
				Name:         prettyServiceName(svcName),
				Kind:         inferDeviceKind(svcName),
				Source:       "ha",
				NotifyTarget: "notify." + svcName,
				Online:       true,
			})
		}
	}
	return targets
}

func fallbackHATargets() []HandoffTarget {
	if svc := strings.TrimSpace(os.Getenv("HA_HANDOFF_NOTIFY_SERVICE")); svc != "" {
		svc = strings.TrimPrefix(svc, "notify.")
		return []HandoffTarget{
			{
				ID:           "notify." + svc,
				Name:         prettyServiceName(svc),
				Kind:         inferDeviceKind(svc),
				Source:       "ha",
				NotifyTarget: "notify." + svc,
				Online:       true,
			},
		}
	}
	return []HandoffTarget{
		{
			ID:           "notify.mobile_app_pixel_8_pro",
			Name:         "Pixel 8 Pro",
			Kind:         "phone",
			Source:       "ha",
			NotifyTarget: "notify.mobile_app_pixel_8_pro",
			Online:       true,
		},
		{
			ID:           "notify.mobile_app_pixel_9_pro",
			Name:         "Pixel 9 Pro",
			Kind:         "phone",
			Source:       "ha",
			NotifyTarget: "notify.mobile_app_pixel_9_pro",
			Online:       true,
		},
	}
}

func buildHandoffTargets(ctx context.Context) []HandoffTarget {
	haTargets := discoverHANotifyTargets(ctx)
	now := time.Now().UTC()

	// Build active SSE counts per deviceID.
	handoffMu.RLock()
	sseByDevice := make(map[string]int)
	for sub := range handoffSubscribers {
		if sub.deviceID != "" {
			sseByDevice[sub.deviceID]++
		}
	}
	devices := make([]*handoffDeviceRecord, 0, len(handoffDevices))
	for _, d := range handoffDevices {
		cp := *d
		devices = append(devices, &cp)
	}
	handoffMu.RUnlock()

	// Index HA targets by normalized slug for deduplication with paired Stash devices.
	merged := make([]HandoffTarget, 0, len(haTargets)+len(devices)+2)
	slugIdx := make(map[string]int)
	for _, t := range haTargets {
		slug := normalizeDeviceSlug(t.ID)
		slugIdx[slug] = len(merged)
		merged = append(merged, t)
	}

	for _, dev := range devices {
		isOnline := sseByDevice[dev.DeviceID] > 0 || now.Sub(dev.LastSeen) < stashDeviceOnlineGrace
		nameSlug := normalizeDeviceSlug(dev.DeviceName)
		if idx, ok := slugIdx[nameSlug]; ok {
			merged[idx].DeviceID = dev.DeviceID
			merged[idx].LastSeen = dev.LastSeen
			merged[idx].Source = "ha+stash"
			merged[idx].Online = true
			if dev.DeviceKind != "" {
				merged[idx].Kind = dev.DeviceKind
			}
			continue
		}
		merged = append(merged, HandoffTarget{
			ID:       "device:" + dev.DeviceID,
			Name:     dev.DeviceName,
			Kind:     dev.DeviceKind,
			Source:   "stash",
			DeviceID: dev.DeviceID,
			LastSeen: dev.LastSeen,
			Online:   isOnline,
		})
	}

	hasTablet := false
	for _, t := range merged {
		if t.Kind == "tablet" {
			hasTablet = true
			break
		}
	}
	if !hasTablet {
		merged = append(merged, HandoffTarget{
			ID:     "tablet",
			Name:   "Tablet (Stash App)",
			Kind:   "tablet",
			Source: "builtin",
			Online: false,
		})
	}

	kindRank := func(k string) int {
		switch k {
		case "tablet":
			return 0
		case "phone":
			return 1
		case "watch":
			return 2
		default:
			return 3
		}
	}
	sort.Slice(merged, func(i, j int) bool {
		ri, rj := kindRank(merged[i].Kind), kindRank(merged[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if merged[i].Online != merged[j].Online {
			return merged[i].Online
		}
		return strings.ToLower(merged[i].Name) < strings.ToLower(merged[j].Name)
	})

	merged = append(merged, HandoffTarget{
		ID:     "all",
		Name:   "All Devices",
		Kind:   "all",
		Source: "builtin",
		Online: true,
	})

	return merged
}

// GET /api/v1/handoff/targets — returns discovered HA mobile_app targets and paired Stash devices.
func (s *Server) handleListHandoffTargets(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedOrLoopback(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="stash"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	targets := buildHandoffTargets(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"targets": targets})
}

// GET /api/v1/handoff/stream — Server-Sent Events stream for live foreground handoff delivery.
func (s *Server) handleHandoffStream(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedOrLoopback(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="stash"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	deviceName := strings.TrimSpace(r.URL.Query().Get("device_name"))
	deviceKind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("device_kind")))
	if deviceKind == "" && (deviceName != "" || deviceID != "") {
		deviceKind = inferDeviceKind(deviceName + " " + deviceID)
	}

	sub := &handoffSubscriber{
		deviceID:   deviceID,
		deviceName: deviceName,
		deviceKind: deviceKind,
		ch:         make(chan *HandoffEntry, 8),
	}

	handoffMu.Lock()
	registerHandoffDeviceLocked(deviceID, deviceName, deviceKind, time.Now().UTC())
	handoffSubscribers[sub] = struct{}{}
	handoffMu.Unlock()

	defer func() {
		handoffMu.Lock()
		delete(handoffSubscribers, sub)
		handoffMu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	_, _ = io.WriteString(w, ": connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			handoffMu.Lock()
			registerHandoffDeviceLocked(deviceID, deviceName, deviceKind, time.Now().UTC())
			handoffMu.Unlock()
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case entry := <-sub.ch:
			data, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: handoff\ndata: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// POST /api/v1/handoff — creates a handoff entry, broadcasts to live SSE subscribers,
// sends optional HA push notification, and returns deep link & reader URLs.
func (s *Server) handleCreateHandoff(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedOrLoopback(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="stash"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var req HandoffRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}

	if req.ItemType == "" {
		req.ItemType = "item"
	}

	webURL := strings.TrimSpace(req.URL)
	if webURL == "" {
		webURL = strings.TrimSpace(req.WebURL)
	}

	// Resolve target metadata from NotifyTarget / TargetKind / TargetDeviceID.
	notifyTarget := strings.TrimSpace(req.NotifyTarget)
	targetKind := strings.ToLower(strings.TrimSpace(req.TargetKind))
	targetDeviceID := strings.TrimSpace(req.TargetDeviceID)
	targetName := ""

	if strings.HasPrefix(notifyTarget, "device:") {
		if targetDeviceID == "" {
			targetDeviceID = strings.TrimPrefix(notifyTarget, "device:")
		}
		notifyTarget = ""
	} else if notifyTarget == "tablet" || notifyTarget == "phone" || notifyTarget == "all" {
		if targetKind == "" {
			targetKind = notifyTarget
		}
		notifyTarget = ""
	}

	// Cross-reference known targets so we get both DeviceID and HA NotifyTarget when merged.
	knownTargets := buildHandoffTargets(r.Context())
	for _, t := range knownTargets {
		matched := false
		if notifyTarget != "" && (strings.EqualFold(t.ID, notifyTarget) || strings.EqualFold(t.NotifyTarget, notifyTarget) || strings.EqualFold(strings.TrimPrefix(t.NotifyTarget, "notify."), strings.TrimPrefix(notifyTarget, "notify."))) {
			matched = true
		} else if targetDeviceID != "" && strings.EqualFold(t.DeviceID, targetDeviceID) {
			matched = true
		} else if notifyTarget == "" && targetDeviceID == "" && targetKind == "tablet" && t.Kind == "tablet" && t.Source != "builtin" {
			matched = true
		}
		if matched {
			if targetName == "" {
				targetName = t.Name
			}
			if targetKind == "" && t.Kind != "" {
				targetKind = t.Kind
			}
			if targetDeviceID == "" && t.DeviceID != "" {
				targetDeviceID = t.DeviceID
			}
			if notifyTarget == "" && t.NotifyTarget != "" {
				notifyTarget = t.NotifyTarget
			}
			break
		}
	}
	if targetName == "" {
		switch {
		case notifyTarget != "":
			targetName = prettyServiceName(notifyTarget)
		case targetKind == "tablet":
			targetName = "Tablet"
		case targetKind == "all":
			targetName = "All Devices"
		case targetDeviceID != "":
			targetName = prettyServiceName(targetDeviceID)
		}
	}

	entry := &HandoffEntry{
		HandoffID:      generateRandomHex(8),
		Token:          generateRandomHex(16),
		App:            "Stash",
		ItemType:       req.ItemType,
		ItemID:         req.ItemID,
		Title:          strings.TrimSpace(req.Title),
		Subtitle:       strings.TrimSpace(req.Subtitle),
		Summary:        strings.TrimSpace(req.Summary),
		Body:           req.Body,
		WebURL:         webURL,
		Metadata:       req.Metadata,
		AutoCook:       req.AutoCook,
		TargetKind:     targetKind,
		TargetDeviceID: targetDeviceID,
		TargetName:     targetName,
		CreatedAt:      time.Now().UTC(),
		ExpiresAt:      time.Now().UTC().Add(handoffTTL),
	}

	// Enrich from Store when ItemID corresponds to a stored Stash item.
	if req.ItemID != "" && s.Store != nil {
		if item, err := s.Store.GetItem(r.Context(), req.ItemID); err == nil && item != nil {
			if entry.Title == "" {
				entry.Title = item.Title
			}
			if entry.Subtitle == "" {
				entry.Subtitle = string(item.Type.Display())
			}
			if entry.WebURL == "" && strings.HasPrefix(strings.ToLower(item.URL), "http") {
				entry.WebURL = item.URL
			}
			if entry.Summary == "" {
				if item.Notes != "" {
					entry.Summary = item.Notes
				} else if item.Caption != "" {
					entry.Summary = item.Caption
				}
			}
			if entry.Body == "" {
				entry.Body = item.ExtractedText
			}
			entry.MimeType = item.MimeType
			entry.HasBlob = item.ContentHash != ""
			for _, t := range item.Tags {
				entry.Tags = append(entry.Tags, t.Name)
			}
			for _, c := range item.Collections {
				entry.Collections = append(entry.Collections, c.Name)
			}
		}
	}

	if entry.Title == "" {
		entry.Title = "Stash Item"
	}

	port := resolveServerPort(r, 9999)
	lanHost := FirstLANAddress()
	tsHost := TailscaleAddress()

	if lanHost != "" {
		entry.LanReaderURL = fmt.Sprintf("http://%s:%d/handoff/%s", lanHost, port, entry.Token)
	}
	if tsHost != "" {
		entry.TailscaleReaderURL = fmt.Sprintf("http://%s:%d/handoff/%s", tsHost, port, entry.Token)
	}

	entry.PreferredReaderURL = entry.LanReaderURL
	if entry.PreferredReaderURL == "" {
		entry.PreferredReaderURL = entry.TailscaleReaderURL
	}
	if entry.PreferredReaderURL == "" {
		entry.PreferredReaderURL = fmt.Sprintf("http://127.0.0.1:%d/handoff/%s", port, entry.Token)
	}

	q := url.Values{}
	q.Set("type", entry.ItemType)
	q.Set("id", entry.ItemID)
	q.Set("title", entry.Title)
	q.Set("reader", entry.PreferredReaderURL)
	if entry.WebURL != "" {
		q.Set("url", entry.WebURL)
	}
	if entry.AutoCook {
		q.Set("cook", "1")
	}
	entry.DeepLink = "stash://handoff?" + q.Encode()

	// Store entry and immediately push to any matching live SSE subscribers.
	handoffMu.Lock()
	pruneExpiredHandoffsLocked(time.Now().UTC())
	handoffByToken[entry.Token] = entry
	handoffByID[entry.HandoffID] = entry
	handoffOrder = append(handoffOrder, entry.Token)
	liveCount, liveNames := broadcastHandoffLocked(entry)
	handoffMu.Unlock()

	if liveCount > 0 {
		entry.LiveDelivered = true
		if entry.TargetName == "" && len(liveNames) > 0 {
			entry.TargetName = liveNames[0]
		}
	}

	shouldPush := true
	if req.PushNotification != nil {
		shouldPush = *req.PushNotification
	} else if req.Push != nil {
		shouldPush = *req.Push
	}

	if shouldPush {
		// Only try USB ADB launch when untargeted or targeting phone/all so a USB-plugged
		// Pixel phone doesn't hijack a recipe explicitly sent to the kitchen tablet.
		adbLaunched := false
		if targetKind == "" || targetKind == "all" || targetKind == "phone" {
			adbLaunched = tryADBLaunchDeepLink(r.Context(), entry.DeepLink, "com.msjurseth.stash")
		}

		haTargetsToPush := resolveHATargetsForRequest(notifyTarget, targetKind, targetDeviceID, knownTargets)
		if len(haTargetsToPush) > 0 {
			target, err := haNotifySendFunc(r.Context(), entry, haTargetsToPush)
			if err != nil && !adbLaunched && !entry.LiveDelivered {
				entry.PushError = err.Error()
			} else if target != "" {
				entry.PushSent = true
				entry.PushTarget = target
			} else if adbLaunched {
				entry.PushSent = true
				entry.PushTarget = "notify.mobile_app_pixel_8_pro"
			}
		} else if adbLaunched {
			entry.PushSent = true
			entry.PushTarget = "notify.mobile_app_pixel_8_pro"
		}
	}

	writeJSON(w, http.StatusCreated, entry)
}

func resolveHATargetsForRequest(notifyTarget, targetKind, targetDeviceID string, knownTargets []HandoffTarget) []string {
	if notifyTarget != "" {
		return []string{strings.TrimPrefix(notifyTarget, "notify.")}
	}
	if targetKind == "all" {
		var out []string
		for _, t := range knownTargets {
			if t.NotifyTarget != "" && t.Kind != "watch" {
				out = append(out, strings.TrimPrefix(t.NotifyTarget, "notify."))
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if targetKind == "tablet" {
		var out []string
		for _, t := range knownTargets {
			if t.Kind == "tablet" && t.NotifyTarget != "" {
				out = append(out, strings.TrimPrefix(t.NotifyTarget, "notify."))
			}
		}
		// Never fall back to a phone when the user explicitly targeted a tablet.
		return out
	}
	if targetDeviceID != "" {
		// Specific Stash-only device without a matched HA notify service: deliver via SSE/pending queue only.
		return nil
	}
	if svc := strings.TrimSpace(os.Getenv("HA_HANDOFF_NOTIFY_SERVICE")); svc != "" {
		return []string{strings.TrimPrefix(svc, "notify.")}
	}
	// Default: prefer discovered HA phone/tablet targets, falling back to legacy defaults.
	var discovered []string
	for _, t := range knownTargets {
		if t.NotifyTarget != "" && t.Kind != "watch" {
			discovered = append(discovered, strings.TrimPrefix(t.NotifyTarget, "notify."))
		}
	}
	if len(discovered) > 0 {
		return discovered
	}
	return []string{"mobile_app_pixel_8_pro", "mobile_app_pixel_9_pro"}
}

// GET /api/v1/handoff/pending — returns the most recent unacknowledged handoff entry
// matching the calling device (and records the device check-in).
func (s *Server) handleGetPendingHandoff(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedOrLoopback(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="stash"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	tok := strings.TrimSpace(r.URL.Query().Get("token"))
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	deviceName := strings.TrimSpace(r.URL.Query().Get("device_name"))
	deviceKind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("device_kind")))
	if deviceKind == "" && (deviceName != "" || deviceID != "") {
		deviceKind = inferDeviceKind(deviceName + " " + deviceID)
	}

	now := time.Now().UTC()
	handoffMu.Lock()
	registerHandoffDeviceLocked(deviceID, deviceName, deviceKind, now)
	pruneExpiredHandoffsLocked(now)
	var latest *HandoffEntry
	if tok != "" {
		latest = handoffByToken[tok]
	}
	if latest == nil {
		for i := len(handoffOrder) - 1; i >= 0; i-- {
			if e, ok := handoffByToken[handoffOrder[i]]; ok && !isEntryAckedForDevice(e, deviceID) && entryMatchesDevice(e, deviceID, deviceKind) {
				latest = e
				break
			}
		}
	}
	handoffMu.Unlock()

	if latest == nil {
		writeJSON(w, http.StatusOK, map[string]any{"pending": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending": latest})
}

// POST /api/v1/handoff/{id}/ack — marks a handoff entry as acknowledged by the device.
func (s *Server) handleAckHandoff(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedOrLoopback(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="stash"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	id := r.PathValue("id")
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	handoffMu.Lock()
	ackEntry := func(e *HandoffEntry) {
		if e.TargetKind == "all" && deviceID != "" {
			if e.ackedDevices == nil {
				e.ackedDevices = make(map[string]bool)
			}
			e.ackedDevices[deviceID] = true
		} else {
			e.Acknowledged = true
		}
	}
	if e, ok := handoffByID[id]; ok {
		ackEntry(e)
	}
	if e, ok := handoffByToken[id]; ok {
		ackEntry(e)
	}
	handoffMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]string{"status": "acknowledged"})
}

// GET /handoff/{token} — public, capability-token-scoped mobile HTML reader view.
func (s *Server) handleHandoffReader(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	now := time.Now().UTC()

	handoffMu.RLock()
	entry, ok := handoffByToken[token]
	handoffMu.RUnlock()

	if !ok || now.After(entry.ExpiresAt) {
		http.Error(w, "Handoff link expired or not found.", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width, initial-scale=1, maximum-scale=5">`)
	b.WriteString(`<title>` + html.EscapeString(entry.Title) + ` — Stash Handoff</title>`)
	b.WriteString(`<style>
:root { color-scheme: dark; }
* { box-sizing: border-box; }
body {
  margin: 0; padding: 16px;
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
  background: #0f1117; color: #f3f4f6; line-height: 1.55;
}
.container { max-width: 680px; margin: 0 auto; }
.header-card {
  background: #181b24; border: 1px solid rgba(255,255,255,0.1);
  border-radius: 14px; padding: 18px; margin-bottom: 14px;
}
.badge-row { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-bottom: 8px; }
.badge {
  font-size: 11px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.05em;
  padding: 3px 8px; border-radius: 999px; background: rgba(99,102,241,0.2); color: #818cf8;
}
.chip {
  font-size: 12px; padding: 2px 9px; border-radius: 999px;
  background: rgba(255,255,255,0.08); color: #d1d5db;
}
h1 { font-size: 20px; margin: 6px 0 6px 0; line-height: 1.3; word-break: break-word; }
.subtitle { font-size: 13px; color: #9ca3af; margin-bottom: 12px; }
.actions { display: flex; flex-wrap: wrap; gap: 10px; margin-top: 14px; }
.btn {
  display: inline-flex; align-items: center; justify-content: center;
  padding: 10px 16px; border-radius: 10px; font-size: 14px; font-weight: 600;
  text-decoration: none; border: 1px solid rgba(255,255,255,0.14);
  background: #232734; color: #f9fafb; cursor: pointer;
}
.btn-primary { background: #4f46e5; border-color: #6366f1; color: #ffffff; }
.card {
  background: #181b24; border: 1px solid rgba(255,255,255,0.08);
  border-radius: 14px; padding: 16px; margin-bottom: 14px;
}
.card h2 {
  font-size: 12px; text-transform: uppercase; letter-spacing: 0.06em;
  color: #9ca3af; margin: 0 0 10px 0;
}
.pre-text {
  white-space: pre-wrap; word-break: break-word; font-size: 14px;
  color: #e5e7eb; margin: 0; font-family: inherit;
}
.media-box { margin: 12px 0; border-radius: 12px; overflow: hidden; background: #090a0f; text-align: center; }
.media-box img { max-width: 100%; height: auto; display: block; margin: 0 auto; }
.media-box audio { width: 100%; margin: 10px 0; }
.media-box iframe { width: 100%; height: 72vh; border: none; }
</style></head><body><div class="container">`)

	b.WriteString(`<div class="header-card"><div class="badge-row">`)
	b.WriteString(`<span class="badge">Stash Handoff</span>`)
	if entry.Subtitle != "" {
		b.WriteString(`<span class="chip">` + html.EscapeString(entry.Subtitle) + `</span>`)
	}
	for _, c := range entry.Collections {
		b.WriteString(`<span class="chip">📁 ` + html.EscapeString(c) + `</span>`)
	}
	for _, t := range entry.Tags {
		b.WriteString(`<span class="chip">#` + html.EscapeString(t) + `</span>`)
	}
	b.WriteString(`</div>`)
	b.WriteString(`<h1>` + html.EscapeString(entry.Title) + `</h1>`)
	if entry.WebURL != "" {
		b.WriteString(`<div class="subtitle"><a href="` + html.EscapeString(entry.WebURL) + `" style="color:#818cf8;word-break:break-all;">` + html.EscapeString(entry.WebURL) + `</a></div>`)
	}

	b.WriteString(`<div class="actions">`)
	openLabel := "Open in Stash App"
	if entry.AutoCook {
		openLabel = "🔥 Start Cooking in Stash App"
	}
	b.WriteString(`<a class="btn btn-primary" href="` + html.EscapeString(entry.DeepLink) + `">` + openLabel + `</a>`)
	if entry.WebURL != "" {
		b.WriteString(`<a class="btn" href="` + html.EscapeString(entry.WebURL) + `">Open Web Link ↗</a>`)
	}
	if entry.HasBlob {
		blobPath := "/handoff/" + url.PathEscape(entry.Token) + "/blob"
		b.WriteString(`<a class="btn" href="` + blobPath + `" target="_blank">Open Raw File</a>`)
	}
	b.WriteString(`</div></div>`)
	if r.URL.Query().Get("open") == "app" {
		b.WriteString(`<script>setTimeout(function(){ window.location.href = ` + strconv.Quote(entry.DeepLink) + `; }, 80);</script>`)
	}

	if entry.HasBlob {
		blobPath := "/handoff/" + url.PathEscape(entry.Token) + "/blob"
		mimeLower := strings.ToLower(entry.MimeType)
		b.WriteString(`<div class="media-box">`)
		switch {
		case strings.HasPrefix(mimeLower, "image/"):
			b.WriteString(`<img src="` + blobPath + `" alt="` + html.EscapeString(entry.Title) + `">`)
		case strings.HasPrefix(mimeLower, "audio/"):
			b.WriteString(`<audio controls preload="metadata" src="` + blobPath + `"></audio>`)
		case strings.Contains(mimeLower, "pdf"):
			b.WriteString(`<iframe src="` + blobPath + `"></iframe>`)
		}
		b.WriteString(`</div>`)
	}

	if entry.Summary != "" {
		b.WriteString(`<div class="card"><h2>Notes &amp; Summary</h2><pre class="pre-text">` + html.EscapeString(entry.Summary) + `</pre></div>`)
	}
	if entry.Body != "" && entry.Body != entry.Summary {
		b.WriteString(`<div class="card"><h2>Extracted Content</h2><pre class="pre-text">` + html.EscapeString(entry.Body) + `</pre></div>`)
	}

	b.WriteString(`</div></body></html>`)
	_, _ = io.WriteString(w, b.String())
}

// GET /handoff/{token}/blob — serves the underlying item blob for a valid handoff token.
func (s *Server) handleHandoffBlob(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	now := time.Now().UTC()

	handoffMu.RLock()
	entry, ok := handoffByToken[token]
	handoffMu.RUnlock()

	if !ok || now.After(entry.ExpiresAt) || entry.ItemID == "" {
		http.Error(w, "Handoff blob expired or not found.", http.StatusNotFound)
		return
	}

	item, err := s.Store.GetItem(r.Context(), entry.ItemID)
	if err != nil || item == nil || item.ContentHash == "" {
		http.Error(w, "Item blob not found.", http.StatusNotFound)
		return
	}

	rc, err := s.Files.Open(item.ContentHash)
	if err != nil {
		http.Error(w, "Blob missing on disk.", http.StatusNotFound)
		return
	}
	defer rc.Close()

	if item.MimeType != "" {
		w.Header().Set("Content-Type", item.MimeType)
	}
	w.Header().Set("Content-Disposition", "inline; filename=\""+escapeQuotes(item.SourcePath)+"\"")
	_, _ = io.Copy(w, rc)
}

func resolveHomeAssistantCredentials() (baseURL string, token string) {
	baseURL = strings.TrimSpace(os.Getenv("HOMEASSISTANT_URL"))
	token = strings.TrimSpace(os.Getenv("HOMEASSISTANT_TOKEN"))
	if baseURL != "" && token != "" {
		return strings.TrimRight(baseURL, "/"), token
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", ""
	}

	// Check ~/.gemini/config/mcp_config.json (ha-mcp env) first since it pairs URL + token together
	if data, err := os.ReadFile(filepath.Join(home, ".gemini", "config", "mcp_config.json")); err == nil {
		var mcpCfg struct {
			MCPServers map[string]struct {
				Env map[string]string `json:"env"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal(data, &mcpCfg) == nil {
			for _, srv := range mcpCfg.MCPServers {
				if u := strings.TrimSpace(srv.Env["HOMEASSISTANT_URL"]); u != "" && baseURL == "" {
					baseURL = u
				}
				if t := strings.TrimSpace(srv.Env["HOMEASSISTANT_TOKEN"]); t != "" && token == "" {
					token = t
				}
			}
		}
	}

	// Fallback to ~/.homebar/config.json and ~/.homebar/token
	if baseURL == "" {
		if data, err := os.ReadFile(filepath.Join(home, ".homebar", "config.json")); err == nil {
			var cfg struct {
				BaseURL string `json:"baseURL"`
			}
			if json.Unmarshal(data, &cfg) == nil && cfg.BaseURL != "" {
				baseURL = strings.TrimSpace(cfg.BaseURL)
			}
		}
	}
	if token == "" {
		if data, err := os.ReadFile(filepath.Join(home, ".homebar", "token")); err == nil {
			token = strings.TrimSpace(string(data))
		}
	}

	return strings.TrimRight(baseURL, "/"), token
}

func tryADBLaunchDeepLink(ctx context.Context, deepLink string, pkg string) bool {
	if deepLink == "" {
		return false
	}
	adbCandidates := []string{
		"/opt/homebrew/bin/adb",
		"/usr/local/bin/adb",
	}
	if home, err := os.UserHomeDir(); err == nil {
		adbCandidates = append([]string{
			filepath.Join(home, ".local", "bin", "adb"),
			filepath.Join(home, "Library", "Android", "sdk", "platform-tools", "adb"),
		}, adbCandidates...)
	}
	if p, err := exec.LookPath("adb"); err == nil {
		adbCandidates = append([]string{p}, adbCandidates...)
	}
	var adbPath string
	for _, c := range adbCandidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			adbPath = c
			break
		}
	}
	if adbPath == "" {
		return false
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	safeURI := strings.ReplaceAll(deepLink, "'", "%27")
	remoteCmd := fmt.Sprintf("am start -a android.intent.action.VIEW -d '%s'", safeURI)
	out, err := exec.CommandContext(cmdCtx, adbPath, "shell", remoteCmd).CombinedOutput()
	if err != nil || strings.Contains(string(out), "Error:") {
		return false
	}
	return true
}

func sendHomeAssistantHandoff(ctx context.Context, entry *HandoffEntry, targets []string) (string, error) {
	baseURL, haToken := resolveHomeAssistantCredentials()
	if baseURL == "" || haToken == "" || len(targets) == 0 {
		return "", nil
	}

	clickURL := entry.DeepLink
	if clickURL == "" {
		clickURL = entry.PreferredReaderURL
	}

	msg := entry.Subtitle
	if entry.Summary != "" {
		if msg != "" {
			msg += " — " + truncateString(entry.Summary, 140)
		} else {
			msg = truncateString(entry.Summary, 140)
		}
	}
	if msg == "" {
		if entry.AutoCook {
			msg = "Tap to start cooking in Stash"
		} else {
			msg = "Tap to open on your device"
		}
	}

	openActionTitle := "Open in App"
	if entry.AutoCook {
		openActionTitle = "Start Cooking"
	}
	actions := []map[string]string{
		{
			"action": "URI",
			"title":  openActionTitle,
			"uri":    entry.DeepLink,
		},
		{
			"action": "URI",
			"title":  "Reader View",
			"uri":    entry.PreferredReaderURL,
		},
	}
	if entry.WebURL != "" && len(actions) < 3 {
		actions = append(actions, map[string]string{
			"action": "URI",
			"title":  "Web Link",
			"uri":    entry.WebURL,
		})
	}

	payload := map[string]any{
		"title":   fmt.Sprintf("Stash: %s", truncateString(entry.Title, 72)),
		"message": msg,
		"data": map[string]any{
			"url":         clickURL,
			"clickAction": clickURL,
			"tag":         "stash-handoff-" + entry.ItemID,
			"channel":     "Handoff",
			"importance":  "high",
			"priority":    "high",
			"ttl":         0,
			"actions":     actions,
		},
	}

	cmdPayload := map[string]any{
		"message": "command_activity",
		"data": map[string]any{
			"intent_action": "android.intent.action.VIEW",
			"intent_uri":    entry.DeepLink,
			"priority":      "high",
			"ttl":           0,
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	cmdBytes, _ := json.Marshal(cmdPayload)

	var sentTargets []string
	var lastErr error
	for _, rawService := range targets {
		serviceName := strings.TrimPrefix(strings.TrimSpace(rawService), "notify.")
		if serviceName == "" {
			continue
		}
		endpoint := fmt.Sprintf("%s/api/services/notify/%s", baseURL, serviceName)

		// 1. Fire command_activity to immediately open the companion app on the device
		if len(cmdBytes) > 0 {
			cmdCtx, cmdCancel := context.WithTimeout(ctx, 2*time.Second)
			if cmdReq, err := http.NewRequestWithContext(cmdCtx, http.MethodPost, endpoint, bytes.NewReader(cmdBytes)); err == nil {
				cmdReq.Header.Set("Authorization", "Bearer "+haToken)
				cmdReq.Header.Set("Content-Type", "application/json")
				if cmdResp, err := http.DefaultClient.Do(cmdReq); err == nil {
					cmdResp.Body.Close()
				}
			}
			cmdCancel()
		}

		// 2. Fire heads-up notification with action buttons as fallback
		reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+haToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		resp.Body.Close()
		cancel()
		if resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HA notify returned HTTP %d", resp.StatusCode)
			continue
		}
		sentTargets = append(sentTargets, "notify."+serviceName)
	}
	if len(sentTargets) == 0 && lastErr != nil {
		return "", lastErr
	}
	if len(sentTargets) > 0 {
		return strings.Join(sentTargets, ","), nil
	}
	return "", nil
}

func truncateString(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}
