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
