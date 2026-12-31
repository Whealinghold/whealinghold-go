// Package llm is the driver side of the llm_complete efun (doc/contracts/llm.md,
// doc/driver/llm.md): the operator's config file, admission control (rates, budget,
// pool size), the call to an OpenAI-compatible gateway, and reply sanitising. It never
// logs a prompt, a reply or the key, and every error text names a field, never a value.
package llm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Rate is N calls per Per.
type Rate struct {
	N   int
	Per time.Duration
}

// Alias is one model name the lib may ask for.
type Alias struct {
	Model          string // the real model name, never shown to the lib
	MaxTokens      int    // cap, and the default when the lib gives none
	MaxPromptBytes int
	Timeout        time.Duration
	DailyTokens    int64
	// Decide aliases (a `decide` section) only:
	Decide bool   // a decide alias, not an llm_complete one
	Local  bool   // the server runs on the operator's own hardware
	URL    string // the provider URL
	Key    string // never printed; empty sends none
}

// DecideConfig is the optional `decide` section: its own pool, limits and rates. Its
// aliases are in Config.Aliases with Decide set.
type DecideConfig struct {
	AllowIP                            []string
	Concurrency, Queue                 int
	Timeout                            time.Duration
	MaxResponse                        int64
	MaxState, MaxQuestions, MaxOptions int
	User, File, G                      Rate
}

// Config is the parsed, checked operator file.
type Config struct {
	Endpoint      string
	Key           string // never printed
	AllowIP       []string
	Concurrency   int
	Queue         int
	Timeout       time.Duration
	MaxResponse   int64
	DailyTokens   int64
	User, File, G Rate             // per user, per calling lib file, and overall
	Aliases       map[string]Alias // llm_complete and decide aliases, one namespace
	Decide        *DecideConfig    // nil: decide is off
}

type fileConfig struct {
	Endpoint    string               `json:"endpoint"`
	KeyEnv      string               `json:"key_env"`
	KeyFile     string               `json:"key_file"`
	AllowIP     []string             `json:"allow_ip"`
	Concurrency int                  `json:"concurrency"`
	Queue       int                  `json:"queue"`
	Timeout     string               `json:"timeout"`
	MaxResponse int64                `json:"max_response"`
	DailyTokens int64                `json:"daily_tokens"`
	RatePerUser string               `json:"rate_per_user"`
	RatePerFile string               `json:"rate_per_file"`
	RateGlobal  string               `json:"rate_global"`
	Aliases     map[string]fileAlias `json:"aliases"`
	Decide      *fileDecide          `json:"decide"`
}

type fileDecide struct {
	AllowIP      []string                   `json:"allow_ip"`
	Concurrency  int                        `json:"concurrency"`
	Queue        int                        `json:"queue"`
	Timeout      string                     `json:"timeout"`
	MaxResponse  int64                      `json:"max_response"`
	MaxState     int                        `json:"max_state"`
	MaxQuestions int                        `json:"max_questions"`
	MaxOptions   int                        `json:"max_options"`
	RatePerUser  string                     `json:"rate_per_user"`
	RatePerFile  string                     `json:"rate_per_file"`
	RateGlobal   string                     `json:"rate_global"`
	Aliases      map[string]fileDecideAlias `json:"aliases"`
}

type fileDecideAlias struct {
	URL         string `json:"url"`
	Model       string `json:"model"`
	Local       bool   `json:"local"`
	KeyEnv      string `json:"key_env"`
	KeyFile     string `json:"key_file"`
	Timeout     string `json:"timeout"`
	DailyTokens int64  `json:"daily_tokens"`
}

type fileAlias struct {
	Model          string `json:"model"`
	MaxTokens      int    `json:"max_tokens"`
	MaxPromptBytes int    `json:"max_prompt_bytes"`
	Timeout        string `json:"timeout"`
	DailyTokens    int64  `json:"daily_tokens"`
}

// ValidName reports whether s is a valid alias or purpose: [a-z0-9_-]{1,32}.
func ValidName(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// ParseConfig reads the JSON file text. getenv and read fetch the key. Unknown fields
// are an error. Errors name the field and never repeat a value.
func ParseConfig(src []byte, getenv func(string) string, read func(string) ([]byte, error)) (*Config, error) {
	var f fileConfig
	dec := json.NewDecoder(bytes.NewReader(src))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, errors.New("not valid JSON, or an unknown or mistyped field")
	}
	if dec.More() {
		return nil, errors.New("trailing data after the JSON document")
	}
	c := &Config{AllowIP: f.AllowIP}
	// With a decide section the llm_complete part (endpoint, key, aliases) is optional.
	llmOn := f.Endpoint != "" || f.Decide == nil
	if !llmOn && (f.KeyEnv != "" || f.KeyFile != "" || len(f.Aliases) > 0) {
		return nil, errors.New("llm: key_env, key_file or aliases is set without an endpoint")
	}
	var err error
	if llmOn {
		if err := c.parseEndpoint(f, getenv, read); err != nil {
			return nil, err
		}
	}
	if c.Concurrency, err = bounded("concurrency", f.Concurrency, 2, 1, 32); err != nil {
		return nil, err
	}
	if c.Queue, err = bounded("queue", f.Queue, 16, 1, 256); err != nil {
		return nil, err
	}
	if c.Timeout, err = duration("timeout", f.Timeout, 30*time.Second); err != nil {
		return nil, err
	}
	if c.MaxResponse = f.MaxResponse; c.MaxResponse == 0 {
		c.MaxResponse = 64 << 10
	}
	if c.MaxResponse < 1<<10 || c.MaxResponse > 1<<20 {
		return nil, errors.New("max_response must be from 1024 to 1048576")
	}
	if c.DailyTokens = f.DailyTokens; c.DailyTokens < 1 || c.DailyTokens > 1<<40 {
		return nil, errors.New("daily_tokens is required and must be from 1 to 1099511627776")
	}
	for _, r := range []struct {
		name, text, def string
		to              *Rate
	}{{"rate_per_user", f.RatePerUser, "6/min", &c.User}, {"rate_per_file", f.RatePerFile, "30/min", &c.File}, {"rate_global", f.RateGlobal, "120/min", &c.G}} {
		if *r.to, err = ParseRate(r.name, r.text, r.def); err != nil {
			return nil, err
		}
	}
	c.Aliases = map[string]Alias{}
	if llmOn {
		if err := c.parseAliases(f); err != nil {
			return nil, err
		}
	}
	if f.Decide != nil {
		if err := c.parseDecide(f.Decide, getenv, read); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// parseEndpoint reads the endpoint and its key.
func (c *Config) parseEndpoint(f fileConfig, getenv func(string) string, read func(string) ([]byte, error)) error {
	if badURL(f.Endpoint) {
		return errors.New("endpoint must be an http(s) URL with a host and no user:pass@")
	}
	c.Endpoint = f.Endpoint
	switch {
	case (f.KeyEnv == "") == (f.KeyFile == ""):
		return errors.New("give exactly one of key_env and key_file")
	case f.KeyEnv != "":
		c.Key = getenv(f.KeyEnv)
	default:
		b, err := read(f.KeyFile)
		if err != nil {
			return errors.New("key_file cannot be read")
		}
		c.Key = strings.TrimRight(string(b), "\r\n")
	}
	if c.Key == "" || strings.ContainsAny(c.Key, "\r\n\x00") {
		return errors.New("the key is empty or has control characters")
	}
	return nil
}

// badURL is true unless raw is an http(s) URL with a host and no user:pass@.
func badURL(raw string) bool {
	u, err := url.Parse(raw)
	return err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(raw, " \r\n")
}

// badModel is true unless m is a model name: set, up to 200 bytes, no control characters.
func badModel(m string) bool { return m == "" || len(m) > 200 || strings.ContainsAny(m, "\r\n\x00") }

func bounded(name string, v, def, lo, hi int) (int, error) {
	if v == 0 {
		v = def
	}
	if v < lo || v > hi {
		return 0, fmt.Errorf("%s must be from %d to %d", name, lo, hi)
	}
	return v, nil
}

func duration(name, text string, def time.Duration) (time.Duration, error) {
	if text == "" {
		return def, nil
	}
	d, err := time.ParseDuration(text)
	if err != nil || d < time.Second || d > 5*time.Minute {
		return 0, fmt.Errorf("%s must be a duration from 1s to 5m", name)
	}
	return d, nil
}

// ParseRate reads "N/sec", "N/min" or "N/hour"; empty means def.
func ParseRate(name, text, def string) (Rate, error) {
	if text == "" {
		text = def
	}
	n, per, ok := strings.Cut(text, "/")
	v, err := strconv.Atoi(n)
	var d time.Duration
	switch per {
	case "sec":
		d = time.Second
	case "min":
		d = time.Minute
	case "hour":
		d = time.Hour
	}
	if !ok || err != nil || v < 1 || v > 100000 || d == 0 {
		return Rate{}, fmt.Errorf("%s must look like 6/min (1 to 100000 per sec, min or hour)", name)
	}
	return Rate{v, d}, nil
}

// Load reads and parses the file at path.
func Load(path string, getenv func(string) string, read func(string) ([]byte, error)) (*Config, error) {
	b, err := read(path)
	if err != nil {
		return nil, errors.New("the file cannot be read")
	}
	return ParseConfig(b, getenv, read)
}

func (c *Config) parseAliases(f fileConfig) (err error) {
	if len(f.Aliases) == 0 || len(f.Aliases) > 32 {
		return errors.New("aliases must hold from 1 to 32 entries")
	}
	for name, a := range f.Aliases {
		if !ValidName(name) {
			return errors.New("an alias name must match [a-z0-9_-]{1,32}")
		}
		al := Alias{Model: a.Model}
		if badModel(a.Model) {
			return fmt.Errorf("alias %q: model is required (up to 200 bytes, no control characters)", name)
		}
		if al.MaxTokens, err = bounded("alias "+name+": max_tokens", a.MaxTokens, 256, 1, 32768); err != nil {
			return err
		}
		if al.MaxPromptBytes, err = bounded("alias "+name+": max_prompt_bytes", a.MaxPromptBytes, 8192, 16, 1<<20); err != nil {
			return err
		}
		if al.Timeout, err = duration("alias "+name+": timeout", a.Timeout, c.Timeout); err != nil {
			return err
		}
		if al.Timeout > c.Timeout {
			return fmt.Errorf("alias %q: timeout is over the global timeout", name)
		}
		if al.DailyTokens = a.DailyTokens; al.DailyTokens == 0 {
			al.DailyTokens = c.DailyTokens
		}
		if al.DailyTokens < 1 || al.DailyTokens > c.DailyTokens {
			return fmt.Errorf("alias %q: daily_tokens must be from 1 to the global daily_tokens", name)
		}
		c.Aliases[name] = al
	}
	return nil
}
