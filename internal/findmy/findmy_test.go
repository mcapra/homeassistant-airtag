package findmy

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseItems(t *testing.T) {
	ts, err := ReadFile(filepath.Join("testdata", "Items.data"), SourceItems)
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 {
		t.Fatalf("want 2 trackers, got %d", len(ts))
	}

	tag := ts[0]
	if tag.ID != "item_0a1b2c3d-0000-4000-8000-000000000001" {
		t.Errorf("ID = %q", tag.ID)
	}
	if tag.Name != "Test Carry-on" || tag.Model != "AirTag" || tag.Emoji != "🧳" {
		t.Errorf("unexpected metadata: %+v", tag)
	}
	if tag.BatteryStatus != "full" || tag.BatteryRaw != 1 {
		t.Errorf("battery = %q/%d", tag.BatteryStatus, tag.BatteryRaw)
	}
	// crowdSourcedLocation is newer than location, so it wins.
	if tag.Location == nil || tag.Location.Latitude != 45.0 || tag.Location.Accuracy != 20 {
		t.Errorf("location = %+v", tag.Location)
	}
	if !tag.Location.Timestamp.Equal(time.UnixMilli(1766190000000)) {
		t.Errorf("timestamp = %v", tag.Location.Timestamp)
	}
	if tag.Location.Altitude != nil {
		t.Errorf("altitude -1 should be treated as unknown, got %v", *tag.Location.Altitude)
	}
	if tag.Address != "1 Test St, Testville, MN  55000" {
		t.Errorf("address = %q", tag.Address)
	}

	bud := ts[1]
	if bud.Location != nil {
		t.Errorf("bud should have no location, got %+v", bud.Location)
	}
	if bud.BatteryStatus != "low" || bud.Model != "b688" || bud.Manufacturer != "Apple" {
		t.Errorf("bud = %+v", bud)
	}
}

func TestParseDevices(t *testing.T) {
	ts, err := ReadFile(filepath.Join("testdata", "Devices.data"), SourceDevices)
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 {
		t.Fatalf("want 1 tracker, got %d", len(ts))
	}
	d := ts[0]
	if d.ID != "device_"+safeID("abc/DEF+ghi123==") || len(d.ID) != len("device_")+16 {
		t.Errorf("ID = %q", d.ID)
	}
	if d.BatteryLevel == nil || *d.BatteryLevel != 88 {
		t.Errorf("battery level = %v", d.BatteryLevel)
	}
	if d.Location.Altitude == nil || *d.Location.Altitude != 250 {
		t.Errorf("device altitude = %v", d.Location.Altitude)
	}
	if d.Model != "iPhone 15" || d.Location == nil || d.Location.Latitude != 44.1 {
		t.Errorf("device = %+v", d)
	}
}

func TestParseGarbage(t *testing.T) {
	if _, err := Parse([]byte(`[{"identifier":`), SourceItems); err == nil {
		t.Fatal("expected error on truncated JSON")
	}
}
