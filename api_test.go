package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"focus-camera/internal/config"
	"focus-camera/internal/recorder"
	"focus-camera/internal/rtsp"
)

func newTestAPIDeps(t *testing.T) (*config.Store, *recorder.Manager, string, string) {
	t.Helper()
	tmp := t.TempDir()
	recDir := filepath.Join(tmp, "recordings")
	if err := os.MkdirAll(recDir, 0o755); err != nil {
		t.Fatalf("mkdir recordings: %v", err)
	}
	cfgPath := filepath.Join(tmp, "cameras.json")
	store, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.UpdateAppSettings("admin", "", "192.0.2", config.RecordingConfig{
		StorageDir:     recDir,
		SegmentMinutes: 15,
		RetentionDays:  7,
		MaxStorageGB:   100,
	}); err != nil {
		t.Fatalf("UpdateAppSettings: %v", err)
	}
	hub := rtsp.NewStreamHub(store)
	recMgr := recorder.NewManager(store, hub)
	t.Cleanup(func() {
		recMgr.StopAll()
	})
	return store, recMgr, cfgPath, recDir
}

func TestRecordingDeleteEndpoint(t *testing.T) {
	_, recMgr, _, recDir := newTestAPIDeps(t)
	h := handleRecordingDelete(recMgr)

	// Non-POST rejected with 405
	req := httptest.NewRequest(http.MethodGet, "/api/recordings/delete", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}

	// Malformed JSON -> 400
	req = httptest.NewRequest(http.MethodPost, "/api/recordings/delete", bytes.NewBufferString("{bad"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d, want 400", rec.Code)
	}

	// Empty path -> 400
	req = httptest.NewRequest(http.MethodPost, "/api/recordings/delete", bytes.NewBufferString(`{"path":""}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty path status = %d, want 400", rec.Code)
	}

	// Traversal & non-mp4 -> 400
	for _, p := range []string{"../cameras.json", `..\..\cameras.json`, "2026-10-24/cam-1/readme.txt"} {
		body, _ := json.Marshal(map[string]string{"path": p})
		req = httptest.NewRequest(http.MethodPost, "/api/recordings/delete", bytes.NewReader(body))
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("path %q status = %d, want 400", p, rec.Code)
		}
	}

	// Missing segment -> 404
	req = httptest.NewRequest(http.MethodPost, "/api/recordings/delete", bytes.NewBufferString(`{"path":"2026-10-24/cam-1/missing.mp4"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing segment status = %d, want 404", rec.Code)
	}

	// Valid segment delete -> 200 and file removed
	rel := "2026-10-24/cam-1/120000__Room1__auto.mp4"
	segPath := filepath.Join(recDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(segPath), 0o755); err != nil {
		t.Fatalf("mkdir seg dir: %v", err)
	}
	if err := os.WriteFile(segPath, make([]byte, 2048), 0o644); err != nil {
		t.Fatalf("write seg: %v", err)
	}

	body, _ := json.Marshal(map[string]string{"path": rel})
	req = httptest.NewRequest(http.MethodPost, "/api/recordings/delete", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid delete status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK          bool   `json:"ok"`
		DeletedPath string `json:"deleted_path"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.OK || resp.DeletedPath != rel {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if _, err := os.Stat(segPath); !os.IsNotExist(err) {
		t.Fatalf("expected deleted segment %s to not exist", segPath)
	}
}

func TestDisplayReapplyEndpoint(t *testing.T) {
	store, _, cfgPath, _ := newTestAPIDeps(t)

	if err := store.SetPreferredDisplayID("EXT-2"); err != nil {
		t.Fatalf("SetPreferredDisplayID: %v", err)
	}

	connected := []DisplayInfo{
		{ID: "PRIMARY-1", Name: "Primary Display", Index: 1, Primary: true, Current: true, Width: 1920, Height: 1080},
	}
	var movedTargets []string
	h := handleDisplayReapply(
		store,
		func() []DisplayInfo { return connected },
		func(target string) (string, error) {
			movedTargets = append(movedTargets, target)
			// Simulate falling back to primary when target monitor is disconnected
			return "PRIMARY-1", nil
		},
	)

	// Non-POST rejected with 405
	req := httptest.NewRequest(http.MethodGet, "/api/displays/reapply", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}

	// Disconnected external display: falls back to PRIMARY-1, fallback_used=true, preserves EXT-2
	req = httptest.NewRequest(http.MethodPost, "/api/displays/reapply", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reapply status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		OK                 bool          `json:"ok"`
		Displays           []DisplayInfo `json:"displays"`
		PreferredDisplayID string        `json:"preferred_display_id"`
		CurrentDisplayID   string        `json:"current_display_id"`
		FallbackUsed       bool          `json:"fallback_used"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if !payload.OK || !payload.FallbackUsed {
		t.Fatalf("expected ok=true and fallback_used=true, got %+v", payload)
	}
	if payload.PreferredDisplayID != "EXT-2" || payload.CurrentDisplayID != "PRIMARY-1" {
		t.Fatalf("unexpected IDs: %+v", payload)
	}
	if len(movedTargets) != 1 || movedTargets[0] != "EXT-2" {
		t.Fatalf("expected moveFn called with EXT-2, got %v", movedTargets)
	}
	if got := store.GetPreferredDisplayID(); got != "EXT-2" {
		t.Fatalf("in-memory preferred_display_id mutated to %q, want EXT-2", got)
	}
	reloaded, err := config.NewStore(cfgPath)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	if got := reloaded.GetPreferredDisplayID(); got != "EXT-2" {
		t.Fatalf("on-disk preferred_display_id mutated to %q, want EXT-2", got)
	}

	// Reconnected external display: fallback_used=false
	connected = []DisplayInfo{
		{ID: "PRIMARY-1", Name: "Primary Display", Index: 1, Primary: true, Current: false, Width: 1920, Height: 1080},
		{ID: "EXT-2", Name: "External Monitor", Index: 2, Primary: false, Current: true, Width: 2560, Height: 1440},
	}
	hConnected := handleDisplayReapply(
		store,
		func() []DisplayInfo { return connected },
		func(target string) (string, error) {
			movedTargets = append(movedTargets, target)
			return target, nil
		},
	)
	req = httptest.NewRequest(http.MethodPost, "/api/displays/reapply", nil)
	rec = httptest.NewRecorder()
	hConnected.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reconnected reapply status = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal connected payload: %v", err)
	}
	if payload.FallbackUsed || payload.PreferredDisplayID != "EXT-2" || payload.CurrentDisplayID != "EXT-2" {
		t.Fatalf("expected restored EXT-2 without fallback, got %+v", payload)
	}

	// No preferred display set: moveFn should not be called and fallback_used=false
	if err := store.SetPreferredDisplayID(""); err != nil {
		t.Fatalf("clear preferred display: %v", err)
	}
	moveCallsBefore := len(movedTargets)
	req = httptest.NewRequest(http.MethodPost, "/api/displays/reapply", nil)
	rec = httptest.NewRecorder()
	hConnected.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty preferred reapply status = %d", rec.Code)
	}
	if len(movedTargets) != moveCallsBefore {
		t.Fatalf("moveFn should not be called when preferred_display_id is empty")
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal empty preferred payload: %v", err)
	}
	if payload.FallbackUsed {
		t.Fatalf("expected fallback_used=false when preferred_display_id is empty")
	}
}

func TestSystemPrepareRestartEndpoint(t *testing.T) {
	_, recMgr, _, _ := newTestAPIDeps(t)
	exitCalls := 0
	h := handlePrepareRestart(recMgr, func() {
		exitCalls++
	})

	// Non-POST -> 405
	req := httptest.NewRequest(http.MethodGet, "/api/system/prepare-restart", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", rec.Code)
	}

	// Bad JSON -> 400
	req = httptest.NewRequest(http.MethodPost, "/api/system/prepare-restart", bytes.NewBufferString("{bad"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON status = %d, want 400", rec.Code)
	}

	// Empty body & exit:false -> 200, flushed:true, active_after:0, no exit callback
	for _, body := range []string{"", `{"exit":false}`} {
		req = httptest.NewRequest(http.MethodPost, "/api/system/prepare-restart", bytes.NewBufferString(body))
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST (%q) status = %d, body = %s", body, rec.Code, rec.Body.String())
		}
		var resp struct {
			OK          bool `json:"ok"`
			Flushed     bool `json:"flushed"`
			ActiveAfter int  `json:"active_after"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal (%q): %v", body, err)
		}
		if !resp.OK || !resp.Flushed || resp.ActiveAfter != 0 {
			t.Fatalf("unexpected prepare-restart response (%q): %+v", body, resp)
		}
		if exitCalls != 0 {
			t.Fatalf("scheduleExit must not run when exit=false")
		}
	}

	// exit:true -> 200 and triggers scheduleExit once
	req = httptest.NewRequest(http.MethodPost, "/api/system/prepare-restart", bytes.NewBufferString(`{"exit":true}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST exit=true status = %d", rec.Code)
	}
	if exitCalls != 1 {
		t.Fatalf("expected scheduleExit called once, got %d", exitCalls)
	}
}
