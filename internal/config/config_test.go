package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcapra/homeassistant-airtag/internal/findmy"
)

// The shipped example must stay loadable (KnownFields rejects typos and
// stale keys) and must document the real defaults.
func TestExampleConfig(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	d := Default()
	if c.FindMy.PollInterval != d.FindMy.PollInterval ||
		c.FindMy.RestartStaleAfter != d.FindMy.RestartStaleAfter ||
		c.FindMy.LaunchApp != d.FindMy.LaunchApp ||
		len(c.FindMy.Sources) != 1 || c.FindMy.Sources[0] != findmy.SourceItems ||
		c.MQTT.DiscoveryPrefix != d.MQTT.DiscoveryPrefix || c.MQTT.BaseTopic != d.MQTT.BaseTopic {
		t.Errorf("example config does not match defaults:\n%+v\n%+v", c, d)
	}
}

func TestLoadRejectsUnknownKeysAndSources(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "c.yaml")
		os.WriteFile(p, []byte(s), 0o600)
		return p
	}
	if _, err := Load(write("mqtt:\n  brokr: x\n")); err == nil {
		t.Error("expected error for misspelled key")
	}
	if _, err := Load(write("findmy:\n  sources: [airtags]\n")); err == nil {
		t.Error("expected error for unknown source")
	}
	if _, err := Load(write("findmy:\n  launch_app: sometimes\n")); err == nil {
		t.Error("expected error for unknown launch_app")
	}
	c, err := Load(write("findmy:\n  poll_interval: 1m\n  sources: [items, devices]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.FindMy.PollInterval != time.Minute || len(c.FindMy.Sources) != 2 {
		t.Errorf("got %+v", c.FindMy)
	}
}

func TestPasswordFromEnv(t *testing.T) {
	t.Setenv("FINDMY_MQTT_PASSWORD", "s3cret")
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if c.MQTT.Password != "s3cret" {
		t.Errorf("password = %q", c.MQTT.Password)
	}
}

func TestWanted(t *testing.T) {
	f := FindMy{Exclude: []string{"left bud"}}
	if f.Wanted("Left Bud") || !f.Wanted("Backpack") {
		t.Error("exclude filter")
	}
	f = FindMy{Include: []string{"Matt's Backpack"}}
	if !f.Wanted("Matt’s Backpack") { // curly apostrophe, as Find My writes it
		t.Error("include should treat ’ and ' alike")
	}
	if f.Wanted("Accord") {
		t.Error("include should exclude unlisted names")
	}
}
