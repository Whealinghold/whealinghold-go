package main

import (
	"fmt"
	"os"

	"github.com/Whealinghold/whealinghold-go/driver/internal/config"
	"github.com/Whealinghold/whealinghold-go/driver/internal/llm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
)

// newLLM builds the llm_complete service, or nil when -llm-config is empty. Error text
// names the setting or the field, never a value. usage is where the daily totals are
// kept; a store that cannot keep them (the in-memory one) leaves them in memory only.
func newLLM(cfg config.Config, st store.Store, set *metrics.Set) (*llm.Service, error) {
	if cfg.LLMConfig == "" {
		return nil, nil
	}
	c, err := llm.Load(cfg.LLMConfig, os.Getenv, os.ReadFile)
	if err != nil {
		return nil, fmt.Errorf("-llm-config: %w", err)
	}
	opts := llm.Options{
		OnUsageFail: func() { set.LLMFlushFails.Add(1) },
		OnUpstream:  func(api, alias, kind string) { set.LLMUpstream.Add(1, api, alias, kind) },
	}
	if u, ok := st.(llm.UsageStore); ok {
		opts.Usage = u
	}
	svc, err := llm.New(c, opts)
	if err != nil {
		return nil, fmt.Errorf("-llm-config: %w", err)
	}
	return svc, nil
}
