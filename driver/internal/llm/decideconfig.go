package llm

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// parseDecide fills c.Decide and the decide aliases of c.Aliases from the `decide`
// section. Errors name the field, never a value.
func (c *Config) parseDecide(f *fileDecide, getenv func(string) string, read func(string) ([]byte, error)) (err error) {
	d := &DecideConfig{AllowIP: f.AllowIP}
	if d.Concurrency, err = bounded("decide: concurrency", f.Concurrency, 8, 1, 64); err != nil {
		return err
	}
	if d.Queue, err = bounded("decide: queue", f.Queue, 64, 1, 1024); err != nil {
		return err
	}
	if d.Timeout, err = duration("decide: timeout", f.Timeout, 2*time.Second); err != nil {
		return err
	}
	if d.MaxResponse = f.MaxResponse; d.MaxResponse == 0 {
		d.MaxResponse = 64 << 10
	}
	if d.MaxResponse < 1<<10 || d.MaxResponse > 1<<20 {
		return errors.New("decide: max_response must be from 1024 to 1048576")
	}
	if d.MaxState, err = bounded("decide: max_state", f.MaxState, 8192, 1, 1<<20); err != nil {
		return err
	}
	if d.MaxQuestions, err = bounded("decide: max_questions", f.MaxQuestions, 8, 1, 64); err != nil {
		return err
	}
	if d.MaxOptions, err = bounded("decide: max_options", f.MaxOptions, 32, 1, 256); err != nil {
		return err
	}
	for _, r := range []struct {
		name, text, def string
		to              *Rate
	}{{"decide: rate_per_user", f.RatePerUser, "60/min", &d.User}, {"decide: rate_per_file", f.RatePerFile, "300/min", &d.File}, {"decide: rate_global", f.RateGlobal, "1200/min", &d.G}} {
		if *r.to, err = ParseRate(r.name, r.text, r.def); err != nil {
			return err
		}
	}
	if len(f.Aliases) == 0 || len(f.Aliases) > 32 {
		return errors.New("decide: aliases must hold from 1 to 32 entries")
	}
	for name, a := range f.Aliases {
		al, err := c.parseDecideAlias(name, a, d.Timeout, getenv, read)
		if err != nil {
			return err
		}
		c.Aliases[name] = al
	}
	c.Decide = d
	return nil
}

// parseDecideAlias checks one alias of the decide section. It must not outlast decideTimeout.
func (c *Config) parseDecideAlias(name string, a fileDecideAlias, decideTimeout time.Duration, getenv func(string) string, read func(string) ([]byte, error)) (al Alias, err error) {
	if !ValidName(name) {
		return Alias{}, errors.New("decide: an alias name must match [a-z0-9_-]{1,32}")
	}
	if _, dup := c.Aliases[name]; dup {
		return Alias{}, fmt.Errorf("decide: alias %q is also an llm_complete alias", name)
	}
	if badURL(a.URL) {
		return Alias{}, fmt.Errorf("decide alias %q: url must be an http(s) URL with a host and no user:pass@", name)
	}
	if badModel(a.Model) {
		return Alias{}, fmt.Errorf("decide alias %q: model is required (up to 200 bytes, no control characters)", name)
	}
	al = Alias{Model: a.Model, Decide: true, Local: a.Local, URL: a.URL}
	if a.KeyEnv != "" && a.KeyFile != "" {
		return Alias{}, fmt.Errorf("decide alias %q: give at most one of key_env and key_file", name)
	}
	switch {
	case a.KeyEnv != "":
		al.Key = getenv(a.KeyEnv)
	case a.KeyFile != "":
		b, rerr := read(a.KeyFile)
		if rerr != nil {
			return Alias{}, fmt.Errorf("decide alias %q: key_file cannot be read", name)
		}
		al.Key = strings.TrimRight(string(b), "\r\n")
	}
	if (a.KeyEnv != "" || a.KeyFile != "") && (al.Key == "" || strings.ContainsAny(al.Key, "\r\n\x00")) {
		return Alias{}, fmt.Errorf("decide alias %q: the key is empty or has control characters", name)
	}
	if al.Timeout, err = duration("decide alias "+name+": timeout", a.Timeout, decideTimeout); err != nil {
		return Alias{}, err
	}
	if al.Timeout > decideTimeout {
		return Alias{}, fmt.Errorf("decide alias %q: timeout is over the decide timeout", name)
	}
	if al.DailyTokens = a.DailyTokens; al.DailyTokens == 0 {
		al.DailyTokens = c.DailyTokens
	}
	if al.DailyTokens < 1 || al.DailyTokens > c.DailyTokens {
		return Alias{}, fmt.Errorf("decide alias %q: daily_tokens must be from 1 to the global daily_tokens", name)
	}
	return al, nil
}
