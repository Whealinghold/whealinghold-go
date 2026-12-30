package main

import (
	"fmt"
	"os"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/config"
	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
)

// newHTTP builds the outbound HTTP client, or nil when -http-allow is empty. Error
// text names the setting, never a secret's value.
func newHTTP(cfg config.Config, set *metrics.Set) (*httpx.Client, error) {
	if cfg.HTTPAllow == "" {
		return nil, nil
	}
	pol, err := httpx.ParseAllow(httpx.Split(cfg.HTTPAllow), httpx.Split(cfg.HTTPAllowIP))
	if err != nil {
		return nil, fmt.Errorf("-http-allow or -http-allow-ip: %w", err)
	}
	secrets, err := httpx.ParseSecrets(cfg.HTTPSecrets, os.Getenv, os.ReadFile)
	if err != nil {
		return nil, fmt.Errorf("-http-secrets: %w", err)
	}
	bindings, err := httpx.ParseBindings(cfg.HTTPSecrets)
	if err != nil {
		return nil, fmt.Errorf("-http-secrets: %w", err)
	}
	return httpx.New(httpx.Config{
		Policy: pol, Secrets: secrets, Bindings: bindings, Timeout: cfg.HTTPTimeout,
		MaxRequest: int(cfg.HTTPMaxRequest), MaxResponse: cfg.HTTPMaxResponse,
		Concurrency: cfg.HTTPConcurrency, Rate: cfg.HTTPRate, Burst: cfg.HTTPBurst,
		OnReject: func(reason string) {
			if reason == "rate" {
				set.HTTPRejectRate.Add(1)
			} else {
				set.HTTPRejectConc.Add(1)
			}
		},
		OnCall: func(host string, denied bool, status int, failed bool) {
			class := "error"
			switch {
			case denied:
				host, class = "-", "denied"
			case status >= 200 && status < 600:
				class = fmt.Sprintf("%dxx", status/100)
			}
			if host == "" {
				host = "-"
			}
			set.HTTPByHost.Add(1, host, class)
		},
		OnResult: func(denied, failed bool, took time.Duration) {
			set.HTTPDur.Observe(took)
			set.HTTPCalls.Add(1)
			if denied {
				set.HTTPDenied.Add(1)
			}
			if failed {
				set.HTTPFailed.Add(1)
			}
		},
	})
}
