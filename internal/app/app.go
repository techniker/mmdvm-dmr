// Package app holds start-up helpers shared by both binaries.
package app

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	stdlog "log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// Env returns an environment variable or a default.
func Env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// ServeHTTPS serves h on TLS and redirects plain HTTP to HTTPS.
func ServeHTTPS(ctx context.Context, h http.Handler, httpAddr, httpsAddr string, cfg *tls.Config, log *slog.Logger) error {
	redirect := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if hh, _, err := net.SplitHostPort(host); err == nil {
			host = hh
		}
		_, port, _ := net.SplitHostPort(httpsAddr)
		if port != "" && port != "443" {
			host = net.JoinHostPort(host, port)
		}
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusMovedPermanently)
	})
	plain := &http.Server{Addr: httpAddr, Handler: redirect, ReadHeaderTimeout: 10 * time.Second}
	secure := &http.Server{Addr: httpsAddr, Handler: h, TLSConfig: cfg, ReadHeaderTimeout: 10 * time.Second,
		// Browsers rejecting the self-signed certificate produce handshake
		// errors on every visit; they are not worth logging.
		ErrorLog: stdlog.New(io.Discard, "", 0)}
	go func() {
		<-ctx.Done()
		sc, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = plain.Shutdown(sc)
		_ = secure.Shutdown(sc)
	}()
	go func() {
		if err := plain.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn("http redirect listener", "err", err)
		}
	}()
	log.Info("https listening", "addr", httpsAddr, "redirect", httpAddr)
	err := secure.ListenAndServeTLS("", "")
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Hostnames lists names for the self-signed certificate.
func Hostnames() []string {
	hosts := []string{"dmr-edge.local", "localhost", "192.168.4.1", "127.0.0.1"}
	if h, err := os.Hostname(); err == nil && h != "" {
		hosts = append([]string{strings.ToLower(h) + ".local", strings.ToLower(h)}, hosts...)
	}
	return hosts
}
