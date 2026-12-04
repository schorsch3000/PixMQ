// Command pixmq-relay bridges iDotMatrix displays between Bluetooth LE and
// MQTT. See DESIGN.md.
package main

import (
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/schorsch3000/PixMQ/internal/broker"
	"github.com/schorsch3000/PixMQ/internal/relay"
)

var version = "0.1.0-dev"

func main() {
	hostname, _ := os.Hostname()

	cfg := relay.Config{Version: version}
	flag.StringVar(&cfg.Broker, "broker", env("PIXMQ_BROKER", "tcp://localhost:1883"), "MQTT broker: host, host:port or URL (tcp://, ssl://, ws://, wss://)")
	flag.StringVar(&cfg.Username, "username", env("PIXMQ_USERNAME", ""), "MQTT user name")
	flag.StringVar(&cfg.Password, "password", env("PIXMQ_PASSWORD", ""), "MQTT password")
	flag.StringVar(&cfg.ID, "id", env("PIXMQ_RELAY_ID", hostname), "relay ID")
	flag.StringVar(&cfg.Prefix, "prefix", env("PIXMQ_PREFIX", "pixmq"), "topic prefix")
	flag.StringVar(&cfg.Adapter, "adapter", env("PIXMQ_ADAPTER", "hci0"), "Bluetooth adapter (Linux: hci0, hci1, ...; other systems use their only one)")
	flag.DurationVar(&cfg.ScanInterval, "scan-interval", 5*time.Minute, "how often to look for new displays while all known ones are connected")
	flag.DurationVar(&cfg.ScanDuration, "scan-duration", 5*time.Second, "length of one scan")
	debug := flag.Bool("debug", false, "debug logging")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	var err error
	if cfg.Broker, err = broker.URL(cfg.Broker); err != nil {
		log.Error("invalid broker", "err", err)
		os.Exit(2)
	}

	stop := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-signals
		close(stop)
	}()

	log.Info("starting", "version", version, "id", cfg.ID, "broker", cfg.Broker)
	if err := relay.New(cfg, log).Run(stop); err != nil {
		log.Error("relay failed", "err", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return fallback
}
