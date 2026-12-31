package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/config"
	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/idp"
	"github.com/Whealinghold/whealinghold-go/driver/internal/loop"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// newIdP builds the external identity service, or nil when -idp-config is empty. Error
// text names the setting and the provider, never a secret's value.
func newIdP(cfg config.Config, set *metrics.Set) (*idp.Service, error) {
	if cfg.IdPConfig == "" {
		return nil, nil
	}
	provs, err := idp.LoadFile(cfg.IdPConfig, os.Getenv, os.ReadFile)
	if err != nil {
		return nil, fmt.Errorf("-idp-config: %w", err)
	}
	svc, err := idp.New(provs, idp.Settings{
		Timeout: cfg.IdPTimeout, Concurrency: cfg.IdPConcurrency, MaxFlows: cfg.IdPMaxFlows,
		MaxFlowsPerIP: cfg.IdPMaxFlowsPerIP, FlowTimeout: cfg.IdPFlowTimeout, AllowIP: httpx.Split(cfg.IdPAllowIP),
		OnReject:  func(reason string) { set.IdPRejected.Add(1, reason) },
		OnFlow:    func(provider, outcome string) { set.IdPFlows.Add(1, provider, outcome) },
		OnRequest: func(provider, step, class string) { set.IdPRequests.Add(1, provider, step, class) },
		OnLDAP:    func(outcome string) { set.IdPLDAP.Add(1, outcome) },
		OnActive:  func(delta int) { set.IdPActive.Add(int64(delta)) },
	})
	if err != nil {
		return nil, fmt.Errorf("-idp-config: %w", err)
	}
	slog.Info("identity providers", "count", len(provs))
	return svc, nil
}

// runOperator is `wheal [flags] operator ARG...`: it opens the store and the lib, with
// no listener, metrics page, outbound HTTP, identity provider or model, runs the lib's
// operator apply once, prints its answer to standard output and returns the exit code.
// The answer is never logged: it may hold a temporary password.
func runOperator(cfg config.Config) int {
	slog.SetDefault(newLogger("text")) // stderr, so standard output holds only the answer
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	st, err := store.Open(ctx, cfg.Database)
	if err != nil {
		slog.Error("cannot open the database", "database", cfg.DatabaseLabel(), "err", err)
		return 1
	}
	saver := store.NewWorker(st, storeQueue, storeTimeout)
	var saveFailed atomic.Bool
	saver.OnSaveFail(func(string, error) { saveFailed.Store(true) })
	text, ok, err := loop.RunOperator(ctx, loop.Config{Heartbeat: heartbeat, Store: saver, Version: version},
		luart.Factory(luart.Config{
			LibDir: cfg.LibDir, Master: cfg.Master, Timeout: cfg.ApplyTimeout, Memory: cfg.ApplyMemoryMiB << 20, Heap: cfg.HeapMiB << 20,
			MaxObjects: cfg.MaxObjects, MaxContents: cfg.MaxContents, Stats: applystats.New(0),
		}), cfg.Operator, cfg.OperatorTimeout)
	saver.Close() // writes what the command queued
	if cerr := st.Close(); cerr != nil {
		slog.Error("closing the database", "err", cerr)
	}
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "wheal: operator:", err)
		return 1
	case saveFailed.Load():
		fmt.Fprintln(os.Stderr, "wheal: operator: a save failed, so the change was not made")
		return 1
	}
	fmt.Fprintln(os.Stdout, text)
	if !ok {
		return 1
	}
	return 0
}
