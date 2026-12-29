package httpx

import (
	"fmt"
	"strings"
)

// ParseSecrets reads the operator's secret list: name=env:VAR or name=file:PATH,
// separated by commas. getenv and read fetch the values. Errors name the secret and
// where it should come from, never its value.
func ParseSecrets(spec string, getenv func(string) string, read func(string) ([]byte, error)) (map[string]string, error) {
	out := map[string]string{}
	for _, item := range split(spec) {
		name, src, ok := strings.Cut(item, "=")
		if !ok || !validSecretName(name) {
			return nil, fmt.Errorf("bad secret %q: want name=env:VAR or name=file:PATH, name in a-z 0-9 _ -", name)
		}
		var v string
		switch {
		case strings.HasPrefix(src, "env:"):
			v = getenv(src[4:])
		case strings.HasPrefix(src, "file:"):
			b, err := read(src[5:])
			if err != nil {
				return nil, fmt.Errorf("secret %q: cannot read its file", name)
			}
			v = strings.TrimRight(string(b), "\r\n")
		default:
			return nil, fmt.Errorf("bad secret %q: want name=env:VAR or name=file:PATH", name)
		}
		if v == "" {
			return nil, fmt.Errorf("secret %q is empty or not set", name)
		}
		out[name] = v
	}
	return out, nil
}

// Split cuts a comma list, dropping blanks.
func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Split is split, exported for main.
func Split(s string) []string { return split(s) }
