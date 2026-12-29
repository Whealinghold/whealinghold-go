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
	Database string // sqlite:PATH or postgres://...
	Banner   bool   // show the driver name and version on connect

	// Reader is "auto", "hint" or "ignore": what to do when a client says it uses a screen reader.
	Reader string

	// Limits on lib code.
	ApplyTimeout   time.Duration // wall-clock limit of one apply
	ApplyMemoryMiB int64         // most memory one apply may add
	HeapMiB        int64         // most memory the whole driver may hold while lib code runs
	SlowApply      time.Duration // log applies at least this slow; 0 is off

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

	LogFormat string // "json" or anything else for readable text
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
	l.str(&c.Database, "db", "DATABASE_URL", "sqlite:whealinghold.db", "where saved data lives: sqlite:PATH or postgres://...")
	l.flag(&c.Banner, "banner", "DRIVER_BANNER", false, "show the driver name, version and detected client features on connect")
	l.str(&c.Reader, "reader", "READER_POLICY", "auto", "what to do when a client says it uses a screen reader: auto, hint or ignore")
	l.str(&c.LogFormat, "log-format", "LOG_FORMAT", "text", `log format: "json" for production, anything else for readable text`)

	l.dur(&c.ApplyTimeout, "timeout", "APPLY_TIMEOUT", time.Second, "wall-clock limit for one run of lib code, such as a command or a call_out, e.g. 500ms or 2s")
	l.i64(&c.ApplyMemoryMiB, "memory", "APPLY_MEMORY", 256, "most memory one run of lib code may add, in MiB, from 16 to 16384")
	l.i64(&c.HeapMiB, "heap", "HEAP_LIMIT", 1024, "most memory the whole driver may hold while lib code runs, in MiB, from 64 to 262144")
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

	if err := l.fs.Parse(args); err != nil {
		return Config{}, err // ErrHelp, or a bad flag that the FlagSet already printed
	}
	if l.fs.NArg() > 0 {
		l.errs = append(l.errs, fmt.Errorf("unexpected argument %q", l.fs.Arg(0)))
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
	return errors.Join(errs...)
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
