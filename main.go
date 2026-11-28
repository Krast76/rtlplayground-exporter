// Command rtlplayground-exporter is a Prometheus exporter for switches running
// the RTLPlayground firmware.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	versioncollector "github.com/prometheus/client_golang/prometheus/collectors/version"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/common/version"

	"github.com/Krast76/rtlplayground-exporter/internal/collector"
	"github.com/Krast76/rtlplayground-exporter/internal/rtl"
)

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		d, err := time.ParseDuration(v)
		if err == nil {
			return d
		}
		fmt.Fprintf(os.Stderr, "invalid %s=%q: %v\n", key, v, err)
		os.Exit(2)
	}
	return def
}

func main() {
	var (
		listen       = flag.String("web.listen-address", env("RTL_LISTEN_ADDRESS", ":9877"), "Address to listen on. Env: RTL_LISTEN_ADDRESS")
		metricsPath  = flag.String("web.telemetry-path", env("RTL_TELEMETRY_PATH", "/metrics"), "Path under which to expose metrics. Env: RTL_TELEMETRY_PATH")
		target       = flag.String("rtl.target", env("RTL_TARGET", ""), "Switch address (host, host:port or URL). Env: RTL_TARGET")
		passwordFile = flag.String("rtl.password-file", env("RTL_PASSWORD_FILE", ""), "File containing the switch password. Env: RTL_PASSWORD_FILE")
		timeout      = flag.Duration("rtl.timeout", envDuration("RTL_TIMEOUT", 30*time.Second), "Timeout for a whole scrape of the switch. Env: RTL_TIMEOUT")
		reqTimeout   = flag.Duration("rtl.request-timeout", envDuration("RTL_REQUEST_TIMEOUT", 5*time.Second), "Timeout for a single HTTP request to the switch. Env: RTL_REQUEST_TIMEOUT")
		logLevel     = flag.String("log.level", env("RTL_LOG_LEVEL", "info"), "Log level: debug, info, warn, error. Env: RTL_LOG_LEVEL")
		showVersion  = flag.Bool("version", false, "Print version and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Print("rtlplayground-exporter"))
		return
	}

	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*logLevel)); err != nil {
		fmt.Fprintf(os.Stderr, "invalid log level %q\n", *logLevel)
		os.Exit(2)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))

	if *target == "" {
		logger.Error("no switch configured: set --rtl.target or RTL_TARGET")
		os.Exit(2)
	}
	password := os.Getenv("RTL_PASSWORD")
	if *passwordFile != "" {
		b, err := os.ReadFile(*passwordFile)
		if err != nil {
			logger.Error("cannot read password file", "err", err)
			os.Exit(2)
		}
		password = strings.TrimRight(string(b), "\r\n")
	}
	if password == "" {
		logger.Error("no password configured: set RTL_PASSWORD or --rtl.password-file")
		os.Exit(2)
	}

	client, err := rtl.NewClient(*target, password, *reqTimeout)
	if err != nil {
		logger.Error("invalid target", "err", err)
		os.Exit(2)
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collector.New(client, *timeout, logger),
		versioncollector.NewCollector("rtlplayground_exporter"),
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	mux := http.NewServeMux()
	mux.Handle(*metricsPath, promhttp.HandlerFor(reg, promhttp.HandlerOpts{ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError)}))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<html><head><title>RTLPlayground Exporter</title></head><body>
<h1>RTLPlayground Exporter</h1><p>Target: %s</p><p><a href="%s">Metrics</a></p></body></html>`,
			client.Target(), *metricsPath)
	})

	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()

	logger.Info("starting rtlplayground-exporter", "version", version.Version, "listen", *listen, "target", client.Target())
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server failed", "err", err)
		os.Exit(1)
	}
}
