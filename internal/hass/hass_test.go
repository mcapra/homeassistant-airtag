package hass

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mcapra/homeassistant-airtag/internal/findmy"
)

var top = Topics{DiscoveryPrefix: "homeassistant", BaseTopic: "findmy"}

func TestDiscoveryDeviceTracker(t *testing.T) {
	tr := findmy.Tracker{ID: "item_abc", Source: findmy.SourceItems, Name: "Bag", Manufacturer: "Apple Inc.", Model: "AirTag"}
	msgs := Discovery(top, tr, "v1")
	if len(msgs) != 4 {
		t.Fatalf("want 4 entities for an item, got %d", len(msgs))
	}

	dt := msgs[0]
	if dt.Topic != "homeassistant/device_tracker/findmy/item_abc/config" || !dt.Retain {
		t.Fatalf("unexpected tracker topic %q", dt.Topic)
	}
	var cfg map[string]any
	if err := json.Unmarshal(dt.Payload, &cfg); err != nil {
		t.Fatal(err)
	}
	// Location must come from attributes, not a state topic, so that HA
	// computes zones from the coordinates.
	if cfg["json_attributes_topic"] != "findmy/item_abc/state" {
		t.Errorf("json_attributes_topic = %v", cfg["json_attributes_topic"])
	}
	if _, ok := cfg["state_topic"]; ok {
		t.Error("device_tracker must not have a state_topic")
	}
	if cfg["unique_id"] != "findmy_item_abc" || cfg["availability_topic"] != "findmy/status" {
		t.Errorf("unexpected ids: %v", cfg)
	}
}

func TestDiscoveryDeviceHasPercentBattery(t *testing.T) {
	tr := findmy.Tracker{ID: "device_x", Source: findmy.SourceDevices, Name: "Phone"}
	msgs := Discovery(top, tr, "v1")
	if len(msgs) != 3 {
		t.Fatalf("want 3 entities for a device, got %d", len(msgs))
	}
	if !strings.Contains(string(msgs[2].Payload), `"unit_of_measurement":"%"`) {
		t.Errorf("device battery should be a percentage: %s", msgs[2].Payload)
	}
}

func TestStatePayload(t *testing.T) {
	tr := findmy.Tracker{
		ID: "item_abc", Source: findmy.SourceItems, BatteryStatus: "full", BatteryRaw: 1,
		Location: &findmy.Location{Latitude: 1.5, Longitude: -2.5, Accuracy: 10, Timestamp: time.Unix(0, 0)},
	}
	got := string(StatePayload(top, tr).Payload)
	for _, want := range []string{`"latitude":1.5`, `"longitude":-2.5`, `"gps_accuracy":10`,
		`"last_seen":"1970-01-01T00:00:00Z"`, `"battery_status":"full"`, `"battery_status_raw":1`} {
		if !strings.Contains(got, want) {
			t.Errorf("state %s missing %s", got, want)
		}
	}

	// No fix: no coordinates, and last_seen is null (HA shows "unknown").
	tr.Location = nil
	got = string(StatePayload(top, tr).Payload)
	if strings.Contains(got, "latitude") || !strings.Contains(got, `"last_seen":null`) {
		t.Errorf("state without location = %s", got)
	}
}
