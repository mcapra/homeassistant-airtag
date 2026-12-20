// Package config loads the bridge's YAML configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mcapra/homeassistant-airtag/internal/findmy"
)

type Config struct {
	MQTT     MQTT   `yaml:"mqtt"`
	FindMy   FindMy `yaml:"findmy"`
	LogLevel string `yaml:"log_level"`
}

type MQTT struct {
	Broker          string `yaml:"broker"` // e.g. tcp://192.168.1.10:1883
	Username        string `yaml:"username"`
	Password        string `yaml:"password"` // or env FINDMY_MQTT_PASSWORD
	ClientID        string `yaml:"client_id"`
	DiscoveryPrefix string `yaml:"discovery_prefix"`
	BaseTopic       string `yaml:"base_topic"`
}

type FindMy struct {
	DataDir      string          `yaml:"data_dir"`
	Sources      []findmy.Source `yaml:"sources"`
	PollInterval time.Duration   `yaml:"poll_interval"`
	// LaunchApp controls when the bridge opens FindMy.app, which only
	// writes the cache files while it is open. See LaunchOnce etc.
	LaunchApp LaunchMode `yaml:"launch_app"`
	// RestartStaleAfter force-restarts FindMy.app when none of the watched
	// files has changed for this long. 0 disables.
	RestartStaleAfter time.Duration `yaml:"restart_stale_after"`
	// Include/Exclude filter trackers by name (case-insensitive). An empty
	// include list means everything.
	Include []string `yaml:"include"`
	Exclude []string `yaml:"exclude"`
}

// LaunchMode is the findmy.launch_app setting.
type LaunchMode string

const (
	// LaunchOnce opens FindMy.app when the bridge starts if it isn't
	// running, then leaves it alone: if the user quits it, it stays closed.
	LaunchOnce LaunchMode = "once"
	// LaunchAlways reopens FindMy.app whenever it isn't running.
	LaunchAlways LaunchMode = "always"
	// LaunchNever never opens FindMy.app; the user manages it.
	LaunchNever LaunchMode = "never"
)

func Default() Config {
	return Config{
		MQTT: MQTT{
			ClientID:        "findmy-mqtt",
			DiscoveryPrefix: "homeassistant",
			BaseTopic:       "findmy",
		},
		FindMy: FindMy{
			DataDir:           "~/Library/Caches/com.apple.findmy.fmipcore",
			Sources:           []findmy.Source{findmy.SourceItems},
			PollInterval:      30 * time.Second,
			LaunchApp:         LaunchOnce,
			RestartStaleAfter: 15 * time.Minute,
		},
		LogLevel: "info",
	}
}

// Load reads path (if non-empty) over the defaults, applies environment
// overrides and validates the result.
func Load(path string) (Config, error) {
	c := Default()
	if path != "" {
		data, err := os.ReadFile(expandHome(path))
		if err != nil {
			return c, err
		}
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil {
			return c, fmt.Errorf("%s: %w", path, err)
		}
	}
	if pw, ok := os.LookupEnv("FINDMY_MQTT_PASSWORD"); ok {
		c.MQTT.Password = pw
	}
	c.FindMy.DataDir = expandHome(c.FindMy.DataDir)
	return c, c.validate()
}

func (c Config) validate() error {
	if c.FindMy.PollInterval < time.Second {
		return fmt.Errorf("findmy.poll_interval must be at least 1s")
	}
	if len(c.FindMy.Sources) == 0 {
		return fmt.Errorf("findmy.sources must list at least one of: items, devices")
	}
	for _, s := range c.FindMy.Sources {
		if s.FileName() == "" {
			return fmt.Errorf("findmy.sources: unknown source %q (want items or devices)", s)
		}
	}
	switch c.FindMy.LaunchApp {
	case LaunchOnce, LaunchAlways, LaunchNever:
	default:
		return fmt.Errorf("findmy.launch_app: unknown value %q (want once, always or never)", c.FindMy.LaunchApp)
	}
	if c.MQTT.BaseTopic == "" || c.MQTT.DiscoveryPrefix == "" {
		return fmt.Errorf("mqtt.base_topic and mqtt.discovery_prefix must not be empty")
	}
	return nil
}

// Wanted reports whether a tracker with this name passes the filters.
func (f FindMy) Wanted(name string) bool {
	for _, e := range f.Exclude {
		if sameName(e, name) {
			return false
		}
	}
	if len(f.Include) == 0 {
		return true
	}
	for _, i := range f.Include {
		if sameName(i, name) {
			return true
		}
	}
	return false
}

// sameName compares names case-insensitively, treating curly and straight
// apostrophes alike (Find My uses ’ in names like "Matt’s Backpack").
func sameName(a, b string) bool {
	r := strings.NewReplacer("’", "'", "‘", "'")
	return strings.EqualFold(strings.TrimSpace(r.Replace(a)), strings.TrimSpace(r.Replace(b)))
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
