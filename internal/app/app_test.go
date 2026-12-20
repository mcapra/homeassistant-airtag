package app

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcapra/homeassistant-airtag/internal/config"
	"github.com/mcapra/homeassistant-airtag/internal/hass"
)

type fakePub struct{ msgs []hass.Message }

func (f *fakePub) Publish(m hass.Message) error { f.msgs = append(f.msgs, m); return nil }
func (f *fakePub) take() []hass.Message         { m := f.msgs; f.msgs = nil; return m }

type fakeApp struct {
	running            bool
	launches, restarts int
}

func (f *fakeApp) Running() bool  { return f.running }
func (f *fakeApp) Launch() error  { f.launches++; f.running = true; return nil }
func (f *fakeApp) Restart() error { f.restarts++; return nil }

// setup copies the fixture Items.data into a temp dir and returns a bridge
// pointed at it.
func setup(t *testing.T) (*Bridge, *fakePub, *fakeApp, string) {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "findmy", "testdata", "Items.data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Items.data"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.FindMy.DataDir = dir
	pub, fa := &fakePub{}, &fakeApp{}
	b := New(cfg, pub, fa, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	return b, pub, fa, dir
}

func topics(ms []hass.Message) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Topic)
	}
	return out
}

func TestTickPublishesOnceUntilFileChanges(t *testing.T) {
	b, pub, fa, dir := setup(t)

	b.Tick()
	if fa.launches != 1 {
		t.Errorf("expected FindMy.app to be launched once, got %d", fa.launches)
	}
	first := pub.take()
	// 2 items x (tracker, last seen, battery, battery low) discovery + 2 states.
	if len(first) != 10 {
		t.Fatalf("want 10 messages on first tick, got %d: %v", len(first), topics(first))
	}

	b.Tick()
	if got := pub.take(); len(got) != 0 {
		t.Fatalf("unchanged file should publish nothing, got %v", topics(got))
	}

	// Touch the file without changing content: nothing should be published.
	future := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(dir, "Items.data"), future, future)
	b.Tick()
	if got := pub.take(); len(got) != 0 {
		t.Fatalf("identical content should publish nothing, got %v", topics(got))
	}

	// Resync republishes everything.
	b.Resync()
	b.Tick()
	if got := pub.take(); len(got) != 10 {
		t.Fatalf("resync should republish 10 messages, got %d", len(got))
	}
}

func TestRemovedTrackerIsCleared(t *testing.T) {
	b, pub, _, dir := setup(t)
	b.Tick()
	pub.take()

	// Rewrite Items.data with only the first item.
	path := filepath.Join(dir, "Items.data")
	data, _ := os.ReadFile(path)
	s := string(data)
	before, _, _ := strings.Cut(s, "  {\n    \"batteryStatus\" : 3")
	os.WriteFile(path, []byte(strings.TrimRight(before, ", \n")+"\n]\n"), 0o644)
	future := time.Now().Add(time.Minute)
	os.Chtimes(path, future, future)

	b.Tick()
	got := pub.take()
	if len(got) != 5 { // 4 discovery removals + state removal
		t.Fatalf("want 5 removal messages, got %d: %v", len(got), topics(got))
	}
	for _, m := range got {
		if len(m.Payload) != 0 || !m.Retain {
			t.Errorf("removal %s should be empty+retained", m.Topic)
		}
	}
}

func TestStaleRestart(t *testing.T) {
	b, _, fa, dir := setup(t)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "Items.data"), old, old)

	now := time.Now()
	b.now = func() time.Time { return now }
	b.lastRestart = now.Add(-time.Hour)

	b.Tick()
	if fa.restarts != 1 {
		t.Fatalf("want 1 restart, got %d", fa.restarts)
	}
	b.Tick() // just restarted: must not restart again
	if fa.restarts != 1 {
		t.Fatalf("restarted again too soon")
	}
}

func TestPermissionErrorDoesNotAdvance(t *testing.T) {
	b, pub, _, dir := setup(t)
	path := filepath.Join(dir, "Items.data")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() == 0 {
		t.Skip("root can read mode-0 files")
	}

	b.Tick()
	if !b.permHintShown {
		t.Error("expected the Full Disk Access hint to be logged")
	}
	if got := pub.take(); len(got) != 0 {
		t.Fatalf("nothing should be published, got %v", topics(got))
	}

	// Once access is granted, the same (unchanged) file is picked up.
	os.Chmod(path, 0o644)
	b.Tick()
	if got := pub.take(); len(got) != 10 {
		t.Fatalf("want 10 messages after access is granted, got %d", len(got))
	}
}
