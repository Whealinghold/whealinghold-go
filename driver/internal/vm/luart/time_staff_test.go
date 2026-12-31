package luart

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// The staff command /time (doc/lib/calendar.md, "Staff commands"): lode/cmds/players/staff_time.lua.

// staffWorld boots verbWorld with alice (site_owner), and bob who is given a role at once.
func staffWorld(t *testing.T, extra map[string]string, pre func(*timeHost)) *timeHost {
	t.Helper()
	h := verbWorld(t, extra, pre)
	h.join(2, "bob", "bob", true)
	h.take(2)
	return h
}

func (h *timeHost) become(role string) {
	h.t.Helper()
	arEv(h, `M.players[2].role = "`+role+`" return "ok"`)
}

func (h *timeHost) bob(line string) string {
	h.t.Helper()
	h.take(2)
	h.line(2, line)
	return strings.TrimSpace(h.take(2))
}

func TestTimeStaffRoles(t *testing.T) {
	cases := []struct {
		role, line, want string
	}{
		{"player", "/time", "You may not do that."},
		{"player", "/time set earth 2024-1-1", "You may not do that."},
		{"moderator", "/time", "You may not do that."},
		{"wizard", "/time", "Clocks: ready"},
		{"wizard", "/time bogus", "Usage: /time"},
		{"wizard", "/time set earth 2024-1-1", "You may not do that."},
		{"wizard", "/time pause earth", "You may not do that."},
		{"wizard", "/time resume earth", "You may not do that."},
		{"wizard", "/time set", "You may not do that."}, // the permission is checked before the arguments
		{"arch_wizard", "/time pause earth", "You may not do that."},
		{"admin", "/time pause earth", "Done: pause earth."},
		{"site_owner", "/time pause earth", "Done: pause earth."},
	}
	for _, c := range cases {
		h := staffWorld(t, nil, nil)
		h.become(c.role)
		if got := h.bob(c.line); !strings.Contains(got, c.want) {
			t.Errorf("%s %q: got %q, want %q", c.role, c.line, got, c.want)
		}
		wantPaused := strings.HasPrefix(c.want, "Done")
		if got := h.ev(`return tostring(T.clocks.earth.rec.paused)`); (got == "true") != wantPaused {
			t.Errorf("%s %q: paused %s", c.role, c.line, got)
		}
		// only a character with build, but without time.set, who tried a change is audited as denied
		denied := (c.role == "wizard" || c.role == "arch_wizard") && strings.HasPrefix(c.want, "You may not")
		if denied {
			h.wantMetric("time_changes/denied", 1)
			if h.logged("time: bob refused") != 1 {
				t.Errorf("%s %q: want one refusal in the log: %v", c.role, c.line, h.sink.lines)
			}
		}
	}
}

func TestTimeStaffShowsTheClocks(t *testing.T) {
	h := staffWorld(t, map[string]string{
		// a bad clock is dropped and its reason kept for /time
		"game/config/clocks.lua": `return { default = "earth", clocks = { earth = {}, far = { calendar = "simple", rate = 2 },
  capped = { accuracy_max = "daypart" }, bad = { rate = 0 } } }`,
	}, nil)
	h.become("wizard")
	got := h.bob("/time")
	for _, want := range []string{
		"Clocks: ready",
		"earth: calendar standard, rate 1, running, ceiling exact, now 2023-November-14 22:13:20",
		"far: calendar simple, rate 2, running",
		"capped: calendar standard, rate 1, running, ceiling daypart, now 2023-November-14",
		"Last config error: ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("/time: %q missing from %q", want, got)
		}
	}
	if strings.Contains(got, "bad:") {
		t.Errorf("a dropped clock is listed: %q", got)
	}
	// the error names files: a player never sees it
	for _, line := range []string{"time", "date", "/time"} {
		h.become("player")
		if out := h.bob(line); strings.Contains(out, "config") || strings.Contains(out, "clocks.lua") {
			t.Errorf("player %q sees %q", line, out)
		}
	}
	// a paused clock and an unsaved state are shown
	h.say("/time pause far")
	h.become("wizard")
	if got := h.bob("/time"); !strings.Contains(got, "far: calendar simple, rate 2, paused") {
		t.Errorf("paused not shown: %q", got)
	}
}

func TestTimeStaffSet(t *testing.T) {
	cases := []struct {
		line, want string
		clock, now string // the clock afterwards: "y-m-d h:m:s" as Lua writes it
	}{
		{"/time set earth 2030-3-5 06:30", "Done: set earth.", "earth", "2030-3-5 6:30:0"},
		{"/time set earth 2030-03-05", "Done: set earth.", "earth", "2030-3-5 0:0:0"},
		{"/time set earth 2030-March-5 06:30:15", "Done: set earth.", "earth", "2030-3-5 6:30:15"},
		{"/time set earth 2030-march-5 23:59:59", "Done: set earth.", "earth", "2030-3-5 23:59:59"},
		{"/time SET earth 2030-2-29", "not valid on this calendar", "earth", "2023-11-14 22:13:20"},
		{"/time set far 12-Second-9 06:30", "Done: set far.", "far", "12-2-9 6:30:0"},
		{"/time set far 12-31-9", "not valid on this calendar", "far", "55-8-26 22:13:20"},
		{"/time set far 12-Thirtieth-9", "There is no month 'Thirtieth'.", "far", "55-8-26 22:13:20"},
		{"/time set far 12-Secnd-9", "did you mean 'second'", "far", "55-8-26 22:13:20"},
		{"/time set earth 2030-13-5", "not valid on this calendar", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 2030-3-32", "not valid on this calendar", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 2030-3-5 24:00", "not valid on this calendar", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 2030-3-5 06:60", "not valid on this calendar", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 0-1-1", "not valid on this calendar", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 99999999999999999-1-1", "Give the date as", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 99999999999999-1-1", "beyond what a clock can count", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 2030-3-5 6", "Give the time as", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 2030-3-5 6:30:", "Give the time as", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 2030-3-5 junk", "Give the time as", "earth", "2023-11-14 22:13:20"},
		{"/time set earth yesterday", "Give the date as", "earth", "2023-11-14 22:13:20"},
		{"/time set earth 2030/3/5", "Give the date as", "earth", "2023-11-14 22:13:20"},
		{"/time set earth", "Usage: /time", "earth", "2023-11-14 22:13:20"},
		{"/time set", "Usage: /time", "earth", "2023-11-14 22:13:20"},
		{"/time set mars 2030-3-5", "There is no clock 'mars'.", "earth", "2023-11-14 22:13:20"},
		{"/time set eart 2030-3-5", "did you mean 'earth'", "earth", "2023-11-14 22:13:20"},
		{"/time set ear<b>th 2030-3-5", "There is no clock", "earth", "2023-11-14 22:13:20"},
	}
	for _, c := range cases {
		h := staffWorld(t, nil, nil)
		h.become("admin")
		saves := h.saveCall
		got := h.bob(c.line)
		if !strings.Contains(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.line, got, c.want)
		}
		if d := h.date(c.clock); d != c.now {
			t.Errorf("%q: %s is %s, want %s", c.line, c.clock, d, c.now)
		}
		done := strings.HasPrefix(c.want, "Done")
		if (h.saveCall > saves) != done {
			t.Errorf("%q: saves %d -> %d, done %v", c.line, saves, h.saveCall, done)
		}
		if done {
			h.wantMetric("time_changes/set", 1)
			if h.logged("time: bob set "+c.clock) != 1 {
				t.Errorf("%q: audit line missing: %v", c.line, h.sink.lines)
			}
		} else {
			h.wantMetric("time_changes/set", 0)
			h.wantMetric("time_changes/denied", 0)
		}
	}
}

func TestTimeStaffSetIsSavedAndRuns(t *testing.T) {
	h := staffWorld(t, nil, nil)
	h.become("admin")
	h.bob("/time set earth 2030-3-5 06:30")
	if got := h.say("date"); got != "It is Tuesday, 5 March 2030." {
		t.Errorf("player date: %q", got)
	}
	if got := h.say("time"); got != "It is 06:30:00." {
		t.Errorf("player time: %q", got)
	}
	rec := h.record("earth")
	if rec["anchor_real"] != float64(h.unix()) {
		t.Errorf("saved record: %v", rec)
	}
	h.now = h.now.Add(90 * time.Second)
	if got := h.date("earth"); got != "2030-3-5 6:31:30" {
		t.Errorf("after 90 s: %s", got)
	}
	// the other clock was not touched, and it survives a restart with the new anchor
	h2 := newTime(t, verbFiles(nil), nil, h)
	if got := h2.date("earth"); got != "2030-3-5 6:31:30" {
		t.Errorf("after restart: %s", got)
	}
}

func TestTimeStaffPauseResume(t *testing.T) {
	h := staffWorld(t, nil, nil)
	h.become("admin")
	steps := []struct{ line, want string }{
		{"/time resume earth", "That clock is not paused."},
		{"/time pause earth", "Done: pause earth."},
		{"/time pause earth", "That clock is already paused."},
		{"/time pause", "Usage: /time"},
		{"/time pause nowhere", "There is no clock 'nowhere'."},
		{"/time resume nowhere", "There is no clock 'nowhere'."},
	}
	h.now = h.now.Add(0)
	frozen := ""
	for i, s := range steps {
		if got := h.bob(s.line); !strings.Contains(got, s.want) {
			t.Errorf("%q: got %q, want %q", s.line, got, s.want)
		}
		if i == 1 {
			frozen = h.date("earth")
			h.now = h.now.Add(time.Hour)
		}
	}
	if got := h.date("earth"); got != frozen {
		t.Errorf("a paused clock moved: %s -> %s", frozen, got)
	}
	if got := h.say("time"); got != "It is 22:13:20." {
		t.Errorf("a player sees the paused time: %q", got)
	}
	if got := h.bob("/time"); !strings.Contains(got, "earth: calendar standard, rate 1, paused") {
		t.Errorf("/time: %q", got)
	}
	if got := h.bob("/time resume earth"); !strings.Contains(got, "Done: resume earth.") {
		t.Errorf("resume: %q", got)
	}
	h.now = h.now.Add(time.Minute)
	if got := h.date("earth"); got != "2023-11-14 22:14:20" {
		t.Errorf("after resume and a minute: %s", got)
	}
	h.wantMetric("time_changes/pause", 1)
	h.wantMetric("time_changes/resume", 1)
	h.wantMetric("time_changes/refused", 4)
	if h.logged("time: bob pause earth") != 1 || h.logged("time: bob resume earth") != 1 {
		t.Errorf("audit lines: %v", h.sink.lines)
	}
}

// Staff never get a Lua error from the clock name: a name too long or odd is only a message.
func TestTimeStaffOddNames(t *testing.T) {
	h := staffWorld(t, nil, nil)
	h.become("admin")
	for _, l := range []string{"/time pause " + strings.Repeat("x", 500), "/time set \x01\x02 2030-1-1", "/time resume <b>x"} {
		got := h.bob(l)
		if !strings.Contains(got, "There is no clock") || len(got) > 200 {
			t.Errorf("%q: %q", l, got)
		}
	}
	if h.logged("time: bob") != 0 {
		t.Errorf("a refused change was logged as a change: %v", h.sink.lines)
	}
}

func TestTimeStaffWhileLoadingOrHeld(t *testing.T) {
	h := staffWorld(t, nil, func(h *timeHost) { h.loadErr = errors.New("database error") })
	h.become("admin")
	if st := h.state(); st == "ready" {
		t.Fatalf("state %s", st)
	}
	for _, l := range []string{"/time set earth 2030-1-1", "/time pause earth", "/time resume earth"} {
		got := h.bob(l)
		if !strings.Contains(got, "unavailable") && !strings.Contains(got, "still loading") {
			t.Errorf("%q: %q", l, got)
		}
	}
	h.wantMetric("time_changes/refused", 3)
	if got := h.bob("/time"); !strings.Contains(got, "Clocks: ") || !strings.Contains(got, "writes held") {
		t.Errorf("/time while held: %q", got)
	}
	if h.saveCall != 0 {
		t.Errorf("wrote %d times while held", h.saveCall)
	}
}

// A game with its own role table has /time set only if it gives a role time.set.
func TestTimeStaffCustomRoles(t *testing.T) {
	roles := func(extra string) map[string]string {
		return map[string]string{"game/config/accounts.lua": `return {
  roles = { player = {}, builder = { "build"` + extra + ` } }, role_order = { "player", "builder" },
  first_account_role = "builder" }`}
	}
	h := verbWorld(t, roles(""), nil)
	if got := h.say("/time"); !strings.Contains(got, "Clocks: ready") {
		t.Errorf("build alone shows the clocks: %q", got)
	}
	if got := h.say("/time pause earth"); got != "You may not do that." {
		t.Errorf("without time.set: %q", got)
	}
	h.wantMetric("time_changes/denied", 1)
	h = verbWorld(t, roles(`, "time.set"`), nil)
	if got := h.say("/time pause earth"); got != "Done: pause earth." {
		t.Errorf("with time.set: %q", got)
	}
}

// The shipped roles: time.set is in admin and site_owner, in the shipped file and in the built-in
// defaults the settings use when the config is empty.
func TestTimeStaffShippedRoles(t *testing.T) {
	h := verbWorld(t, nil, nil)
	got := h.ev(`local S = load_object("lode/daemons/settings").get()
local out = {}
for _, r in ipairs(S.role_order) do
  local has = false
  for _, p in ipairs(S.roles[r]) do if p == "time.set" then has = true end end
  out[#out + 1] = r .. "=" .. tostring(has)
end
return table.concat(out, " ")`)
	want := "player=false moderator=false wizard=false arch_wizard=false admin=true site_owner=true"
	if got != want {
		t.Errorf("empty config: %s", got)
	}
	// the shipped defaults file lists it for exactly the same two roles
	src, err := os.ReadFile("../../../../lib/lode/defaults/accounts.lua")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(src), "\n") {
		r := strings.TrimSpace(line)
		for _, role := range []string{"player", "moderator", "wizard", "arch_wizard", "admin", "site_owner"} {
			if strings.HasPrefix(r, role+" = {") {
				want := role == "admin" || role == "site_owner"
				if strings.Contains(r, `"time.set"`) != want {
					t.Errorf("defaults/accounts.lua %s: %s", role, r)
				}
			}
		}
	}
}
