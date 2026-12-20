// Package app contains the bridge's main loop: keep FindMy.app running,
// notice when it rewrites its cache files, and publish changes to MQTT.
package app

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/mcapra/homeassistant-airtag/internal/config"
	"github.com/mcapra/homeassistant-airtag/internal/findmy"
	"github.com/mcapra/homeassistant-airtag/internal/hass"
)

// Publisher sends MQTT messages.
type Publisher interface {
	Publish(hass.Message) error
}

// FindMyApp controls FindMy.app. See macos.go for the real implementation.
type FindMyApp interface {
	Running() bool
	Launch() error
	Restart() error
}

// Bridge holds the loop's state between ticks.
type Bridge struct {
	cfg     config.Config
	topics  hass.Topics
	pub     Publisher
	app     FindMyApp
	version string
	log     *slog.Logger
	now     func() time.Time

	mtimes        map[findmy.Source]time.Time // last processed mtime per file
	discovery     map[string][]byte           // tracker ID -> last discovery payload (for change detection)
	states        map[string][]byte           // tracker ID -> last state payload
	trackers      map[string]findmy.Tracker   // tracker ID -> last seen tracker (for removal)
	lastRestart   time.Time
	started       bool        // the first tick has run (for LaunchOnce)
	appRunning    bool        // FindMy.app was running at the last tick
	permHintShown bool        // the Full Disk Access hint has been logged
	resync        atomic.Bool // set on (re)connect: republish everything
}

func New(cfg config.Config, pub Publisher, app FindMyApp, version string, log *slog.Logger) *Bridge {
	b := &Bridge{
		cfg:       cfg,
		topics:    hass.Topics{DiscoveryPrefix: cfg.MQTT.DiscoveryPrefix, BaseTopic: cfg.MQTT.BaseTopic},
		pub:       pub,
		app:       app,
		version:   version,
		log:       log,
		now:       time.Now,
		mtimes:    map[findmy.Source]time.Time{},
		discovery: map[string][]byte{},
		states:    map[string][]byte{},
		trackers:  map[string]findmy.Tracker{},
	}
	b.lastRestart = b.now()
	return b
}

// Topics exposes the topic layout (used by the MQTT client for its
// availability/last-will topic).
func (b *Bridge) Topics() hass.Topics { return b.topics }

// Resync forces the next tick to republish every discovery and state
// message. Call it whenever the MQTT connection is (re)established.
func (b *Bridge) Resync() { b.resync.Store(true) }

// Run ticks until ctx is cancelled.
func (b *Bridge) Run(ctx context.Context) {
	t := time.NewTicker(b.cfg.FindMy.PollInterval)
	defer t.Stop()
	for {
		b.Tick()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick performs one iteration of the loop.
func (b *Bridge) Tick() {
	b.manageApp()

	resync := b.resync.Swap(false)
	if resync {
		// Forget what was published so sync() sends everything again.
		// b.trackers is kept so removals are still detected.
		b.discovery = map[string][]byte{}
		b.states = map[string][]byte{}
	}
	changed, newest := b.changedSources()
	if resync || len(changed) > 0 {
		if err := b.sync(); err != nil {
			b.logSyncError(err)
			if resync {
				b.resync.Store(true)
			}
		} else {
			maps.Copy(b.mtimes, changed)
		}
	}

	b.restartIfStale(newest)
}

// manageApp opens FindMy.app according to findmy.launch_app and logs
// when it is closed or reopened by someone else.
func (b *Bridge) manageApp() {
	mode := b.cfg.FindMy.LaunchApp
	running := b.app.Running()
	first := !b.started
	b.started = true

	if !running && (mode == config.LaunchAlways || (mode == config.LaunchOnce && first)) {
		b.log.Info("FindMy.app is not running; launching it")
		if err := b.app.Launch(); err != nil {
			b.log.Error("launch FindMy.app", "err", err)
		} else {
			running = true
		}
	}

	switch {
	case !running && (first || b.appRunning):
		b.log.Warn("FindMy.app is not running; locations will not update until it is opened")
	case running && !first && !b.appRunning:
		b.log.Info("FindMy.app is running again")
	}
	b.appRunning = running
}

// logSyncError logs a failed sync. macOS privacy protection (TCC) is the
// most common cause when running as a LaunchAgent, so that case gets an
// actionable message, shown once rather than on every tick.
func (b *Bridge) logSyncError(err error) {
	if !errors.Is(err, fs.ErrPermission) {
		b.log.Warn("sync failed; will retry next tick", "err", err)
		return
	}
	if b.permHintShown {
		b.log.Debug("still not permitted to read Find My data", "err", err)
		return
	}
	b.permHintShown = true
	exe, _ := os.Executable()
	b.log.Error("macOS is blocking access to the Find My data. Grant Full Disk Access to this binary "+
		"in System Settings > Privacy & Security > Full Disk Access (after an upgrade, remove "+
		"and re-add it). No restart needed: it keeps retrying.", "binary", exe, "err", err)
}

// changedSources returns the sources whose file mtime differs from the last
// processed one, plus the newest mtime across all sources.
func (b *Bridge) changedSources() (map[findmy.Source]time.Time, time.Time) {
	changed := map[findmy.Source]time.Time{}
	var newest time.Time
	for _, src := range b.cfg.FindMy.Sources {
		fi, err := os.Stat(b.path(src))
		if err != nil {
			b.log.Warn("stat cache file", "file", b.path(src), "err", err)
			continue
		}
		mt := fi.ModTime()
		if mt.After(newest) {
			newest = mt
		}
		if !mt.Equal(b.mtimes[src]) {
			changed[src] = mt
		}
	}
	return changed, newest
}

// sync reads every source and publishes whatever differs from what was
// last published. Reading all sources (not just changed ones) keeps the
// removal logic simple: anything not seen in this pass is gone.
func (b *Bridge) sync() error {
	current, err := ReadTrackers(b.cfg.FindMy)
	if err != nil {
		return err
	}

	seen := map[string]bool{}
	for _, t := range current {
		seen[t.ID] = true
		if err := b.publishTracker(t); err != nil {
			return err
		}
	}

	for id, t := range b.trackers {
		if seen[id] {
			continue
		}
		b.log.Info("tracker removed", "name", t.Name, "id", id)
		for _, m := range hass.Removal(b.topics, t) {
			if err := b.pub.Publish(m); err != nil {
				return err
			}
		}
		delete(b.trackers, id)
		delete(b.discovery, id)
		delete(b.states, id)
	}
	return nil
}

func (b *Bridge) publishTracker(t findmy.Tracker) error {
	disc := hass.Discovery(b.topics, t, b.version)
	discKey := joinPayloads(disc)
	if !bytes.Equal(b.discovery[t.ID], discKey) {
		b.log.Info("publishing discovery", "name", t.Name, "id", t.ID)
		for _, m := range disc {
			if err := b.pub.Publish(m); err != nil {
				return err
			}
		}
		b.discovery[t.ID] = discKey
		delete(b.states, t.ID) // make sure state follows a fresh config
	}

	st := hass.StatePayload(b.topics, t)
	if !bytes.Equal(b.states[t.ID], st.Payload) {
		b.log.Debug("publishing state", "name", t.Name, "payload", string(st.Payload))
		if err := b.pub.Publish(st); err != nil {
			return err
		}
		b.states[t.ID] = st.Payload
	}
	b.trackers[t.ID] = t
	return nil
}

// restartIfStale kills and relaunches FindMy.app when it has stopped
// rewriting its cache (e.g. it got App-Napped while in the background).
func (b *Bridge) restartIfStale(newest time.Time) {
	limit := b.cfg.FindMy.RestartStaleAfter
	// Only ever restart an app that is running: if the user closed it (or
	// launch_app is "never"), it stays closed.
	if limit <= 0 || b.cfg.FindMy.LaunchApp == config.LaunchNever || newest.IsZero() || !b.appRunning {
		return
	}
	now := b.now()
	if now.Sub(newest) < limit || now.Sub(b.lastRestart) < limit {
		return
	}
	b.log.Warn("Find My data is stale; restarting FindMy.app",
		"last_update", newest.Format(time.RFC3339), "threshold", limit)
	b.lastRestart = now
	if err := b.app.Restart(); err != nil {
		b.log.Error("restart FindMy.app", "err", err)
	}
}

func (b *Bridge) path(src findmy.Source) string {
	return filepath.Join(b.cfg.FindMy.DataDir, src.FileName())
}

// ReadTrackers reads all configured sources and applies the name filters.
func ReadTrackers(cfg config.FindMy) ([]findmy.Tracker, error) {
	var out []findmy.Tracker
	for _, src := range cfg.Sources {
		ts, err := findmy.ReadFile(filepath.Join(cfg.DataDir, src.FileName()), src)
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			if cfg.Wanted(t.Name) {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

func joinPayloads(ms []hass.Message) []byte {
	var buf bytes.Buffer
	for _, m := range ms {
		buf.WriteString(m.Topic)
		buf.WriteByte(0)
		buf.Write(m.Payload)
		buf.WriteByte(0)
	}
	return buf.Bytes()
}
