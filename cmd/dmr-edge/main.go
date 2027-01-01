// dmr-edge runs on the hotspot: MMDVM modem, local dispatcher, web UI,
// optional uplink to a dmr-hub.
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
	"sixtopia.net/mmdvm-dmr/internal/edge"
	"sixtopia.net/mmdvm-dmr/internal/engine"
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
	dataDir := flag.String("data", app.Env("DMR_DATA_DIR", "/var/lib/dmr-edge"), "data directory")
	provision := flag.String("provision", app.Env("DMR_PROVISION_FILE", ""), "provisioning file to import once")
	vocPath := flag.String("vocoder", app.Env("DMR_VOCODER", "/usr/local/bin/dmr-vocoder"), "vocoder helper binary")
	httpAddr := flag.String("http", app.Env("DMR_HTTP_LISTEN", ":80"), "HTTP listen address (redirects to HTTPS)")
	httpsAddr := flag.String("https", app.Env("DMR_HTTPS_LISTEN", ":443"), "HTTPS listen address")
	plainOnly := flag.Bool("insecure-http", false, "serve plain HTTP only on -http (development)")
	defaultLogin := flag.Bool("default-login", app.Env("DMR_DEFAULT_LOGIN", "0") == "1",
		"create the factory login admin/admin when no account exists (must be changed at first login)")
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
	ring := sysutil.NewRing(2000)
	log := sysutil.NewLogger(ring, *debug)
	log.Info("dmr-edge starting", "version", version, "data", *dataDir)

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		log.Error("data dir", "err", err)
		os.Exit(1)
	}
	cfgPath := filepath.Join(*dataDir, "config.json")
	cfg, err := edge.LoadConfig(cfgPath)
	if err != nil {
		log.Error("config unreadable, using defaults", "err", err)
	}
	st, err := store.Open(*dataDir)
	if err != nil {
		log.Error("database", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	if *provision == "" {
		*provision = edge.ProvisionPath(*dataDir)
	}
	if edge.FileExists(*provision) {
		p, err := edge.ImportProvision(*provision, &cfg)
		if err != nil {
			log.Error("provisioning", "err", err)
		} else {
			if err := cfg.Validate(); err != nil {
				log.Error("provisioned config invalid", "err", err)
			}
			if err := edge.SaveConfig(cfgPath, cfg); err != nil {
				log.Error("save config", "err", err)
			}
			if p.Admin != nil && p.Admin.Username != "" && p.Admin.Password != "" {
				if err := st.PutUser(p.Admin.Username, p.Admin.Password, "admin"); err != nil {
					log.Error("provision admin", "err", err)
				}
			}
			log.Info("provisioning imported")
		}
	}

	// After provisioning, so a provisioned admin account takes precedence.
	if *defaultLogin {
		if err := st.EnsureDefaultLogin(); err != nil {
			log.Error("default login", "err", err)
		}
	}

	voc := vocoder.NewPool(vocoder.DefaultCommand(*vocPath), 3, log)
	eng := engine.New(edge.EngineConfig(cfg), st, voc, log)
	defer eng.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	node := edge.New(cfgPath, *dataDir, version, eng, cfg, log, ring, cancel)
	node.Start(ctx)

	h := web.New(eng, node, webui.FS(), log)
	ann := announce.New(eng, tts.Default(), *dataDir, node.AnnounceConfig, node.Callsign, log)
	h.SetAnnouncer(ann)
	go ann.Run(ctx)
	broker := mqtt.New(eng, ann, node.MQTTConfig, log)
	h.SetMQTT(broker.Status)
	mqttDone := make(chan struct{})
	go func() { broker.Run(ctx); close(mqttDone) }()
	go sysutil.Watchdog(ctx, node.Healthy)
	sysutil.Notify("READY=1")
	if *plainOnly {
		err = web.Run(ctx, h, *httpAddr, log)
	} else {
		tlsCfg, terr := sysutil.SelfSignedTLS(*dataDir, app.Hostnames())
		if terr != nil {
			log.Error("tls", "err", terr)
			os.Exit(1)
		}
		err = app.ServeHTTPS(ctx, h, *httpAddr, *httpsAddr, tlsCfg, log)
	}
	if err != nil {
		log.Error("web server", "err", err)
		os.Exit(1)
	}
	sysutil.Notify("STOPPING=1")
	select { // tell the broker that this node goes away
	case <-mqttDone:
	case <-time.After(3 * time.Second):
	}
}
