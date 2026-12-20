// Package hass builds Home Assistant MQTT discovery and state payloads.
//
// Each Find My tracker becomes one HA device with:
//   - device_tracker (GPS, location via json_attributes_topic, so HA
//     computes zones itself)
//   - sensor "Last seen" (timestamp of the location fix)
//   - items:   sensor "Battery" (enum) + binary_sensor "Battery low"
//   - devices: sensor "Battery" (%)
//
// All entities share one retained JSON state topic per tracker.
package hass

import (
	"encoding/json"
	"maps"
	"time"

	"github.com/mcapra/homeassistant-airtag/internal/findmy"
)

const nodeID = "findmy"

// Message is a single MQTT publish. An empty Payload with Retain clears a
// retained message (used to remove discovery configs).
type Message struct {
	Topic   string
	Payload []byte
	Retain  bool
}

// Topics derives all topic names from the configured prefixes.
type Topics struct {
	DiscoveryPrefix string
	BaseTopic       string
}

func (t Topics) Availability() string   { return t.BaseTopic + "/status" }
func (t Topics) State(id string) string { return t.BaseTopic + "/" + id + "/state" }
func (t Topics) Config(component, objectID string) string {
	return t.DiscoveryPrefix + "/" + component + "/" + nodeID + "/" + objectID + "/config"
}

// entity is one HA entity attached to a tracker's device.
type entity struct {
	component string
	suffix    string // appended to the tracker ID for object/unique IDs
	extra     map[string]any
}

func entitiesFor(t findmy.Tracker) []entity {
	es := []entity{
		{component: "device_tracker", suffix: "", extra: map[string]any{
			"name":        nil, // use the device name
			"source_type": "gps",
		}},
		{component: "sensor", suffix: "_last_seen", extra: map[string]any{
			"name":            "Last seen",
			"device_class":    "timestamp",
			"value_template":  "{{ value_json.last_seen }}",
			"entity_category": "diagnostic",
		}},
	}
	if t.Source == findmy.SourceItems {
		es = append(es,
			entity{component: "sensor", suffix: "_battery", extra: map[string]any{
				"name":            "Battery",
				"device_class":    "enum",
				"options":         []string{"full", "medium", "low", "very_low", "unknown"},
				"value_template":  "{{ value_json.battery_status }}",
				"icon":            "mdi:battery",
				"entity_category": "diagnostic",
			}},
			entity{component: "binary_sensor", suffix: "_battery_low", extra: map[string]any{
				"name":            "Battery low",
				"device_class":    "battery",
				"value_template":  "{{ 'ON' if value_json.battery_status in ['low', 'very_low'] else 'OFF' }}",
				"entity_category": "diagnostic",
			}},
		)
	} else {
		es = append(es, entity{component: "sensor", suffix: "_battery", extra: map[string]any{
			"name":                "Battery",
			"device_class":        "battery",
			"unit_of_measurement": "%",
			"state_class":         "measurement",
			"value_template":      "{{ value_json.battery_level }}",
			"entity_category":     "diagnostic",
		}})
	}
	return es
}

// Discovery returns the retained discovery config messages for a tracker.
func Discovery(top Topics, t findmy.Tracker, version string) []Message {
	device := map[string]any{
		"identifiers":  []string{"findmy_" + t.ID},
		"name":         t.Name,
		"manufacturer": t.Manufacturer,
	}
	if t.Model != "" {
		device["model"] = t.Model
	}
	if t.Firmware != "" {
		device["sw_version"] = t.Firmware
	}
	if t.Serial != "" {
		device["serial_number"] = t.Serial
	}

	var out []Message
	for _, e := range entitiesFor(t) {
		cfg := map[string]any{
			"unique_id":          "findmy_" + t.ID + e.suffix,
			"availability_topic": top.Availability(),
			"device":             device,
			"origin": map[string]any{
				"name":        "findmy-mqtt",
				"sw_version":  version,
				"support_url": "https://github.com/mcapra/homeassistant-airtag",
			},
		}
		if e.component == "device_tracker" {
			cfg["json_attributes_topic"] = top.State(t.ID)
		} else {
			cfg["state_topic"] = top.State(t.ID)
		}
		maps.Copy(cfg, e.extra)
		payload, _ := json.Marshal(cfg)
		out = append(out, Message{Topic: top.Config(e.component, t.ID+e.suffix), Payload: payload, Retain: true})
	}
	return out
}

// Removal returns messages that delete a tracker's entities from HA.
func Removal(top Topics, t findmy.Tracker) []Message {
	var out []Message
	for _, e := range entitiesFor(t) {
		out = append(out, Message{Topic: top.Config(e.component, t.ID+e.suffix), Payload: nil, Retain: true})
	}
	out = append(out, Message{Topic: top.State(t.ID), Payload: nil, Retain: true})
	return out
}

// State is the JSON published to a tracker's state topic. It doubles as
// the device_tracker's attributes: latitude/longitude/gps_accuracy are the
// keys HA uses to place the tracker.
type State struct {
	Latitude     *float64 `json:"latitude,omitempty"`
	Longitude    *float64 `json:"longitude,omitempty"`
	GPSAccuracy  *float64 `json:"gps_accuracy,omitempty"`
	Altitude     *float64 `json:"altitude,omitempty"`
	PositionType string   `json:"position_type,omitempty"`
	IsOld        *bool    `json:"is_old,omitempty"`
	IsInaccurate *bool    `json:"is_inaccurate,omitempty"`
	LastSeen     *string  `json:"last_seen"` // RFC 3339; null renders as "None" => unknown
	Address      string   `json:"address,omitempty"`
	BatteryState string   `json:"battery_status,omitempty"`
	BatteryRaw   *int     `json:"battery_status_raw,omitempty"`
	BatteryLevel *float64 `json:"battery_level,omitempty"`
	Emoji        string   `json:"emoji,omitempty"`
	Source       string   `json:"source"`
}

// StatePayload builds the state message for a tracker.
func StatePayload(top Topics, t findmy.Tracker) Message {
	s := State{
		Address:      t.Address,
		BatteryState: t.BatteryStatus,
		BatteryLevel: t.BatteryLevel,
		Emoji:        t.Emoji,
		Source:       string(t.Source),
	}
	if t.BatteryRaw >= 0 {
		v := t.BatteryRaw
		s.BatteryRaw = &v
	}
	if l := t.Location; l != nil {
		s.Latitude, s.Longitude, s.GPSAccuracy, s.Altitude = &l.Latitude, &l.Longitude, &l.Accuracy, l.Altitude
		s.PositionType = l.PositionType
		s.IsOld, s.IsInaccurate = &l.IsOld, &l.IsInaccurate
		ts := l.Timestamp.UTC().Format(time.RFC3339)
		s.LastSeen = &ts
	}
	payload, _ := json.Marshal(s)
	return Message{Topic: top.State(t.ID), Payload: payload, Retain: true}
}
