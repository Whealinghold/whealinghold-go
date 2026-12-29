package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/errreport"
	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

const heartbeat = 2 * time.Second

// version is the driver version shown by -banner; a release build can set it with -ldflags "-X main.version=1.2.3".
var version = "dev"

// The store worker queues this many saves and loads, and gives each database call this long.
const (
	storeQueue   = 1024
	storeTimeout = 5 * time.Second
)

// dbLabel is the database URL made safe to log: a SQLite path is shown as is; anything
// else (a Postgres URL can hold a password) shows only its scheme.
func dbLabel(u string) string {
	if strings.HasPrefix(u, "sqlite:") {
		return u
	}
	scheme, _, _ := strings.Cut(u, ":")
	return scheme + ":(hidden)"
}

func main() {
	// Settings: a flag wins over its environment variable, which wins over the default.
	addr := flag.String("addr", env("LISTEN_ADDR", ":4000"), "listen address (LISTEN_ADDR)")
	readerFlag := flag.String("reader", env("READER_POLICY", "auto"),
		"what to do when a client says it uses a screen reader: auto, hint or ignore (READER_POLICY)")
	timeoutFlag := flag.String("timeout", env("APPLY_TIMEOUT", "1s"),
		"wall-clock limit for one run of lib code, such as a command or a call_out, e.g. 500ms or 2s (APPLY_TIMEOUT)")
	memoryFlag := flag.Int64("memory", int64(envInt("APPLY_MEMORY", 256)),
		"most memory one run of lib code may add, in MiB, from 16 to 16384 (APPLY_MEMORY)")
	heapFlag := flag.Int64("heap", int64(envInt("HEAP_LIMIT", 1024)),
		"most memory the whole driver may hold while lib code runs, in MiB, from 64 to 262144 (HEAP_LIMIT)")
	dbFlag := flag.String("db", env("DATABASE_URL", "sqlite:whealinghold.db"),
		"where saved data lives: sqlite:PATH (DATABASE_URL)")
	bannerFlag := flag.Bool("banner", envBool("DRIVER_BANNER"), "show the driver name, version and detected client features on connect (DRIVER_BANNER)")
	tlsAddr := flag.String("tls-addr", env("TLS_ADDR", ""), "listen address for telnet over TLS, e.g. :4443; empty means off (TLS_ADDR)")
	tlsCert := flag.String("tls-cert", env("TLS_CERT", ""), "PEM certificate file, needed with -tls-addr (TLS_CERT)")
	tlsKey := flag.String("tls-key", env("TLS_KEY", ""), "PEM private key file, needed with -tls-addr (TLS_KEY)")
	maxConn := flag.Int("max-conn-per-ip", envInt("MAX_CONN_PER_IP", 0),
		"most connections open at once from one address, over all ports; 0 means no limit (MAX_CONN_PER_IP)")
	slowFlag := flag.String("slow-apply", env("SLOW_APPLY", "0"),
		"log lib applies that take at least this long, e.g. 100ms; 0 means off (SLOW_APPLY)")
	rateFlag := flag.Float64("input-rate", envFloat("INPUT_RATE", 10),
		"most lines a client may send per second, kept over time; 0 means no limit (INPUT_RATE)")
	burstFlag := flag.Int("input-burst", envInt("INPUT_BURST", 30),
		"most lines a client may send at once before -input-rate applies (INPUT_BURST)")
	idleFlag := flag.String("idle-timeout", env("IDLE_TIMEOUT", "0"),
		"drop a client that sends no input for this long, e.g. 30m; 0 means never; the lib can change it per client (IDLE_TIMEOUT)")
	countFlag := flag.String("shutdown-countdown", env("SHUTDOWN_COUNTDOWN", "10s"),
		"how long a stop after SIGINT or SIGTERM waits, so the lib can warn players, from 0 to 1h; a second signal stops at once (SHUTDOWN_COUNTDOWN)")
	metricsAddr := flag.String("metrics-addr", env("METRICS_ADDR", ""),
		"serve /metrics and /healthz on this address, e.g. :9100 (an empty host means 127.0.0.1); empty means off (METRICS_ADDR)")
	trackerDSN := flag.String("tracker-dsn", env("TRACKER_DSN", ""),
		"send error-level log records to a Sentry-style tracker, https://KEY@HOST/PROJECT; empty means off (TRACKER_DSN)")
	flag.Parse()

	logger := newLogger(os.Getenv("LOG_FORMAT"))
	var tracker *errreport.Reporter
	if *trackerDSN != "" {
		sink, err := errreport.NewSentry(*trackerDSN)
		if err != nil {
			slog.Error("bad -tracker-dsn", "err", err)
			os.Exit(2)
		}
		tracker = errreport.New(sink)
		logger = slog.New(tracker.Handler(logger.Handler()))
	}
	// exit stops the process after sending the queued error reports.
	exit := func(code int) {
		if tracker != nil {
			tracker.Close(3 * time.Second)
		}
		os.Exit(code)
	}
	slog.SetDefault(logger)
	reader, err := loop.ParseReaderPolicy(*readerFlag)
	if err != nil {
		slog.Error("bad -reader", "err", err)
		os.Exit(2)
	}
	timeout, err := parseTimeout(*timeoutFlag)
	if err != nil {
		slog.Error("bad -timeout", "err", err)
		os.Exit(2)
	}

	if *memoryFlag < minMemoryMiB || *memoryFlag > maxMemoryMiB {
		slog.Error("bad -memory", "mib", *memoryFlag, "min", minMemoryMiB, "max", maxMemoryMiB)
		os.Exit(2)
	}

	if *heapFlag < minHeapMiB || *heapFlag > maxHeapMiB || *heapFlag < *memoryFlag {
		slog.Error("bad -heap: from 64 to 262144 MiB, and not below -memory", "mib", *heapFlag)
		os.Exit(2)
	}

	slow, err := time.ParseDuration(*slowFlag)
	if err != nil || slow < 0 {
		slog.Error("bad -slow-apply: want a duration such as 100ms, not negative", "value", *slowFlag)
		os.Exit(2)
	}
	if *maxConn < 0 {
		slog.Error("bad -max-conn-per-ip: must not be negative", "value", *maxConn)
		os.Exit(2)
	}
	if badRate(*rateFlag, *burstFlag) {
		slog.Error("bad -input-rate or -input-burst: the rate must not be negative, and the burst at least 1", "rate", *rateFlag, "burst", *burstFlag)
		os.Exit(2)
	}
	idle, err := time.ParseDuration(*idleFlag)
	if err != nil || idle < 0 || idle > 24*time.Hour {
		slog.Error("bad -idle-timeout: want a duration such as 30m, from 0 to 24h", "value", *idleFlag)
		os.Exit(2)
	}
	countdown, err := time.ParseDuration(*countFlag)
	if err != nil || countdown < 0 || countdown > time.Hour {
		slog.Error("bad -shutdown-countdown: want a duration such as 10s, from 0 to 1h", "value", *countFlag)
		os.Exit(2)
	}
	set := metrics.NewSet()
	var flood *server.Flood
	if *rateFlag > 0 {
		flood = &server.Flood{Rate: *rateFlag, Burst: *burstFlag, Kicks: &set.FloodDrops}
	}
	if err := checkTLS(*tlsAddr, *tlsCert, *tlsKey); err != nil {
		slog.Error("bad TLS settings", "err", err)
		os.Exit(2)
	}
	var cert tls.Certificate
	if *tlsAddr != "" {
		if cert, err = tls.LoadX509KeyPair(*tlsCert, *tlsKey); err != nil {
			slog.Error("cannot load -tls-cert and -tls-key", "err", err)
			os.Exit(2)
		}
	}

	// The first SIGINT / SIGTERM asks the loop for a graceful stop (stopReq). The
	// second cancels ctx, which every goroutine watches, to stop at once.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	stopReq := make(chan struct{})
	go func() {
		<-sigs
		slog.Info("stopping", "countdown", countdown)
		close(stopReq)
		select {
		case <-sigs:
			slog.Warn("second signal: stopping now")
			stop()
		case <-ctx.Done():
		}
	}()

	slog.Info("starting", "addr", *addr, "tls_addr", *tlsAddr, "lib_dir", libDir(), "reader_policy", *readerFlag, "apply_timeout", timeout, "apply_memory_mib", *memoryFlag, "heap_limit_mib", *heapFlag, "heartbeat", heartbeat, "database", dbLabel(*dbFlag), "max_conn_per_ip", *maxConn)

	// Saved data. The worker runs the lib's saves and loads off the game loop.
	st, err := store.Open(ctx, *dbFlag)
	if err != nil {
		slog.Error("cannot open the database", "database", dbLabel(*dbFlag), "err", err)
		exit(1)
	}
	saver := store.NewWorker(st, storeQueue, storeTimeout)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		slog.Error("listen failed", "err", err)
		exit(1)
	}

	lns := []net.Listener{ln}
	if *tlsAddr != "" {
		tln, err := net.Listen("tcp", *tlsAddr)
		if err != nil {
			slog.Error("tls listen failed", "err", err)
			exit(1)
		}
		lns = append(lns, server.TLSListener(tln, cert))
	}

	events := make(chan server.Event, 256)
	serveErrCh := make(chan error, len(lns))
	var ids atomic.Int64                 // shared, so connection ids are unique across listeners
	limit := server.NewLimiter(*maxConn) // shared too, so the per-address count covers every port
	for _, l := range lns {
		go func() {
			serveErrCh <- server.ServeFlood(ctx, l, events, &ids, limit, flood)
			stop() // if Serve failed, stop the loop too
		}()
	}

	stats := applystats.New(slow)
	if *metricsAddr != "" {
		mln, err := net.Listen("tcp", metricsListenAddr(*metricsAddr))
		if err != nil {
			slog.Error("metrics listen failed", "err", err)
			exit(1)
		}
		src := metrics.Sources{Set: set, Stats: stats, Store: saver, Heartbeat: heartbeat}
		if tracker != nil {
			src.Tracker = tracker
		}
		go func() {
			if err := metrics.Serve(ctx, mln, src); err != nil {
				slog.Warn("metrics server stopped", "err", err)
			}
		}()
	}
	// The game loop runs on this goroutine.
	runErr := loop.Run(ctx, events, loop.Config{Heartbeat: heartbeat, Reader: reader, Store: saver, Banner: *bannerFlag, Version: version, IdleTimeout: idle, Stop: stopReq, Countdown: countdown, Metrics: set}, luart.Factory(luart.Config{LibDir: libDir(), Timeout: timeout, Memory: *memoryFlag << 20, Heap: *heapFlag << 20, Stats: stats}))
	stop() // if the lib failed to load, stop Serve too
	for _, e := range stats.Snapshot()[:min(10, len(stats.Snapshot()))] {
		slog.Info("apply time", "apply", e.Key, "count", e.Count, "total", e.Total, "max", e.Max)
	}
	var serveErr error
	for range lns {
		serveErr = errors.Join(serveErr, <-serveErrCh)
	}
	saver.Close() // finish the queued saves, then close the database
	if err := st.Close(); err != nil {
		slog.Error("closing the database", "err", err)
	}

	if runErr != nil {
		slog.Error("lib failed to start", "err", runErr)
		exit(1)
	}
	if serveErr != nil {
		slog.Error("server failed", "err", serveErr)
		exit(1)
	}
	exit(0)
}

// checkTLS says whether the TLS settings fit together: no address means off, and
// an address needs both the certificate and the key.
func checkTLS(addr, cert, key string) error {
	if addr != "" && (cert == "" || key == "") {
		return errors.New("-tls-addr needs both -tls-cert and -tls-key")
	}
	return nil
}

// Bounds for the apply time limit. Below the minimum, ordinary lib code would
// fail on a slow machine; above the maximum, a stuck builder script would freeze
// every player for that long.
const (
	minTimeout = 10 * time.Millisecond
	maxTimeout = time.Minute
)

// parseTimeout reads a Go duration such as "500ms" or "2s".
func parseTimeout(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < minTimeout || d > maxTimeout {
		return 0, fmt.Errorf("%v is outside %v to %v", d, minTimeout, maxTimeout)
	}
	return d, nil
}

// env returns the environment variable key, or def if it is unset or empty.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Bounds for -memory, in MiB.
const (
	minMemoryMiB = 16
	maxMemoryMiB = 16384
)

const (
	minHeapMiB = 64
	maxHeapMiB = 262144
)

// envInt is the environment variable key as a number, or def if it is unset or not one.
func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}

// envFloat is the environment variable key as a number, or def if it is unset or not one.
func envFloat(key string, def float64) float64 {
	if n, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil {
		return n
	}
	return def
}

// envBool is true when the environment variable is 1, true, yes or on.
func envBool(key string) bool {
	switch strings.ToLower(os.Getenv(key)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// libDir is where the Lua lib lives (LIB_DIR, default ./lib).
func libDir() string {
	return env("LIB_DIR", "lib")
}

// newLogger picks the output format: "json" for production (stdout, shipped by
// the platform), anything else for readable text on stderr.
func newLogger(format string) *slog.Logger {
	if format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, nil))
}

// metricsListenAddr keeps the metrics port on the local machine unless a host is given.
func metricsListenAddr(a string) string {
	if strings.HasPrefix(a, ":") {
		return "127.0.0.1" + a
	}
	return a
}

// badRate reports an unusable -input-rate/-input-burst pair; NaN and Inf would silently disable flood control.
func badRate(rate float64, burst int) bool {
	return rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) || (rate > 0 && burst < 1)
}
