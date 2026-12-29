package httpx

import (
	"fmt"
	"strings"
)

// ParseSecrets reads the operator's secret list: name=env:VAR or name=file:PATH,
// separated by commas, each optionally followed by @host|*.suffix|... (see
// ParseBindings). getenv and read fetch the values. Errors name the secret and
// where it should come from, never its value.
func ParseSecrets(spec string, getenv func(string) string, read func(string) ([]byte, error)) (map[string]string, error) {
	out := map[string]string{}
	for _, item := range split(spec) {
		item, _ = cutBinding(item)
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

// cutBinding splits "name=src@a|b" at the last "@". shortcut: a file path holding "@"
// is misread (startup then fails loudly); give such a file a binding or rename it.
func cutBinding(item string) (rest, hosts string) {
	if i := strings.LastIndex(item, "@"); i >= 0 {
		return item[:i], item[i+1:]
	}
	return item, ""
}

// Binding is the hosts one secret may be sent to: exact names and *.suffix entries.
type Binding []rule

// ParseBindings reads the optional "@host1|*.suffix" tail of each secret in spec (the
// -http-secrets text). A secret without a tail has no entry: it may go to any allowed
// host. IPv6 literals cannot be bound (their ':' is rejected). A bad or empty tail is an error that names the secret, not the hosts.
func ParseBindings(spec string) (map[string]Binding, error) {
	out := map[string]Binding{}
	for _, item := range split(spec) {
		rest, hosts := cutBinding(item)
		if rest == item {
			continue
		}
		name, _, _ := strings.Cut(rest, "=")
		entries := strings.Split(hosts, "|")
		for _, e := range entries {
			if strings.ContainsAny(e, ":/") {
				return nil, fmt.Errorf("secret %q: host binding takes host or *.suffix, no scheme, port or IPv6 literal", name)
			}
		}
		p, err := ParseAllow(entries, nil)
		if err != nil {
			return nil, fmt.Errorf("secret %q: bad host binding", name)
		}
		out[name] = p.rules
	}
	return out, nil
}

// Allows reports whether host (as parsed from the URL) is in the binding.
func (b Binding) Allows(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, r := range b {
		if r.matches(host) {
			return true
		}
	}
	return false
}
