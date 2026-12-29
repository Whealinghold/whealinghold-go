package loop

import (
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Whealinghold/whealinghold-go/driver/internal/telnet"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// MSSP limits for what the lib adds. The telnet package caps the whole block too.
const (
	msspLibEvery = time.Minute // how often the lib is asked for extras
	maxMSSPExtra = 32          // extra variables kept
	maxMSSPName  = 64          // bytes
	maxMSSPValue = 256         // bytes
)

// refreshMSSP rebuilds the snapshot the connection goroutines answer MSSP requests from.
// The driver's own variables are fresh on every call; the lib is asked at start and then
// at most once a minute, as an apply, so a connection goroutine never calls the lib.
func (g *game) refreshMSSP(force bool) {
	if g.cfg.MSSP == nil {
		return
	}
	if p, ok := g.rt.(vm.MSSPProvider); ok && (force || time.Since(g.msspLibAt) >= msspLibEvery) {
		g.msspLibAt = time.Now()
		extra, err := p.MSSP()
		if err != nil {
			slog.Warn("mssp apply failed", "err", err) // only logged: it is not worth a lib_error
		}
		g.msspExtra = boundMSSP(extra)
	}
	vars := append([]telnet.MSSPVar(nil), g.cfg.MSSPVars...)
	vars = append(vars,
		telnet.MSSPVar{Name: "PLAYERS", Value: strconv.Itoa(len(g.conns))},
		telnet.MSSPVar{Name: "UPTIME", Value: strconv.FormatInt(g.started.Unix(), 10)})
	own := make(map[string]bool, len(vars))
	for _, v := range vars {
		own[strings.ToUpper(v.Name)] = true
	}
	for _, v := range g.msspExtra {
		if !own[strings.ToUpper(v.Name)] { // the driver's keys win
			vars = append(vars, v)
		}
	}
	g.cfg.MSSP.Set(vars)
}

// boundMSSP keeps at most maxMSSPExtra pairs, in name order, with names and values cut
// to their limits. Empty names are dropped; telnet.MSSP strips the marker bytes.
func boundMSSP(m map[string]string) []telnet.MSSPVar {
	names := make([]string, 0, len(m))
	for n := range m {
		if n != "" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	names = names[:min(len(names), maxMSSPExtra)]
	out := make([]telnet.MSSPVar, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		cut := cutRunes(n, maxMSSPName)
		if k := strings.ToLower(cut); !seen[k] {
			seen[k] = true
			out = append(out, telnet.MSSPVar{Name: cut, Value: cutRunes(m[n], maxMSSPValue)})
		}
	}
	return out
}

// cutRunes cuts s to at most limit bytes without splitting a UTF-8 character.
func cutRunes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
