// Package findmy parses the unencrypted Find My cache files written by
// FindMy.app on macOS 14.3 and earlier
// (~/Library/Caches/com.apple.findmy.fmipcore/{Items,Devices}.data).
package findmy

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// Source identifies which cache file a tracker came from.
type Source string

const (
	SourceItems   Source = "items"   // Items.data: AirTags, AirPods, Find My network accessories
	SourceDevices Source = "devices" // Devices.data: iPhones, iPads, Macs, Watches
)

// FileName returns the cache file name for a source.
func (s Source) FileName() string {
	switch s {
	case SourceItems:
		return "Items.data"
	case SourceDevices:
		return "Devices.data"
	}
	return ""
}

// Location is a normalized position fix.
type Location struct {
	Latitude     float64   `json:"latitude"`
	Longitude    float64   `json:"longitude"`
	Accuracy     float64   `json:"gps_accuracy"`
	Altitude     *float64  `json:"altitude,omitempty"` // nil when unknown
	Timestamp    time.Time `json:"timestamp"`
	PositionType string    `json:"position_type,omitempty"`
	IsOld        bool      `json:"is_old"`
	IsInaccurate bool      `json:"is_inaccurate"`
}

// Tracker is a normalized Find My item or device.
type Tracker struct {
	ID            string    // stable, MQTT/HA-safe identifier
	Source        Source    //
	Name          string    //
	Emoji         string    // item role emoji, if any
	Model         string    //
	Manufacturer  string    //
	Serial        string    //
	Firmware      string    //
	Location      *Location // nil if Find My has no fix
	Address       string    // reverse-geocoded address of the fix, if any
	BatteryStatus string    // human label, e.g. "full", "low"
	BatteryRaw    int       // raw batteryStatus from Items.data (-1 if n/a)
	BatteryLevel  *float64  // percent 0-100, devices only
}

// rawLocation mirrors the location objects in both cache files.
type rawLocation struct {
	Latitude           *float64 `json:"latitude"`
	Longitude          *float64 `json:"longitude"`
	HorizontalAccuracy float64  `json:"horizontalAccuracy"`
	Altitude           float64  `json:"altitude"`
	TimeStamp          float64  `json:"timeStamp"` // epoch milliseconds
	PositionType       string   `json:"positionType"`
	IsOld              bool     `json:"isOld"`
	IsInaccurate       bool     `json:"isInaccurate"`
}

func (r *rawLocation) normalize() *Location {
	if r == nil || r.Latitude == nil || r.Longitude == nil {
		return nil
	}
	l := &Location{
		Latitude:     *r.Latitude,
		Longitude:    *r.Longitude,
		Accuracy:     r.HorizontalAccuracy,
		Timestamp:    time.UnixMilli(int64(r.TimeStamp)).UTC(),
		PositionType: r.PositionType,
		IsOld:        r.IsOld,
		IsInaccurate: r.IsInaccurate,
	}
	// Find My reports -1 when it has no altitude (always, for items).
	if r.Altitude != -1 {
		alt := r.Altitude
		l.Altitude = &alt
	}
	return l
}

type rawAddress struct {
	MapItemFullAddress    string   `json:"mapItemFullAddress"`
	FormattedAddressLines []string `json:"formattedAddressLines"`
}

func (a *rawAddress) String() string {
	if a == nil {
		return ""
	}
	if a.MapItemFullAddress != "" {
		return a.MapItemFullAddress
	}
	return strings.Join(a.FormattedAddressLines, ", ")
}

type rawItem struct {
	Identifier    string `json:"identifier"`
	Name          string `json:"name"`
	SerialNumber  string `json:"serialNumber"`
	SystemVersion string `json:"systemVersion"`
	BatteryStatus *int   `json:"batteryStatus"`
	Role          *struct {
		Name  string `json:"name"`
		Emoji string `json:"emoji"`
	} `json:"role"`
	ProductType *struct {
		Type               string `json:"type"`
		ProductInformation *struct {
			ModelName        string `json:"modelName"`
			ManufacturerName string `json:"manufacturerName"`
		} `json:"productInformation"`
	} `json:"productType"`
	Location             *rawLocation `json:"location"`
	CrowdSourcedLocation *rawLocation `json:"crowdSourcedLocation"`
	Address              *rawAddress  `json:"address"`
}

type rawDevice struct {
	ID                string       `json:"id"`
	Name              string       `json:"name"`
	DeviceDisplayName string       `json:"deviceDisplayName"`
	ModelDisplayName  string       `json:"modelDisplayName"`
	BatteryLevel      *float64     `json:"batteryLevel"` // 0.0-1.0
	BatteryStatus     string       `json:"batteryStatus"`
	Location          *rawLocation `json:"location"`
	Address           *rawAddress  `json:"address"`
}

// knownProductTypes names hardware codes that Find My reports without a
// human-readable modelName (AirTags have no productInformation).
var knownProductTypes = map[string]string{
	"b389": "AirTag",
}

// itemBatteryLabels maps Items.data batteryStatus values to labels. These
// are community-derived, not documented by Apple; unknown values are
// reported as "unknown".
var itemBatteryLabels = map[int]string{
	0: "unknown",
	1: "full",
	2: "medium",
	3: "low",
	4: "very_low",
}

// ReadFile reads and parses one cache file.
func ReadFile(path string, src Source) ([]Tracker, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data, src)
}

// Parse parses the contents of a cache file.
func Parse(data []byte, src Source) ([]Tracker, error) {
	switch src {
	case SourceItems:
		var raw []rawItem
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("parse %s: %w", src.FileName(), err)
		}
		out := make([]Tracker, 0, len(raw))
		for _, r := range raw {
			if r.Identifier == "" {
				continue
			}
			out = append(out, r.normalize())
		}
		return out, nil
	case SourceDevices:
		var raw []rawDevice
		if err := json.Unmarshal(data, &raw); err != nil {
			return nil, fmt.Errorf("parse %s: %w", src.FileName(), err)
		}
		out := make([]Tracker, 0, len(raw))
		for _, r := range raw {
			if r.ID == "" {
				continue
			}
			out = append(out, r.normalize())
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown source %q", src)
}

func (r rawItem) normalize() Tracker {
	t := Tracker{
		ID:         "item_" + safeID(r.Identifier),
		Source:     SourceItems,
		Name:       r.Name,
		Serial:     r.SerialNumber,
		Firmware:   r.SystemVersion,
		Address:    r.Address.String(),
		BatteryRaw: -1,
	}
	if r.Role != nil {
		t.Emoji = r.Role.Emoji
	}
	if r.ProductType != nil && r.ProductType.ProductInformation != nil {
		t.Model = r.ProductType.ProductInformation.ModelName
		t.Manufacturer = r.ProductType.ProductInformation.ManufacturerName
	}
	if t.Model == "" && r.ProductType != nil {
		t.Model = r.ProductType.Type
		if name, ok := knownProductTypes[t.Model]; ok {
			t.Model = name
		}
	}
	if t.Manufacturer == "" {
		t.Manufacturer = "Apple"
	}
	if r.BatteryStatus != nil {
		t.BatteryRaw = *r.BatteryStatus
		if l, ok := itemBatteryLabels[*r.BatteryStatus]; ok {
			t.BatteryStatus = l
		} else {
			t.BatteryStatus = "unknown"
		}
	}
	// Prefer whichever fix is newer.
	a, b := r.Location.normalize(), r.CrowdSourcedLocation.normalize()
	switch {
	case a == nil:
		t.Location = b
	case b == nil:
		t.Location = a
	case b.Timestamp.After(a.Timestamp):
		t.Location = b
	default:
		t.Location = a
	}
	return t
}

func (r rawDevice) normalize() Tracker {
	t := Tracker{
		ID:            "device_" + safeID(r.ID),
		Source:        SourceDevices,
		Name:          r.Name,
		Model:         r.DeviceDisplayName,
		Manufacturer:  "Apple",
		Address:       r.Address.String(),
		Location:      r.Location.normalize(),
		BatteryStatus: strings.ToLower(r.BatteryStatus),
		BatteryRaw:    -1,
	}
	if t.Model == "" {
		t.Model = r.ModelDisplayName
	}
	if r.BatteryLevel != nil && *r.BatteryLevel >= 0 {
		pct := float64(int(*r.BatteryLevel*100 + 0.5))
		t.BatteryLevel = &pct
	}
	return t
}

var unsafeChars = regexp.MustCompile(`[^a-z0-9_-]+`)

// safeID turns an Apple identifier into something usable in MQTT topics and
// HA unique IDs. UUIDs are kept readable; anything else is hashed.
func safeID(id string) string {
	s := strings.ToLower(id)
	if len(s) <= 40 && !unsafeChars.MatchString(s) {
		return s
	}
	sum := sha1.Sum([]byte(id))
	return hex.EncodeToString(sum[:8])
}
