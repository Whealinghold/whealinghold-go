// Package config holds every driver setting in one struct, reads them from flags and
// environment variables, and checks them. It knows nothing about the rest of the driver:
// main maps a Config onto the packages' own small configs.
//
// Precedence for each setting: a flag, then its environment variable, then the default.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Config is every setting of the driver. Load fills it in; Validate checks it.
type Config struct {
	Addr     string // telnet listen address
	LibDir   string // where the Lua lib lives
	Master   string // program path of the master object inside LibDir
	Database string // sqlite:PATH or postgres://...
	Banner   bool   // show the driver name and version on connect

	// Reader is "auto", "hint" or "ignore": what to do when a client says it uses a screen reader.
	Reader string

	// Limits on lib code.
	ApplyTimeout   time.Duration // wall-clock limit of one apply
	ApplyMemoryMiB int64         // most memory one apply may add
	HeapMiB        int64         // most memory the whole driver may hold while lib code runs
	SlowApply      time.Duration // log applies at least this slow; 0 is off
	MaxObjects     int           // most live objects (a soft cap, see doc/contracts/object-model.md)
	MaxContents    int           // most objects one container holds

	// Limits on clients.
	MaxConnPerIP int           // 0 is no limit
	InputRate    float64       // lines per second a client may send; 0 is no limit
	InputBurst   int           // lines at once before InputRate applies
	IdleTimeout  time.Duration // 0 is never

	ShutdownCountdown time.Duration // wait after the first stop signal

	TLSAddr, TLSCert, TLSKey string // telnet over TLS; empty TLSAddr is off

	MetricsAddr string // /metrics and /healthz; empty is off
	TrackerDSN  string // error reporting; empty is off

	// Telnet options (doc/driver/networking.md). MSSPName is the NAME variable of the
	// status block; Hostname and Website are optional extra variables.
	MCCP                        bool // offer MCCP2 output compression
	MSSP                        bool // answer MSSP (MUD server status) requests
	MudName, MSSPHost, MSSPSite string

	// Outbound HTTP for the http_request efun (doc/driver/http.md). Empty HTTPAllow is off.
	// The lists are comma-separated; main parses them (the syntax lives in httpx).
	HTTPAllow, HTTPAllowIP, HTTPSecrets string
	// LLMConfig is the path of the llm_complete settings file (doc/driver/llm.md); empty is off.
	LLMConfig                       string
	HTTPTimeout                     time.Duration
	HTTPMaxRequest, HTTPMaxResponse int64 // bytes
	HTTPConcurrency, HTTPBurst      int
	HTTPRate                        float64 // calls per second per host
	LogFormat                       string  // "json" or anything else for readable text

	// External identity for the idp_* efuns (doc/driver/idp.md). Empty IdPConfig is off.
	IdPConfig        string        // path of the JSON provider file
	IdPTimeout       time.Duration // one call to a provider
	IdPConcurrency   int           // calls to providers in flight at once
	IdPMaxFlows      int           // sign-ins and LDAP checks at once
	IdPMaxFlowsPerIP int           // the same, per client address
	IdPFlowTimeout   time.Duration // longest a device-code sign-in may take
	IdPAllowIP       string        // private addresses a provider may be on, comma-separated
	OperatorTimeout  time.Duration // longest an operator command may take
	Operator         []string      // the words after "operator": run the lib's operator apply and exit
}

// Bounds, in one place so Validate and the help text agree.
const (
	MinApplyTimeout = 10 * time.Millisecond // below this ordinary lib code fails on a slow machine
	MaxApplyTimeout = time.Minute           // above this a stuck builder script freezes every player
	MinMemoryMiB    = 16
	MaxMemoryMiB    = 16384
	MinHeapMiB      = 64
	MaxHeapMiB      = 262144
	MaxIdleTimeout  = 24 * time.Hour
	MaxCountdown    = time.Hour
	MaxMSSPText     = 256 // bytes in -mud-name, -mssp-hostname and -mssp-website
)

// Load reads the settings from args (without the program name) and getenv. Flag help and
// parse errors go to out. A flag.ErrHelp error means -h was given and help was printed.
// Problems with environment variables or values are all reported together.
func Load(args []string, getenv func(string) string, out io.Writer) (Config, error) {
	var c Config
	l := &loader{fs: flag.NewFlagSet("wheal", flag.ContinueOnError), getenv: getenv}
	l.fs.SetOutput(out)

	l.str(&c.Addr, "addr", "LISTEN_ADDR", ":4000", "listen address")
	l.str(&c.LibDir, "lib-dir", "LIB_DIR", "lib", "directory of the Lua lib")
	l.str(&c.Master, "master", "MASTER", "game/master", "path of the master object inside the lib, without .lua (the game's master inherits lode/master)")
	l.str(&c.Database, "db", "DATABASE_URL", "sqlite:whealinghold.db", "where saved data lives: sqlite:PATH or postgres://...")
	l.flag(&c.Banner, "banner", "DRIVER_BANNER", false, "show the driver name, version and detected client features on connect")
	l.str(&c.Reader, "reader", "READER_POLICY", "auto", "what to do when a client says it uses a screen reader: auto, hint or ignore")
	l.str(&c.LogFormat, "log-format", "LOG_FORMAT", "text", `log format: "json" for production, anything else for readable text`)

	l.dur(&c.ApplyTimeout, "timeout", "APPLY_TIMEOUT", time.Second, "wall-clock limit for one run of lib code, such as a command or a call_out, e.g. 500ms or 2s")
	l.i64(&c.ApplyMemoryMiB, "memory", "APPLY_MEMORY", 256, "most memory one run of lib code may add, in MiB, from 16 to 16384")
	l.i64(&c.HeapMiB, "heap", "HEAP_LIMIT", 1024, "most memory the whole driver may hold while lib code runs, in MiB, from 64 to 262144")
	l.int(&c.MaxObjects, "max-objects", "MAX_OBJECTS", 100000, "most live objects (clones and blueprints) at once, from 100 to 10000000; a soft cap, dropped clones leave the count after a garbage collection")
	l.int(&c.MaxContents, "max-contents", "MAX_CONTENTS", 1024, "most objects one container (a room, a bag, a player) holds, from 1 to 100000")
	l.dur(&c.SlowApply, "slow-apply", "SLOW_APPLY", 0, "log lib applies that take at least this long, e.g. 100ms; 0 means off")

	l.int(&c.MaxConnPerIP, "max-conn-per-ip", "MAX_CONN_PER_IP", 0, "most connections open at once from one address, over all ports; 0 means no limit")
	l.float(&c.InputRate, "input-rate", "INPUT_RATE", 10, "most lines a client may send per second, kept over time; 0 means no limit")
	l.int(&c.InputBurst, "input-burst", "INPUT_BURST", 30, "most lines a client may send at once before -input-rate applies")
	l.dur(&c.IdleTimeout, "idle-timeout", "IDLE_TIMEOUT", 0, "drop a client that sends no input for this long, e.g. 30m; 0 means never; the lib can change it per client")
	l.dur(&c.ShutdownCountdown, "shutdown-countdown", "SHUTDOWN_COUNTDOWN", 10*time.Second, "how long a stop after SIGINT or SIGTERM waits, so the lib can warn players, from 0 to 1h; a second signal stops at once")

	l.str(&c.TLSAddr, "tls-addr", "TLS_ADDR", "", "listen address for telnet over TLS, e.g. :4443; empty means off")
	l.str(&c.TLSCert, "tls-cert", "TLS_CERT", "", "PEM certificate file, needed with -tls-addr")
	l.str(&c.TLSKey, "tls-key", "TLS_KEY", "", "PEM private key file, needed with -tls-addr")

	l.str(&c.MetricsAddr, "metrics-addr", "METRICS_ADDR", "", "serve /metrics and /healthz on this address, e.g. :9100 (an empty host means 127.0.0.1); empty means off")
	l.str(&c.TrackerDSN, "tracker-dsn", "TRACKER_DSN", "", "send error-level log records to a Sentry-style tracker, https://KEY@HOST/PROJECT; empty means off")

	l.flag(&c.MCCP, "mccp", "MCCP", true, "offer MCCP2 output compression to clients that support it; -mccp=false turns it off")
	l.flag(&c.MSSP, "mssp", "MSSP", true, "answer MSSP (MUD server status) requests; -mssp=false turns it off")
	l.str(&c.MudName, "mud-name", "MUD_NAME", "Wheal", "the game's name in the MSSP status (NAME)")
	l.str(&c.MSSPHost, "mssp-hostname", "MSSP_HOSTNAME", "", "public host name for the MSSP status (HOSTNAME); empty means not sent")
	l.str(&c.MSSPSite, "mssp-website", "MSSP_WEBSITE", "", "web site for the MSSP status (WEBSITE); empty means not sent")

	l.str(&c.LLMConfig, "llm-config", "LLM_CONFIG", "", "path of the JSON file that turns on llm_complete (endpoint, key source, model aliases, limits); empty means off")
	l.str(&c.HTTPAllow, "http-allow", "HTTP_ALLOW", "", "hosts http_request may call, comma-separated: host, *.suffix, optional :port, optional http:// prefix to allow plain http for it; empty means off")
	l.str(&c.HTTPAllowIP, "http-allow-ip", "HTTP_ALLOW_IP", "", "private or local addresses or CIDR ranges http_request may reach, comma-separated; all others of those kinds stay blocked")
	l.str(&c.HTTPSecrets, "http-secrets", "HTTP_SECRETS", "", "secrets the lib may use by name, comma-separated name=env:VAR or name=file:PATH, optional @host|*.suffix to bind a secret to hosts; the lib never sees the value")
	l.dur(&c.HTTPTimeout, "http-timeout", "HTTP_TIMEOUT", 10*time.Second, "time limit of one http_request, from 100ms to 2m")
	l.i64(&c.HTTPMaxRequest, "http-max-request", "HTTP_MAX_REQUEST", 64<<10, "largest http_request body, in bytes, up to 1048576")
	l.i64(&c.HTTPMaxResponse, "http-max-response", "HTTP_MAX_RESPONSE", 1<<20, "largest response body, in bytes, from 1024 to 16777216; a bigger one is an error")
	l.int(&c.HTTPConcurrency, "http-concurrency", "HTTP_CONCURRENCY", 4, "http_request calls in flight at once, from 1 to 32")
	l.float(&c.HTTPRate, "http-rate", "HTTP_RATE", 1, "http_request calls per second to one host, kept over time, from 0.01 to 100")
	l.int(&c.HTTPBurst, "http-burst", "HTTP_BURST", 5, "http_request calls at once to one host before -http-rate applies, from 1 to 1000")

	l.str(&c.IdPConfig, "idp-config", "IDP_CONFIG", "", "path of the JSON file that turns on idp_begin, idp_wait and idp_password (providers, with secrets as env:VAR or file:PATH); empty means off")
	l.dur(&c.IdPTimeout, "idp-timeout", "IDP_TIMEOUT", 10*time.Second, "time limit of one call to an identity provider, from 100ms to 2m")
	l.int(&c.IdPConcurrency, "idp-concurrency", "IDP_CONCURRENCY", 4, "calls to identity providers in flight at once, from 1 to 32")
	l.int(&c.IdPMaxFlows, "idp-max-flows", "IDP_MAX_FLOWS", 64, "sign-ins and LDAP checks under way at once, from 1 to 10000")
	l.int(&c.IdPMaxFlowsPerIP, "idp-max-flows-per-ip", "IDP_MAX_FLOWS_PER_IP", 2, "the same, per client address, from 1 to 100")
	l.dur(&c.IdPFlowTimeout, "idp-flow-timeout", "IDP_FLOW_TIMEOUT", 10*time.Minute, "longest a device-code sign-in may take, from 10s to 15m")
	l.str(&c.IdPAllowIP, "idp-allow-ip", "IDP_ALLOW_IP", "", "private or local addresses or CIDR ranges identity providers may be on (an internal LDAP server), comma-separated; all others of those kinds stay blocked")
	l.dur(&c.OperatorTimeout, "operator-timeout", "OPERATOR_TIMEOUT", 30*time.Second, "longest `wheal operator ...` waits for the lib's answer, from 1s to 10m")

	if err := l.fs.Parse(args); err != nil {
		return Config{}, err // ErrHelp, or a bad flag that the FlagSet already printed
	}
	if l.fs.NArg() > 0 {
		if l.fs.Arg(0) != "operator" || l.fs.NArg() == 1 {
			l.errs = append(l.errs, fmt.Errorf("unexpected argument %q (the only command is: operator ARG...)", l.fs.Arg(0)))
		} else {
			c.Operator = l.fs.Args()[1:] // flags after "operator" are the lib's words, not ours
		}
	}
	if err := errors.Join(l.errs...); err != nil {
		return Config{}, err
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Validate reports every setting that is unusable, and every pair that does not fit together.
func (c Config) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	c.validateRuntime(bad)
	c.validateNet(bad)
	c.validateHTTP(bad)
	c.validateIdP(bad)
	return errors.Join(errs...)
}

// validateRuntime checks the reader policy and the lib's limits.
func (c Config) validateRuntime(bad func(string, ...any)) {
	switch c.Reader {
	case "auto", "hint", "ignore":
	default:
		bad("-reader must be auto, hint or ignore, not %q", c.Reader)
	}
	if c.ApplyTimeout < MinApplyTimeout || c.ApplyTimeout > MaxApplyTimeout {
		bad("-timeout %v is outside %v to %v", c.ApplyTimeout, MinApplyTimeout, MaxApplyTimeout)
	}
	if c.ApplyMemoryMiB < MinMemoryMiB || c.ApplyMemoryMiB > MaxMemoryMiB {
		bad("-memory %d is outside %d to %d MiB", c.ApplyMemoryMiB, MinMemoryMiB, MaxMemoryMiB)
	}
	if c.HeapMiB < MinHeapMiB || c.HeapMiB > MaxHeapMiB || c.HeapMiB < c.ApplyMemoryMiB {
		bad("-heap %d must be from %d to %d MiB, and not below -memory", c.HeapMiB, MinHeapMiB, MaxHeapMiB)
	}
	if c.MaxObjects < 100 || c.MaxObjects > 10_000_000 {
		bad("-max-objects %d must be from 100 to 10000000", c.MaxObjects)
	}
	if c.MaxContents < 1 || c.MaxContents > 100_000 {
		bad("-max-contents %d must be from 1 to 100000", c.MaxContents)
	}
}

// validateNet checks connections, flood control, TLS and MSSP.
func (c Config) validateNet(bad func(string, ...any)) {
	if c.SlowApply < 0 {
		bad("-slow-apply must not be negative")
	}
	if c.MaxConnPerIP < 0 {
		bad("-max-conn-per-ip must not be negative")
	}
	// NaN and Inf would silently turn flood control off.
	if c.InputRate < 0 || math.IsNaN(c.InputRate) || math.IsInf(c.InputRate, 0) || (c.InputRate > 0 && c.InputBurst < 1) {
		bad("-input-rate must not be negative or infinite, and -input-burst must be at least 1 when it is on (rate %v, burst %d)", c.InputRate, c.InputBurst)
	}
	if c.IdleTimeout < 0 || c.IdleTimeout > MaxIdleTimeout {
		bad("-idle-timeout %v must be from 0 to %v", c.IdleTimeout, MaxIdleTimeout)
	}
	if c.ShutdownCountdown < 0 || c.ShutdownCountdown > MaxCountdown {
		bad("-shutdown-countdown %v must be from 0 to %v", c.ShutdownCountdown, MaxCountdown)
	}
	if c.TLSAddr != "" && (c.TLSCert == "" || c.TLSKey == "") {
		bad("-tls-addr needs both -tls-cert and -tls-key")
	}
	if c.MudName == "" || len(c.MudName) > MaxMSSPText || len(c.MSSPHost) > MaxMSSPText || len(c.MSSPSite) > MaxMSSPText {
		bad("-mud-name must not be empty, and it and -mssp-hostname and -mssp-website must be at most %d bytes", MaxMSSPText)
	}
}

// validateHTTP checks the outbound http settings.
func (c Config) validateHTTP(bad func(string, ...any)) {
	if c.HTTPTimeout < 100*time.Millisecond || c.HTTPTimeout > 2*time.Minute {
		bad("-http-timeout %v must be from 100ms to 2m", c.HTTPTimeout)
	}
	if c.HTTPMaxRequest < 0 || c.HTTPMaxRequest > 1<<20 {
		bad("-http-max-request %d must be from 0 to 1048576", c.HTTPMaxRequest)
	}
	if c.HTTPMaxResponse < 1024 || c.HTTPMaxResponse > 16<<20 {
		bad("-http-max-response %d must be from 1024 to 16777216", c.HTTPMaxResponse)
	}
	if c.HTTPConcurrency < 1 || c.HTTPConcurrency > 32 {
		bad("-http-concurrency %d must be from 1 to 32", c.HTTPConcurrency)
	}
	if !(c.HTTPRate >= 0.01 && c.HTTPRate <= 100) || c.HTTPBurst < 1 || c.HTTPBurst > 1000 { // the form catches NaN
		bad("-http-rate must be from 0.01 to 100 and -http-burst from 1 to 1000 (rate %v, burst %d)", c.HTTPRate, c.HTTPBurst)
	}
	if c.HTTPAllow == "" && (c.HTTPSecrets != "" || c.HTTPAllowIP != "") {
		bad("-http-secrets and -http-allow-ip need -http-allow")
	}
}

// validateIdP checks the identity provider and operator settings.
func (c Config) validateIdP(bad func(string, ...any)) {
	if c.IdPTimeout < 100*time.Millisecond || c.IdPTimeout > 2*time.Minute {
		bad("-idp-timeout %v must be from 100ms to 2m", c.IdPTimeout)
	}
	if c.IdPConcurrency < 1 || c.IdPConcurrency > 32 {
		bad("-idp-concurrency %d must be from 1 to 32", c.IdPConcurrency)
	}
	if c.IdPMaxFlows < 1 || c.IdPMaxFlows > 10000 || c.IdPMaxFlowsPerIP < 1 || c.IdPMaxFlowsPerIP > 100 {
		bad("-idp-max-flows must be from 1 to 10000 and -idp-max-flows-per-ip from 1 to 100 (%d, %d)", c.IdPMaxFlows, c.IdPMaxFlowsPerIP)
	}
	if c.IdPFlowTimeout < 10*time.Second || c.IdPFlowTimeout > 15*time.Minute {
		bad("-idp-flow-timeout %v must be from 10s to 15m", c.IdPFlowTimeout)
	}
	if c.IdPConfig == "" && c.IdPAllowIP != "" {
		bad("-idp-allow-ip needs -idp-config")
	}
	if c.OperatorTimeout < time.Second || c.OperatorTimeout > 10*time.Minute {
		bad("-operator-timeout %v must be from 1s to 10m", c.OperatorTimeout)
	}
	if len(c.Operator) > 16 {
		bad("operator takes at most 16 arguments")
	}
	for _, a := range c.Operator {
		if len(a) > 200 {
			bad("an operator argument is longer than 200 bytes")
			break
		}
	}
}

// DatabaseLabel is the database URL made safe to log: a SQLite path is shown as is;
// anything else (a Postgres URL can hold a password) shows only its scheme.
func (c Config) DatabaseLabel() string {
	if strings.HasPrefix(c.Database, "sqlite:") {
		return c.Database
	}
	scheme, _, _ := strings.Cut(c.Database, ":")
	return scheme + ":(hidden)"
}

// MetricsListenAddr keeps the metrics port on the local machine unless a host is given.
func (c Config) MetricsListenAddr() string {
	if strings.HasPrefix(c.MetricsAddr, ":") {
		return "127.0.0.1" + c.MetricsAddr
	}
	return c.MetricsAddr
}

// loader registers settings on a FlagSet. For each one the default is the environment
// variable if it is set and not empty, else the built-in default; a flag then overrides it.
type loader struct {
	fs     *flag.FlagSet
	getenv func(string) string
	errs   []error
}

// env returns the environment variable, and whether it is set and not empty.
func (l *loader) env(key string) (string, bool) {
	v := l.getenv(key)
	return v, v != ""
}

func (l *loader) bad(key string, err error) {
	l.errs = append(l.errs, fmt.Errorf("environment variable %s: %w", key, err))
}

func help(text, envKey string) string { return text + " (" + envKey + ")" }

func (l *loader) str(dst *string, name, envKey, def, text string) {
	if v, ok := l.env(envKey); ok {
		def = v
	}
	l.fs.StringVar(dst, name, def, help(text, envKey))
}

func (l *loader) dur(dst *time.Duration, name, envKey string, def time.Duration, text string) {
	if v, ok := l.env(envKey); ok {
		if d, err := time.ParseDuration(v); err != nil {
			l.bad(envKey, err)
		} else {
			def = d
		}
	}
	l.fs.DurationVar(dst, name, def, help(text, envKey))
}

func (l *loader) int(dst *int, name, envKey string, def int, text string) {
	if v, ok := l.env(envKey); ok {
		if n, err := strconv.Atoi(v); err != nil {
			l.bad(envKey, err)
		} else {
			def = n
		}
	}
	l.fs.IntVar(dst, name, def, help(text, envKey))
}

func (l *loader) i64(dst *int64, name, envKey string, def int64, text string) {
	if v, ok := l.env(envKey); ok {
		if n, err := strconv.ParseInt(v, 10, 64); err != nil {
			l.bad(envKey, err)
		} else {
			def = n
		}
	}
	l.fs.Int64Var(dst, name, def, help(text, envKey))
}

func (l *loader) float(dst *float64, name, envKey string, def float64, text string) {
	if v, ok := l.env(envKey); ok {
		if f, err := strconv.ParseFloat(v, 64); err != nil {
			l.bad(envKey, err)
		} else {
			def = f
		}
	}
	l.fs.Float64Var(dst, name, def, help(text, envKey))
}

// flag is a boolean setting. The environment accepts 1, true, yes or on (any case) as
// true and 0, false, no or off as false.
func (l *loader) flag(dst *bool, name, envKey string, def bool, text string) {
	if v, ok := l.env(envKey); ok {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			def = true
		case "0", "false", "no", "off":
			def = false
		default:
			l.bad(envKey, fmt.Errorf("want 1, true, yes, on, 0, false, no or off, not %q", v))
		}
	}
	l.fs.BoolVar(dst, name, def, help(text, envKey))
}
