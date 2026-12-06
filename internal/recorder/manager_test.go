package recorder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"focus-camera/internal/config"
	"focus-camera/internal/rtsp"
)

func newTestRecorderManager(t *testing.T) (*Manager, string) {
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
	mgr := NewManager(store, hub)
	t.Cleanup(func() {
		mgr.StopAll()
	})
	return mgr, recDir
}

func TestDeleteSegmentSuccessAndDirPruning(t *testing.T) {
	mgr, recDir := newTestRecorderManager(t)

	seg1Rel := "2026-10-24/cam-1/120000__Room1__auto.mp4"
	seg2Rel := "2026-10-24/cam-1/121500__Room1__manual.mp4"
	seg1 := filepath.Join(recDir, filepath.FromSlash(seg1Rel))
	seg2 := filepath.Join(recDir, filepath.FromSlash(seg2Rel))
	if err := os.MkdirAll(filepath.Dir(seg1), 0o755); err != nil {
		t.Fatalf("mkdir seg dir: %v", err)
	}
	if err := os.WriteFile(seg1, make([]byte, 1024), 0o644); err != nil {
		t.Fatalf("write seg1: %v", err)
	}
	if err := os.WriteFile(seg2, make([]byte, 1024), 0o644); err != nil {
		t.Fatalf("write seg2: %v", err)
	}

	deleted, err := mgr.DeleteSegment(" ./" + seg1Rel + " ")
	if err != nil {
		t.Fatalf("DeleteSegment(seg1) failed: %v", err)
	}
	if deleted != seg1Rel {
		t.Fatalf("expected deleted path %q, got %q", seg1Rel, deleted)
	}
	if _, err := os.Stat(seg1); !os.IsNotExist(err) {
		t.Fatalf("expected seg1 to be removed")
	}
	if _, err := os.Stat(seg2); err != nil {
		t.Fatalf("expected sibling seg2 to remain intact: %v", err)
	}

	// Removing last file prunes cam-1 and 2026-10-24, keeping recDir.
	if _, err := mgr.DeleteSegment(seg2Rel); err != nil {
		t.Fatalf("DeleteSegment(seg2) failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(recDir, "2026-10-24")); !os.IsNotExist(err) {
		t.Fatalf("expected empty date directory 2026-10-24 to be pruned")
	}
	if st, err := os.Stat(recDir); err != nil || !st.IsDir() {
		t.Fatalf("expected storage root %s to remain intact", recDir)
	}
}

func TestDeleteSegmentRejectsTraversalSymlinkAndNonMP4(t *testing.T) {
	mgr, recDir := newTestRecorderManager(t)
	tmpRoot := filepath.Dir(recDir)

	outsideFile := filepath.Join(tmpRoot, "outside.mp4")
	if err := os.WriteFile(outsideFile, []byte("keep"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	evilSiblingDir := filepath.Join(tmpRoot, "recordings-evil")
	if err := os.MkdirAll(evilSiblingDir, 0o755); err != nil {
		t.Fatalf("mkdir evil sibling: %v", err)
	}
	evilSiblingFile := filepath.Join(evilSiblingDir, "trap.mp4")
	if err := os.WriteFile(evilSiblingFile, []byte("keep"), 0o644); err != nil {
		t.Fatalf("write evil sibling file: %v", err)
	}

	camDir := filepath.Join(recDir, "2026-10-24", "cam-1")
	if err := os.MkdirAll(camDir, 0o755); err != nil {
		t.Fatalf("mkdir camDir: %v", err)
	}
	txtFile := filepath.Join(camDir, "notes.txt")
	if err := os.WriteFile(txtFile, []byte("text"), 0o644); err != nil {
		t.Fatalf("write notes.txt: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(camDir, "link.mp4")); err != nil {
		t.Fatalf("create file symlink: %v", err)
	}
	if err := os.Symlink(evilSiblingDir, filepath.Join(recDir, "2026-10-24", "evil-link")); err != nil {
		t.Fatalf("create dir symlink: %v", err)
	}

	invalidCases := []string{
		"",
		"   ",
		".",
		"..",
		"../outside.mp4",
		"2026-10-24/../../outside.mp4",
		`..\..\outside.mp4`,
		"../recordings-evil/trap.mp4",
		"/etc/passwd",
		outsideFile,
		"2026-10-24/cam-1/notes.txt",
		"2026-10-24/cam-1",
		"2026-10-24/cam-1/link.mp4",
		"2026-10-24/evil-link/trap.mp4",
	}
	for _, tc := range invalidCases {
		_, err := mgr.DeleteSegment(tc)
		if !errors.Is(err, ErrInvalidRecordingPath) {
			t.Errorf("DeleteSegment(%q) err = %v, want ErrInvalidRecordingPath", tc, err)
		}
	}

	if _, err := mgr.DeleteSegment("2026-10-24/cam-1/missing.mp4"); !errors.Is(err, ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound for missing file, got %v", err)
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside target should never be deleted: %v", err)
	}
	if _, err := os.Stat(evilSiblingFile); err != nil {
		t.Fatalf("sibling target should never be deleted: %v", err)
	}
}

func TestDeleteSegmentProtectsActiveWorker(t *testing.T) {
	mgr, recDir := newTestRecorderManager(t)

	rel := "2026-10-24/cam-1/120000__Room1__manual.mp4"
	fullPath := filepath.Join(recDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(fullPath, make([]byte, 2048), 0o644); err != nil {
		t.Fatalf("write active seg: %v", err)
	}

	mgr.mu.Lock()
	mgr.workers["cam-1"] = &activeWorker{
		camID:   "cam-1",
		relPath: rel,
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
	mgr.mu.Unlock()
	defer func() {
		mgr.mu.Lock()
		delete(mgr.workers, "cam-1")
		mgr.mu.Unlock()
	}()

	if _, err := mgr.DeleteSegment(rel); !errors.Is(err, ErrRecordingActive) {
		t.Fatalf("expected ErrRecordingActive, got %v", err)
	}
	if _, err := os.Stat(fullPath); err != nil {
		t.Fatalf("active recording file must not be removed: %v", err)
	}
}
