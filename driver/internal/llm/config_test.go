package llm

import (
	"errors"
	"strings"
	"testing"
)

const goodCfg = `{"endpoint":"https://gw.example:4000/v1/chat/completions","key_env":"K","daily_tokens":1000,
 "aliases":{"chat":{"model":"real-model-x","max_tokens":100}}}`

func env(string) string { return "sk-secret-key" }

func parse(s string) (*Config, error) {
	return ParseConfig([]byte(s), env, func(string) ([]byte, error) { return []byte("filekey\n"), nil })
}

func TestParseConfigDefaults(t *testing.T) {
	c, err := parse(goodCfg)
	if err != nil {
		t.Fatal(err)
	}
	a := c.Aliases["chat"]
	if c.Concurrency != 2 || c.Queue != 16 || c.User.N != 6 || a.MaxPromptBytes != 8192 || a.DailyTokens != 1000 || a.Timeout != c.Timeout {
		t.Fatalf("defaults: %+v %+v", c, a)
	}
}

func TestParseConfigRejects(t *testing.T) {
	bad := map[string]string{
		"unknown field":   strings.Replace(goodCfg, `"key_env"`, `"extra":1,"key_env"`, 1),
		"userinfo":        strings.Replace(goodCfg, "https://gw", "https://u:p@gw", 1),
		"scheme":          strings.Replace(goodCfg, "https://", "ftp://", 1),
		"both keys":       strings.Replace(goodCfg, `"key_env":"K"`, `"key_env":"K","key_file":"f"`, 1),
		"no key":          strings.Replace(goodCfg, `"key_env":"K",`, "", 1),
		"no budget":       strings.Replace(goodCfg, `"daily_tokens":1000,`, "", 1),
		"alias over":      strings.Replace(goodCfg, `"max_tokens":100`, `"max_tokens":100,"daily_tokens":5000`, 1),
		"no aliases":      `{"endpoint":"https://g.example/","key_env":"K","daily_tokens":1,"aliases":{}}`,
		"bad alias name":  strings.Replace(goodCfg, `"chat"`, `"Chat!"`, 1),
		"concurrency":     strings.Replace(goodCfg, `"daily_tokens":1000,`, `"daily_tokens":1000,"concurrency":99,`, 1),
		"bad rate":        strings.Replace(goodCfg, `"daily_tokens":1000,`, `"daily_tokens":1000,"rate_global":"fast",`, 1),
		"timeout too big": strings.Replace(goodCfg, `"daily_tokens":1000,`, `"daily_tokens":1000,"timeout":"1h",`, 1),
		"trailing":        goodCfg + `{}`,
	}
	for name, src := range bad {
		_, err := parse(src)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		for _, leak := range []string{"sk-secret-key", "real-model-x", "u:p"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: error leaks %q: %v", name, leak, err)
			}
		}
	}
}

func TestParseConfigKeySources(t *testing.T) {
	if _, err := ParseConfig([]byte(goodCfg), func(string) string { return "" }, nil); err == nil {
		t.Error("empty env key accepted")
	}
	c, err := parse(strings.Replace(goodCfg, `"key_env":"K"`, `"key_file":"/k"`, 1))
	if err != nil || c.Key != "filekey" {
		t.Fatalf("key_file: %v %q", err, c.Key)
	}
	_, err = ParseConfig([]byte(strings.Replace(goodCfg, `"key_env":"K"`, `"key_file":"/secret/path"`, 1)), env,
		func(string) ([]byte, error) { return nil, errors.New("open /secret/path: boom") })
	if err == nil || strings.Contains(err.Error(), "/secret/path") {
		t.Errorf("unreadable key file: %v", err)
	}
}
