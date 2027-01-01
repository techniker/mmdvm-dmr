// dmr-hub is the central node: Homebrew master for many hotspots, dispatcher
// console, recordings and dashboards. Run it behind a TLS reverse proxy.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/announce"
	"sixtopia.net/mmdvm-dmr/internal/app"
	"sixtopia.net/mmdvm-dmr/internal/engine"
	"sixtopia.net/mmdvm-dmr/internal/hub"
	"sixtopia.net/mmdvm-dmr/internal/mqtt"
	"sixtopia.net/mmdvm-dmr/internal/store"
	"sixtopia.net/mmdvm-dmr/internal/sysutil"
	"sixtopia.net/mmdvm-dmr/internal/tts"
	"sixtopia.net/mmdvm-dmr/internal/vocoder"
	"sixtopia.net/mmdvm-dmr/internal/web"
	webui "sixtopia.net/mmdvm-dmr/web"
)

var version = "dev"

func main() {
	dataDir := flag.String("data", app.Env("DMR_DATA_DIR", "/var/lib/dmr-hub"), "data directory")
	vocPath := flag.String("vocoder", app.Env("DMR_VOCODER", "/usr/local/bin/dmr-vocoder"), "vocoder helper binary")
	httpAddr := flag.String("http", app.Env("DMR_HTTP_LISTEN", ":8080"), "HTTP listen address")
	hbAddr := flag.String("homebrew", app.Env("DMR_HOMEBREW_LISTEN", ""), "Homebrew UDP listen address (overrides config)")
	vocMax := flag.Int("vocoder-max", 8, "maximum concurrent vocoder streams")
	proxies := flag.String("trusted-proxies", app.Env("DMR_TRUSTED_PROXIES", ""), "addresses or networks of reverse proxies that set X-Real-IP, comma-separated")
	debug := flag.Bool("debug", false, "debug logging")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	web.Version = version
	if err := web.SetTrustedProxies(*proxies); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ring := sysutil.NewRing(5000)
	log := sysutil.NewLogger(ring, *debug)
	log.Info("dmr-hub starting", "version", version, "data", *dataDir)
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		log.Error("data dir", "err", err)
		os.Exit(1)
	}
	cfgPath := filepath.Join(*dataDir, "config.json")
	cfg, err := hub.LoadConfig(cfgPath)
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}
	if *hbAddr != "" {
		cfg.Homebrew.Listen = *hbAddr
	}
	st, err := store.Open(*dataDir)
	if err != nil {
		log.Error("database", "err", err)
		os.Exit(1)
	}
	defer st.Close()
	voc := vocoder.NewPool(vocoder.DefaultCommand(*vocPath), *vocMax, log)
	eng := engine.New(hub.EngineConfig(cfg), st, voc, log)
	defer eng.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	node := hub.New(cfgPath, *dataDir, version, eng, cfg, log, ring, cancel)
	if err := node.Start(ctx); err != nil {
		log.Error("homebrew listen", "err", err)
		os.Exit(1)
	}
	h := web.New(eng, node, webui.FS(), log)
	if code := h.SetupCode(); code != "" {
		log.Warn("no account yet: open the web interface and create one with this setup code", "code", code)
	}
	ann := announce.New(eng, tts.Default(), *dataDir, node.AnnounceConfig, node.Callsign, log)
	h.SetAnnouncer(ann)
	go ann.Run(ctx)
	broker := mqtt.New(eng, ann, node.MQTTConfig, log)
	h.SetMQTT(broker.Status)
	mqttDone := make(chan struct{})
	go func() { broker.Run(ctx); close(mqttDone) }()
	sysutil.Notify("READY=1")
	if err := web.Run(ctx, h, *httpAddr, log); err != nil {
		log.Error("web server", "err", err)
		os.Exit(1)
	}
	select { // tell the broker that this node goes away
	case <-mqttDone:
	case <-time.After(3 * time.Second):
	}
}
