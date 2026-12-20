// Command findmy-mqtt publishes AirTag (and optionally Apple device)
// locations from a macOS Find My cache to Home Assistant via MQTT discovery.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/mcapra/homeassistant-airtag/internal/app"
	"github.com/mcapra/homeassistant-airtag/internal/config"
	"github.com/mcapra/homeassistant-airtag/internal/hass"
	"github.com/mcapra/homeassistant-airtag/internal/mqttpub"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	configPath := flag.String("config", "", "path to config.yaml (optional; defaults are used otherwise)")
	dump := flag.Bool("dump", false, "print the parsed trackers as JSON and exit (no MQTT)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(2)
	}
	log := newLogger(cfg.LogLevel)

	if *dump {
		if err := dumpTrackers(cfg); err != nil {
			log.Error("dump", "err", err)
			os.Exit(1)
		}
		return
	}

	if cfg.MQTT.Broker == "" {
		fmt.Fprintln(os.Stderr, "config: mqtt.broker is required (e.g. tcp://192.168.1.10:1883)")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The bridge publishes through the client, and the client tells the
	// bridge to republish everything whenever it (re)connects. The bridge
	// only publishes from Run, which starts after client is assigned.
	var client *mqttpub.Client
	pub := publishFunc(func(m hass.Message) error { return client.Publish(m) })
	bridge := app.New(cfg, pub, app.MacFindMy{}, version, log)
	client = mqttpub.Connect(cfg.MQTT, bridge.Topics().Availability(), log, bridge.Resync)
	defer client.Close()

	log.Info("findmy-mqtt starting", "version", version, "data_dir", cfg.FindMy.DataDir,
		"sources", cfg.FindMy.Sources, "poll_interval", cfg.FindMy.PollInterval)
	bridge.Run(ctx)
	log.Info("shutting down")
}

// publishFunc adapts a function to the app.Publisher interface.
type publishFunc func(hass.Message) error

func (f publishFunc) Publish(m hass.Message) error { return f(m) }

// dumpTrackers prints what would be published, for checking the parser
// against a real cache without touching MQTT.
func dumpTrackers(cfg config.Config) error {
	trackers, err := app.ReadTrackers(cfg.FindMy)
	if err != nil {
		return err
	}
	topics := hass.Topics{DiscoveryPrefix: cfg.MQTT.DiscoveryPrefix, BaseTopic: cfg.MQTT.BaseTopic}
	type entry struct {
		Name  string          `json:"name"`
		ID    string          `json:"id"`
		Model string          `json:"model"`
		State json.RawMessage `json:"state"`
	}
	out := make([]entry, 0, len(trackers))
	for _, t := range trackers {
		out = append(out, entry{t.Name, t.ID, t.Model, hass.StatePayload(topics, t).Payload})
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(out)
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}
