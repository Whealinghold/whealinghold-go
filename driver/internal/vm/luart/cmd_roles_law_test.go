package luart

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/metrics"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// CommandRoleLaw: the real lode/cmds/cmd.lua and command.lua with the six shipped roles. Each role
// has a folder of test commands (a plain verb with an alias, a slash verb), and the top folder has
// two that a permission also grants (perm "bug.manage", which every role but the lowest holds in
// the shipped defaults). A random role types a random line: a verb, an alias or a slash verb in
// any case, with spaces around and words after, or a word that is no command. The Go model of
// doc/lib/commands.md says: a role runs the folder of its rank and every folder below, and any
// command whose permission it holds; a command above it is chat if it is a plain word (Cmd.run
// returns false and says nothing), and refused if it is a slash verb ("You may not do that.");
// an unknown word is chat. A command that runs is told its verb in lower case and the trimmed rest.
type CommandRoleLaw struct {
	rt    *Runtime
	probe *lua.LTable
	stats *cmdRoleStats
	bad   string
}

type cmdRoleStats struct{ ran, chat, refused, byPerm int }

var cmdRoleOrder = []string{"player", "moderator", "wizard", "arch_wizard", "admin", "site_owner"}

type cmdRoleCmd struct {
	file  string // the verb, which is the file name
	alias string
	slash bool
	rank  int  // 1 is the lowest role
	perm  bool // also granted by bug.manage
}

func cmdRoleCmds() []cmdRoleCmd {
	var out []cmdRoleCmd
	for i, r := range cmdRoleOrder {
		out = append(out,
			cmdRoleCmd{file: "p_" + r, alias: "a_" + r, rank: i + 1},
			cmdRoleCmd{file: "s_" + r, slash: true, rank: i + 1})
	}
	top := len(cmdRoleOrder)
	return append(out,
		cmdRoleCmd{file: "pperm", rank: top, perm: true},
		cmdRoleCmd{file: "sperm", slash: true, rank: top, perm: true})
}

func cmdRoleFiles() map[string]string {
	files := map[string]string{"t/probe.lua": `local Cmd = load_object("lode/cmds/cmd")
local P = {}
function P:run(master, role, line)
  local out = {} -- a table: a local captured by show() loses its writes after a deep call (see the notes)
  local who = { role = role, id = 1, name = function() return "tester" end,
    show = function(_, s) out[#out + 1] = s end }
  return tostring(Cmd.run(master, who, line)) .. "|" .. table.concat(out)
end
return P`}
	body := func(c cmdRoleCmd) string {
		s := `local Command = inherit("lode/cmds/command")
local C = setmetatable({}, { __index = Command })
C.needs_room = false
`
		if c.slash {
			s += "C.slash = true\n"
		}
		if c.alias != "" {
			s += fmt.Sprintf("C.aliases = { %q }\n", c.alias)
		}
		if c.perm {
			s += "C.perm = \"bug.manage\"\n"
		}
		return s + `function C:run(who, rest, ctx) who:show("ran:" .. self.name .. ":" .. ctx.verb .. ":" .. rest .. "\n") end
return C`
	}
	for _, c := range cmdRoleCmds() {
		folder := cmdRoleOrder[c.rank-1] + "s"
		files["game/cmds/"+folder+"/"+c.file+".lua"] = body(c)
	}
	return files
}

func (l *CommandRoleLaw) Runs() int { return 60 }

func (l *CommandRoleLaw) Given() error { l.bad = ""; return nil }

func (l *CommandRoleLaw) type_(role string, rank int, seed int, pick int, junk bool) {
	rng := rand.New(rand.NewSource(int64(seed)))
	cmds := cmdRoleCmds()
	c := cmds[pick%len(cmds)]
	verb := c.file
	if c.alias != "" && rng.Intn(2) == 0 {
		verb = c.alias
	}
	if c.slash {
		verb = "/" + verb
	}
	typed := verb
	switch rng.Intn(3) {
	case 0:
		typed = strings.ToUpper(verb)
	case 1:
		typed = strings.ToUpper(verb[:1]) + verb[1:]
	}
	rest := ""
	if rng.Intn(2) == 0 {
		rest = "x  y"
	}
	line := strings.Repeat(" ", rng.Intn(3)) + typed
	if rest != "" {
		line += strings.Repeat(" ", 1+rng.Intn(2)) + rest
	}
	line += strings.Repeat(" ", rng.Intn(3))

	var want string
	switch {
	case junk:
		line = []string{"hello there", "/nosuch now", "p_nobody", "a_player2"}[pick%4]
		want = "false|"
		l.stats.chat++
	case rank >= c.rank:
		want = "true|ran:" + c.file + ":" + strings.ToLower(verb) + ":" + rest + "\n"
		l.stats.ran++
	case c.perm && role != "player":
		want = "true|ran:" + c.file + ":" + strings.ToLower(verb) + ":" + rest + "\n"
		l.stats.ran++
		l.stats.byPerm++
	case c.slash:
		want = "true|You may not do that.\n"
		l.stats.refused++
	default:
		want = "false|"
		l.stats.chat++
	}
	got, err := call(l.rt, l.probe, "run", l.rt.master, lua.LString(role), lua.LString(line))
	if err != nil {
		l.bad = fmt.Sprintf("%s typed %q: %v", role, line, err)
	} else if got != want && l.bad == "" {
		l.bad = fmt.Sprintf("%s typed %q: got %q, want %q", role, line, got, want)
	}
}

func (l *CommandRoleLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("type", lexlegis.Inputs{
			lexlegis.In("role", gen.Choice(cmdRoleOrder)), lexlegis.In("seed", gen.Int(0, 1<<30)),
			lexlegis.In("pick", gen.Int(0, 1000)), lexlegis.In("junk", gen.Bool()),
		}, func(role string, seed, pick int, junk bool) {
			rank := 0
			for i, r := range cmdRoleOrder {
				if r == role {
					rank = i + 1
				}
			}
			l.type_(role, rank, seed, pick, junk)
		}),
	}
}

func (l *CommandRoleLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func TestCommandRoleLaw(t *testing.T) {
	discardLog(t)
	rt, _, _ := realRT(t, cmdRoleFiles())
	probe := mustClone(t, rt, "t/probe")
	stats := &cmdRoleStats{}
	short := func() bool { return stats.ran < 20 || stats.chat < 20 || stats.refused < 5 || stats.byPerm < 5 }
	reach(t, func() {
		lexlegis.Run(t, func() *CommandRoleLaw { return &CommandRoleLaw{rt: rt, probe: probe, stats: stats} })
	}, func() bool { return !short() })
	t.Logf("command role law: %+v", *stats)
	if short() {
		t.Errorf("the law did not reach every outcome: %+v", *stats)
	}
}

// cmdMetricHost records the lib's metrics (the efuns metric_count and the others).
type cmdMetricHost struct {
	*recorder
	m map[string]float64
}

func (h *cmdMetricHost) Metric(kind, name, label string, v float64) error {
	if kind == "gauge" {
		h.m[name+"/"+label] = v
	} else {
		h.m[name+"/"+label] += v
	}
	return nil
}

// Every command that runs is counted by name and by role, and a refused slash command is counted
// as denied; a word that is chat, or a command above the role, counts nothing.
func TestCommandMetrics(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	for name, src := range cmdRoleFiles() {
		write(t, dir, name, src)
	}
	h := &cmdMetricHost{recorder: &recorder{sent: map[vm.ConnID]string{}}, m: map[string]float64{}}
	rt, err := New(Config{LibDir: dir, Master: "game/master"}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	probe := mustClone(t, rt, "t/probe")
	for _, step := range []struct{ role, line string }{
		{"wizard", "p_player"}, {"wizard", "A_PLAYER"}, {"wizard", "p_wizard"}, // three runs
		{"player", "p_wizard"},    // chat: counts nothing
		{"player", "/s_wizard"},   // refused
		{"moderator", "/s_admin"}, // refused
		{"player", "hello there"}, // chat
		{"admin", "/s_player"},    // run, as the slash verb
		{"player", "pperm"},       // above the role, no permission: chat
		{"moderator", "pperm"},    // above the role, but bug.manage grants it: runs
	} {
		if _, err := call(rt, probe, "run", rt.master, lua.LString(step.role), lua.LString(step.line)); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]float64{
		"command/p_player": 2, "command/p_wizard": 1, "command/s_player": 1, "command/pperm": 1,
		"command_role/wizard": 3, "command_role/admin": 1, "command_role/moderator": 1,
		"command_denied/s_wizard": 1, "command_denied/s_admin": 1,
	}
	for k, v := range want {
		if h.m[k] != v {
			t.Errorf("metric %s = %v, want %v", k, h.m[k], v)
		}
	}
	for k := range h.m {
		if _, ok := want[k]; !ok && strings.HasPrefix(k, "command") {
			t.Errorf("unexpected metric %s = %v", k, h.m[k])
		}
	}
}

// The command counts reach the real /metrics page, under the names the guide gives
// (doc/driver/operations.md): the lib's metric_count goes through the driver's own LibMetrics.
type cmdPageHost struct {
	*recorder
	set *metrics.Set
}

func (h *cmdPageHost) Metric(kind, name, label string, v float64) error {
	return h.set.Lib.Record(kind, name, label, v)
}

func TestCommandMetricsOnThePage(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	for name, src := range cmdRoleFiles() {
		write(t, dir, name, src)
	}
	h := &cmdPageHost{recorder: &recorder{sent: map[vm.ConnID]string{}}, set: metrics.NewSet()}
	rt, err := New(Config{LibDir: dir, Master: "game/master"}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	probe := mustClone(t, rt, "t/probe")
	for _, line := range []string{"p_player", "p_player", "/s_wizard"} {
		if _, err := call(rt, probe, "run", rt.master, lua.LString("player"), lua.LString(line)); err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	metrics.Sources{Set: h.set, Heartbeat: time.Second}.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	page := w.Body.String()
	for _, want := range []string{
		`# TYPE wheal_lib_command counter`, `wheal_lib_command{label="p_player"} 2`,
		`# TYPE wheal_lib_command_role counter`, `wheal_lib_command_role{label="player"} 2`,
		`# TYPE wheal_lib_command_denied counter`, `wheal_lib_command_denied{label="s_wizard"} 1`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
}
