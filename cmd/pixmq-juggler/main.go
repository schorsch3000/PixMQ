// Command pixmq-juggler renders content and plays it on iDotMatrix displays
// through PixMQ relays. See DESIGN.md.
package main

import (
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // time zones for clocks on systems without zoneinfo (TZ variable)

	"github.com/schorsch3000/PixMQ/internal/broker"
	"github.com/schorsch3000/PixMQ/internal/juggler"
)

var version = "0.1.0-dev"

func main() {
	cfg := juggler.Config{Version: version}
	flag.StringVar(&cfg.Broker, "broker", env("PIXMQ_BROKER", "tcp://localhost:1883"), "MQTT broker: host, host:port or URL (tcp://, ssl://, ws://, wss://)")
	flag.StringVar(&cfg.Username, "username", env("PIXMQ_USERNAME", ""), "MQTT user name")
	flag.StringVar(&cfg.Password, "password", env("PIXMQ_PASSWORD", ""), "MQTT password")
	flag.StringVar(&cfg.Prefix, "prefix", env("PIXMQ_PREFIX", "pixmq"), "topic prefix")
	flag.BoolVar(&cfg.AllowFileURLs, "allow-file-urls", false, "allow file:// URLs for assets")
	flag.StringVar(&cfg.FileRoot, "file-root", env("PIXMQ_FILE_ROOT", ""), "file:// URLs are read below this directory (file:///assets/a.png: <dir>/assets/a.png); default /")
	flag.StringVar(&cfg.HAPrefix, "ha-prefix", env("PIXMQ_HA_PREFIX", "homeassistant"), "Home Assistant discovery prefix, empty to disable discovery")
	flag.StringVar(&cfg.HTTP, "http", env("PIXMQ_HTTP", ""), "listen address of the HTTP API, e.g. :8080; empty: no API")
	flag.StringVar(&cfg.HTTPToken, "http-token", env("PIXMQ_HTTP_TOKEN", ""), "if set, the HTTP API requires \"Authorization: Bearer <token>\"")
	flag.StringVar(&cfg.DataDir, "data", env("PIXMQ_DATA", ""), "data directory for uploaded images; empty: no uploads")
	flag.StringVar(&cfg.WebDir, "web-dir", env("PIXMQ_WEB_DIR", ""), "serve the web interface from this directory instead of the built-in one (for development)")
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

	log.Info("starting", "version", version, "broker", cfg.Broker)
	if err := juggler.New(cfg, log).Run(stop); err != nil {
		log.Error("juggler failed", "err", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return fallback
}
