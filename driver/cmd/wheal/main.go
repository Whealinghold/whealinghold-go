package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/config"
	"github.com/Whealinghold/whealinghold-go/driver/internal/errreport"
	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

const (
	heartbeat  = 2 * time.Second
	eventQueue = 256 // network events that may wait for the game loop
)

// version is the driver version shown by -banner; a release build can set it with -ldflags "-X main.version=1.2.3".
var version = "dev"

// The store worker queues this many saves and loads, and gives each database call this long.
const (
	storeQueue   = 1024
	storeTimeout = 5 * time.Second
)

func main() {
	cfg, err := config.Load(os.Args[1:], os.Getenv, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "wheal:", err)
		os.Exit(2)
	}
	os.Exit(run(cfg))
}

// run starts the driver and returns the process exit code. Deferred cleanups (the error
// reporter's flush, signal handling) run before it returns.
func run(cfg config.Config) int {
	if len(cfg.Operator) > 0 {
		return runOperator(cfg)
	}
	logger := newLogger(cfg.LogFormat)
	var tracker *errreport.Reporter
	if cfg.TrackerDSN != "" {
		sink, err := errreport.NewSentry(cfg.TrackerDSN)
		if err != nil {
			slog.New(logger.Handler()).Error("bad -tracker-dsn", "err", err)
			return 2
		}
		tracker = errreport.New(sink)
		logger = slog.New(tracker.Handler(logger.Handler()))
		defer tracker.Close(3 * time.Second) // send the queued error reports
	}
	set := metrics.NewSet()
	set.LibName = filepath.Base(cfg.LibDir)
	set.ObjectsCap.Store(int64(cmp.Or(cfg.MaxObjects, 100000))) // luart's default when unset
	set.Loading.Store(true)                                     // until the lib has loaded: /healthz allows it, /readyz does not
	logger = slog.New(metrics.CountLogs(logger.Handler(), set))
	slog.SetDefault(logger)

	reader, err := loop.ParseReaderPolicy(cfg.Reader)
	if err != nil { // Validate already checked it; this keeps the two lists from drifting silently
		slog.Error("bad -reader", "err", err)
		return 2
	}
	var cert tls.Certificate
	if cfg.TLSAddr != "" {
		if cert, err = tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey); err != nil {
			slog.Error("cannot load -tls-cert and -tls-key", "err", err)
			return 2
		}
	}

	web, err := newHTTP(cfg, set)
	if err != nil {
		slog.Error("bad outbound http settings", "err", err)
		return 2
	}
	idpSvc, err := newIdP(cfg, set)
	if err != nil {
		slog.Error("bad identity provider settings", "err", err)
		return 2
	}
	if idpSvc != nil {
		defer idpSvc.Close()
	}
	var flood *server.Flood
	if cfg.InputRate > 0 {
		flood = &server.Flood{Rate: cfg.InputRate, Burst: cfg.InputBurst, Kicks: &set.FloodDrops}
	}

	// The first SIGINT / SIGTERM asks the loop for a graceful stop (stopReq). The
	// second cancels ctx, which every goroutine watches, to stop at once.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stopReq, unwatch := watchSignals(ctx, stop, cfg.ShutdownCountdown)
	defer unwatch()

	slog.Info("starting", "version", version, "addr", cfg.Addr, "tls_addr", cfg.TLSAddr, "lib_dir", cfg.LibDir, "reader_policy", cfg.Reader, "apply_timeout", cfg.ApplyTimeout, "apply_memory_mib", cfg.ApplyMemoryMiB, "heap_limit_mib", cfg.HeapMiB, "heartbeat", heartbeat, "database", cfg.DatabaseLabel(), "max_conn_per_ip", cfg.MaxConnPerIP)

	// Saved data. The worker runs the lib's saves and loads off the game loop.
	st, err := store.Open(ctx, cfg.Database)
	if err != nil {
		slog.Error("cannot open the database", "database", cfg.DatabaseLabel(), "err", err)
		return 1
	}
	saver := store.NewWorker(st, storeQueue, storeTimeout)
	llmSvc, err := newLLM(cfg, st, set)
	if err != nil {
		slog.Error("bad llm settings", "err", err)
		saver.Close()
		_ = st.Close()
		return 2
	}
	defer llmSvc.Close() // early returns; the normal path closes it before the store below

	lns, err := listen(ctx, cfg, cert)
	if err != nil {
		slog.Error("listen failed", "err", err)
		return 1
	}

	events := make(chan server.Event, eventQueue)
	set.EventsCap.Store(eventQueue)
	serveErrCh := make(chan error, len(lns))
	var ids atomic.Int64                         // shared, so connection ids are unique across listeners
	limit := server.NewLimiter(cfg.MaxConnPerIP) // shared too, so the per-address count covers every port
	opts := server.Options{MCCP: cfg.MCCP, Metrics: set}
	mssp := msspVars(cfg, &opts)
	for _, l := range lns {
		go func() {
			serveErrCh <- server.ServeOptions(ctx, l, events, &ids, limit, flood, opts)
			stop() // if Serve failed, stop the loop too
		}()
	}

	stats := applystats.New(cfg.SlowApply)
	if cfg.MetricsAddr != "" {
		src := metrics.Sources{Set: set, Stats: stats, Store: saver, Heartbeat: heartbeat, Version: version, HeapLimit: cfg.HeapMiB << 20}
		if tracker != nil {
			src.Tracker = tracker
		}
		if err := serveMetrics(ctx, cfg, src); err != nil {
			slog.Error("metrics listen failed", "err", err)
			return 1
		}
	}

	// The game loop runs on this goroutine.
	runErr := loop.Run(ctx, events, loop.Config{
		Heartbeat: heartbeat, Reader: reader, Store: saver, Banner: cfg.Banner, Version: version,
		IdleTimeout: cfg.IdleTimeout, Stop: stopReq, Countdown: cfg.ShutdownCountdown, Metrics: set, HTTP: web, IdP: idpSvc, LLM: llmSvc, MSSP: opts.MSSP, MSSPVars: mssp,
	}, luart.Factory(luart.Config{
		LibDir: cfg.LibDir, Master: cfg.Master, Timeout: cfg.ApplyTimeout, Memory: cfg.ApplyMemoryMiB << 20, Heap: cfg.HeapMiB << 20, MaxObjects: cfg.MaxObjects, MaxContents: cfg.MaxContents, Stats: stats, OnAbort: set.Abort, OnObject: set.ObjectEvent,
	}))
	stop() // if the lib failed to load, stop Serve too
	snap := stats.Snapshot()
	for _, e := range snap[:min(10, len(snap))] {
		slog.Info("apply time", "apply", e.Key, "count", e.Count, "total", e.Total, "max", e.Max)
	}
	var serveErr error
	for range lns {
		serveErr = errors.Join(serveErr, <-serveErrCh)
	}
	llmSvc.Close() // flush the LLM usage totals while the database is open
	saver.Close()  // finish the queued saves, then close the database
	if err := st.Close(); err != nil {
		slog.Error("closing the database", "err", err)
	}

	if runErr != nil {
		slog.Error("lib failed to start", "err", runErr)
		return 1
	}
	if serveErr != nil {
		slog.Error("server failed", "err", serveErr)
		return 1
	}
	slog.Info("stopped") // without this a clean exit looks like a crash in the log
	return 0
}

// watchSignals turns the first SIGINT or SIGTERM into a close of the returned channel (a
// graceful stop) and the second into stop() (stop at once). The returned func undoes it.
func watchSignals(ctx context.Context, stop func(), countdown time.Duration) (stopReq <-chan struct{}, unwatch func()) {
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	req := make(chan struct{})
	go func() {
		<-sigs
		slog.Info("stopping", "countdown", countdown)
		close(req)
		select {
		case <-sigs:
			slog.Warn("second signal: stopping now")
			stop()
		case <-ctx.Done():
		}
	}()
	return req, func() { signal.Stop(sigs) }
}

// msspVars sets opts.MSSP and returns the MSSP variables when MSSP is on.
func msspVars(cfg config.Config, opts *server.Options) []telnet.MSSPVar {
	if !cfg.MSSP {
		return nil
	}
	opts.MSSP = new(server.MSSP)
	vars := []telnet.MSSPVar{{Name: "NAME", Value: cfg.MudName}}
	for _, v := range []telnet.MSSPVar{{Name: "HOSTNAME", Value: cfg.MSSPHost}, {Name: "WEBSITE", Value: cfg.MSSPSite}} {
		if v.Value != "" {
			vars = append(vars, v)
		}
	}
	return vars
}

// serveMetrics listens on the metrics address and serves in the background.
func serveMetrics(ctx context.Context, cfg config.Config, src metrics.Sources) error {
	var lc net.ListenConfig
	mln, err := lc.Listen(ctx, "tcp", cfg.MetricsListenAddr())
	if err != nil {
		return err
	}
	go func() {
		if err := metrics.Serve(ctx, mln, src); err != nil {
			slog.Warn("metrics server stopped", "err", err)
		}
	}()
	return nil
}

// listen opens the telnet listener, and the TLS one when it is configured.
func listen(ctx context.Context, cfg config.Config, cert tls.Certificate) ([]net.Listener, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		return nil, err
	}
	lns := []net.Listener{ln}
	if cfg.TLSAddr != "" {
		tln, err := lc.Listen(ctx, "tcp", cfg.TLSAddr)
		if err != nil {
			ln.Close()
			return nil, fmt.Errorf("tls: %w", err)
		}
		lns = append(lns, server.TLSListener(tln, cert))
	}
	return lns, nil
}

// newLogger picks the output format: "json" for production (stdout, shipped by
// the platform), anything else for readable text on stderr.
func newLogger(format string) *slog.Logger {
	if format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, nil))
}
