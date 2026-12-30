package config

import (
	"bytes"
	"errors"
	"flag"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func load(t *testing.T, args []string, e map[string]string) (Config, error) {
	t.Helper()
	return Load(args, env(e), &bytes.Buffer{})
}

func TestDefaults(t *testing.T) {
	c, err := load(t, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Addr: ":4000", LibDir: "lib", Master: "game/master", Database: "sqlite:whealinghold.db", Reader: "auto", LogFormat: "text",
		ApplyTimeout: time.Second, ApplyMemoryMiB: 256, HeapMiB: 1024, MaxObjects: 100000, MaxContents: 1024,
		MCCP: true, MSSP: true, MudName: "Wheal",
		InputRate: 10, InputBurst: 30, ShutdownCountdown: 10 * time.Second,
		HTTPTimeout: 10 * time.Second, HTTPMaxRequest: 64 << 10, HTTPMaxResponse: 1 << 20, HTTPConcurrency: 4, HTTPRate: 1, HTTPBurst: 5,
		IdPTimeout: 10 * time.Second, IdPConcurrency: 4, IdPMaxFlows: 64, IdPMaxFlowsPerIP: 2, IdPFlowTimeout: 10 * time.Minute,
		OperatorTimeout: 30 * time.Second,
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("defaults:\n got %+v\nwant %+v", c, want)
	}
}

func TestPrecedence(t *testing.T) {
	e := map[string]string{"LISTEN_ADDR": ":5000", "IDLE_TIMEOUT": "30m", "DRIVER_BANNER": "YES", "INPUT_RATE": "2.5"}
	c, err := load(t, nil, e)
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":5000" || c.IdleTimeout != 30*time.Minute || !c.Banner || c.InputRate != 2.5 {
		t.Errorf("environment ignored: %+v", c)
	}
	c, err = load(t, []string{"-addr", ":6000", "-idle-timeout", "1h", "-banner=false"}, e)
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":6000" || c.IdleTimeout != time.Hour || c.Banner {
		t.Errorf("a flag must beat the environment: %+v", c)
	}
	// An empty variable counts as unset.
	if c, err = load(t, nil, map[string]string{"LISTEN_ADDR": ""}); err != nil || c.Addr != ":4000" {
		t.Errorf("empty variable: %v %q", err, c.Addr)
	}
}

func TestBadEnvironmentIsReportedTogether(t *testing.T) {
	_, err := load(t, nil, map[string]string{"IDLE_TIMEOUT": "soon", "MAX_CONN_PER_IP": "many", "DRIVER_BANNER": "maybe", "INPUT_RATE": "fast", "APPLY_MEMORY": "big"})
	if err == nil {
		t.Fatal("bad environment accepted")
	}
	for _, k := range []string{"IDLE_TIMEOUT", "MAX_CONN_PER_IP", "DRIVER_BANNER", "INPUT_RATE", "APPLY_MEMORY"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("error does not name %s: %v", k, err)
		}
	}
}

func TestValidate(t *testing.T) {
	good := func() Config { c, _ := load(t, nil, nil); return c }
	cases := map[string]func(*Config){
		"reader":            func(c *Config) { c.Reader = "loud" },
		"timeout too small": func(c *Config) { c.ApplyTimeout = time.Millisecond },
		"timeout zero":      func(c *Config) { c.ApplyTimeout = 0 },
		"timeout too big":   func(c *Config) { c.ApplyTimeout = 2 * time.Minute },
		"memory small":      func(c *Config) { c.ApplyMemoryMiB = 8 },
		"memory big":        func(c *Config) { c.ApplyMemoryMiB = MaxMemoryMiB + 1 },
		"heap small":        func(c *Config) { c.HeapMiB = 32 },
		"heap below memory": func(c *Config) { c.HeapMiB = 128; c.ApplyMemoryMiB = 256 },
		"objects small":     func(c *Config) { c.MaxObjects = 10 },
		"contents zero":     func(c *Config) { c.MaxContents = 0 },
		"slow negative":     func(c *Config) { c.SlowApply = -1 },
		"conn negative":     func(c *Config) { c.MaxConnPerIP = -1 },
		"rate NaN":          func(c *Config) { c.InputRate = math.NaN() },
		"rate +Inf":         func(c *Config) { c.InputRate = math.Inf(1) },
		"rate -Inf":         func(c *Config) { c.InputRate = math.Inf(-1) },
		"rate negative":     func(c *Config) { c.InputRate = -1 },
		"burst zero":        func(c *Config) { c.InputRate = 10; c.InputBurst = 0 },
		"idle negative":     func(c *Config) { c.IdleTimeout = -1 },
		"idle too long":     func(c *Config) { c.IdleTimeout = 25 * time.Hour },
		"countdown neg":     func(c *Config) { c.ShutdownCountdown = -1 },
		"countdown long":    func(c *Config) { c.ShutdownCountdown = 2 * time.Hour },
		"tls no cert":       func(c *Config) { c.TLSAddr, c.TLSKey = ":4443", "k" },
		"tls no key":        func(c *Config) { c.TLSAddr, c.TLSCert = ":4443", "c" },
		"tls neither":       func(c *Config) { c.TLSAddr = ":4443" },
	}
	for name, mutate := range cases {
		c := good()
		mutate(&c)
		if c.Validate() == nil {
			t.Errorf("%s: accepted %+v", name, c)
		}
	}
	for name, mutate := range map[string]func(*Config){
		"edges": func(c *Config) {
			c.ApplyTimeout = MinApplyTimeout
			c.IdleTimeout = MaxIdleTimeout
			c.ShutdownCountdown = MaxCountdown
		},
		"rate off":           func(c *Config) { c.InputRate = 0; c.InputBurst = 0 },
		"tls complete":       func(c *Config) { c.TLSAddr, c.TLSCert, c.TLSKey = ":4443", "c", "k" },
		"tls cert only, off": func(c *Config) { c.TLSCert, c.TLSKey = "c", "k" },
	} {
		c := good()
		mutate(&c)
		if err := c.Validate(); err != nil {
			t.Errorf("%s: rejected: %v", name, err)
		}
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	c, _ := load(t, nil, nil)
	c.Reader, c.MaxConnPerIP, c.TLSAddr = "x", -1, ":1"
	err := c.Validate()
	for _, want := range []string{"-reader", "-max-conn-per-ip", "-tls-addr"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	for _, args := range [][]string{
		{"-timeout", "fast"}, {"-timeout", "0s"}, {"-idle-timeout", "-1s"}, {"-reader", "x"},
		{"-input-rate", "NaN"}, {"-nope"}, {"stray"},
	} {
		if _, err := load(t, args, nil); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestHelp(t *testing.T) {
	var out bytes.Buffer
	_, err := Load([]string{"-h"}, env(nil), &out)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("want ErrHelp, got %v", err)
	}
	for _, want := range []string{"-addr", "LISTEN_ADDR", "-tracker-dsn", "TRACKER_DSN", "-lib-dir"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help does not mention %s", want)
		}
	}
}

func TestDatabaseLabel(t *testing.T) {
	for in, want := range map[string]string{
		"sqlite:x.db":                 "sqlite:x.db",
		"postgres://u:secret@host/db": "postgres:(hidden)",
		"":                            ":(hidden)",
	} {
		if got := (Config{Database: in}).DatabaseLabel(); got != want {
			t.Errorf("DatabaseLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMetricsListenAddr(t *testing.T) {
	for in, want := range map[string]string{":9100": "127.0.0.1:9100", "0.0.0.0:9100": "0.0.0.0:9100", "": ""} {
		if got := (Config{MetricsAddr: in}).MetricsListenAddr(); got != want {
			t.Errorf("MetricsListenAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHTTPSettings(t *testing.T) {
	c, err := load(t, []string{"-http-allow", "api.test", "-http-secrets", "a=env:A"}, map[string]string{"HTTP_RATE": "2.5", "HTTP_CONCURRENCY": "8"})
	if err != nil || c.HTTPAllow != "api.test" || c.HTTPSecrets != "a=env:A" || c.HTTPRate != 2.5 || c.HTTPConcurrency != 8 {
		t.Fatalf("%+v %v", c, err)
	}
	for _, args := range [][]string{
		{"-http-secrets", "a=env:A"}, {"-http-allow-ip", "10.0.0.1"}, // need -http-allow
		{"-http-timeout", "1ms"}, {"-http-timeout", "3m"}, {"-http-max-request", "-1"}, {"-http-max-request", "2000000"},
		{"-http-max-response", "10"}, {"-http-max-response", "99999999"}, {"-http-concurrency", "0"}, {"-http-concurrency", "33"},
		{"-http-rate", "0"}, {"-http-rate", "NaN"}, {"-http-rate", "101"}, {"-http-burst", "0"},
	} {
		if _, err := load(t, args, nil); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestTelnetOptionSettings(t *testing.T) {
	c, err := load(t, []string{"-mccp=false", "-mud-name", "Test MUD", "-mssp-website", "https://x.test"}, map[string]string{"MSSP": "off", "MSSP_HOSTNAME": "mud.test"})
	if err != nil || c.MCCP || c.MSSP || c.MudName != "Test MUD" || c.MSSPHost != "mud.test" || c.MSSPSite != "https://x.test" {
		t.Errorf("got %+v, %v", c, err)
	}
	for _, args := range [][]string{
		{"-mud-name", ""}, {"-mud-name", strings.Repeat("x", MaxMSSPText+1)}, {"-mssp-hostname", strings.Repeat("x", MaxMSSPText+1)},
	} {
		if _, err := load(t, args, nil); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestIdPBounds(t *testing.T) {
	for _, args := range [][]string{
		{"-idp-timeout", "1ms"}, {"-idp-concurrency", "0"}, {"-idp-concurrency", "33"}, {"-idp-max-flows", "0"},
		{"-idp-max-flows-per-ip", "101"}, {"-idp-flow-timeout", "1s"}, {"-idp-flow-timeout", "1h"},
		{"-idp-allow-ip", "10.0.0.0/8"}, {"-operator-timeout", "0s"}, {"-operator-timeout", "1h"},
	} {
		if _, err := load(t, args, nil); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	if _, err := load(t, []string{"-idp-config", "/x", "-idp-allow-ip", "10.0.0.0/8", "-idp-flow-timeout", "15m"}, nil); err != nil {
		t.Errorf("a good setup was refused: %v", err)
	}
}

func TestOperatorCommand(t *testing.T) {
	c, err := load(t, []string{"-db", "sqlite:x.db", "operator", "reset", "-ann", "--odd"}, nil)
	if err != nil || !reflect.DeepEqual(c.Operator, []string{"reset", "-ann", "--odd"}) || c.Database != "sqlite:x.db" {
		t.Fatalf("%v %+v", err, c)
	}
	for _, args := range [][]string{{"operator"}, {"serve"}, {"operator", strings.Repeat("a", 201)}} {
		if _, err := load(t, args, nil); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
