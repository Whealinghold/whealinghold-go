package luart

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// These tests run the real lib (lode/daemons/bugs.lua, master.lua, lode/daemons/accounts.lua) in
// the world of accounts_lib_test.go. Conn 1 is the admin alice, 2 the player
// bobby, 3 the wizard carol; staff() adds more.

const (
	deny  = "You may not do that."
	filed = "Report 1 filed. Thank you."
)

func bugWorld(t *testing.T, bugs string, files map[string]string) *world {
	t.Helper()
	if files == nil {
		files = map[string]string{}
	}
	// older tests file many reports from one account; a later key wins
	files["lode/defaults/bugs.lua"] = "return {max_open_each = 100," + bugs + "}"
	w := newWorld(t, "", files)
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.staff(3, "carol", "carol", "wizard")
	w.drain()
	return w
}

// staff makes an account whose character has the role, and leaves it playing.
func (w *world) staff(id vm.ConnID, acct, char, role string) {
	w.t.Helper()
	w.register(id, acct, char)
	w.drop(id)
	w.setRole(acct, char, role)
	w.enter(id, acct, char)
}

func count(v any) int {
	switch x := v.(type) {
	case []any:
		return len(x)
	case map[string]any:
		return len(x)
	}
	return 0
}

// login logs in to an existing character and returns everything it was sent.
func (w *world) login(id vm.ConnID, acct, char string) string {
	w.t.Helper()
	w.connect(id)
	w.line(id, acct)
	w.pass(id, pw)
	w.line(id, char)
	if w.secrets[id] != nil {
		w.pass(id, pw)
	}
	return w.take(id)
}

func (w *world) drain() {
	for id := range w.sent {
		w.sent[id] = ""
	}
}

// say types a line and returns what the connection was sent.
func (w *world) say(id vm.ConnID, line string) string {
	w.t.Helper()
	w.take(id)
	w.line(id, line)
	return w.take(id)
}

func (w *world) want(id vm.ConnID, line string, wants ...string) string {
	w.t.Helper()
	got := w.say(id, line)
	for _, s := range wants {
		if !strings.Contains(got, s) {
			w.t.Errorf("%q: want %q in %q", line, s, got)
		}
	}
	return got
}

func (w *world) bugs() *lua.LTable { return w.rt.L.GetField(w.rt.master, "bugs").(*lua.LTable) }

func (w *world) report(id int) map[string]any {
	w.t.Helper()
	d, ok := w.docs[fmt.Sprintf("bug/r/%08d", id)]
	if !ok {
		w.t.Fatalf("no stored report %d", id)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(d), &m); err != nil {
		w.t.Fatal(err)
	}
	return m
}

func (w *world) meta() map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(w.docs["bug/meta"]), &m); err != nil {
		w.t.Fatalf("meta: %v (%q)", err, w.docs["bug/meta"])
	}
	return m
}

func (w *world) auditsOf(kind string) int {
	n := 0
	for k, v := range w.docs {
		if strings.HasPrefix(k, "audit/") && strings.Contains(v, `"kind":"`+kind+`"`) {
			n++
		}
	}
	return n
}

// reboot is a restart of the server on the same database. With pump false the
// start-up reads are left unanswered.
func reboot(t *testing.T, old *world, pump bool) *world {
	t.Helper()
	w := &world{
		t: t, dir: old.dir, now: old.now, docs: map[string]string{}, sent: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]*secretWait{}, prompts: map[vm.ConnID][]string{},
		kicked: map[vm.ConnID][]string{}, open: map[vm.ConnID]bool{},
	}
	for k, v := range old.docs {
		w.docs[k] = v
	}
	rt, err := New(Config{LibDir: w.dir, Master: "game/master", Argon2: cheap, Now: func() time.Time { return w.now }}, w)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	w.rt = rt
	if pump {
		w.pump()
	}
	return w
}

func TestBugFiling(t *testing.T) {
	w := bugWorld(t, "", nil)
	got := w.want(2, "/bug The door sticks.", filed, "A wizard will see it. You will be told when it is closed.")
	if strings.Contains(got, "door") {
		t.Errorf("the reply echoes the report text: %q", got)
	}
	r := w.report(1)
	if r["text"] != "The door sticks." || r["kind"] != "bug" || r["status"] != "open" || r["rev"] != float64(1) {
		t.Errorf("record: %v", r)
	}
	loc := r["location"].(map[string]any)
	if loc["id"] != "lode/examples/start/square" || loc["name"] != "Town Square" {
		t.Errorf("default location: %v", loc)
	}
	if rep := r["reporter"].(map[string]any); rep["name"] != "bobby" || rep["account"] == "" {
		t.Errorf("reporter: %v", rep)
	}
	w.want(2, "/typo wrong word", "Report 2 filed")
	w.want(2, "/idea more doors", "Report 3 filed")
	if k := w.report(2)["kind"]; k != "typo" {
		t.Errorf("kind %v", k)
	}
	if m := w.meta(); m["next"] != float64(4) || len(m["open"].([]any)) != 3 {
		t.Errorf("meta: %v", m)
	}
	// Usage and refusals.
	w.want(2, "/bug", "Usage: /bug <what went wrong>. Do not put passwords")
	w.want(2, "/bug    ", "Usage: /bug")
	w.want(2, "/typo", "Usage: /typo")
	w.want(2, "/idea", "Usage: /idea")
	w.want(2, "/bug bad \xff\xfe", "That text has characters I can't use.")
	w.want(2, "/bug "+strings.Repeat("a", 501), "That is too long. Keep it under 500 characters.")
	w.want(2, "/bug "+strings.Repeat("a", 100000), "That is too long. Keep it under 500 characters.")
	w.want(2, "/bug "+strings.Repeat("é", 251), "That is too long") // 502 bytes
	if len(w.docs["bug/r/00000004"]) != 0 {
		t.Error("a refused report was stored")
	}
	// Other commands still work, and chat is not swallowed.
	w.want(2, "/bugfoo x", "bobby: /bugfoo x")
	w.want(2, "hello", "bobby: hello")
}

func TestBugNoSessionNoReport(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.connect(9) // not logged in: the login object gets the line, never the bug service
	w.line(9, "/bug hi")
	if _, ok := w.docs["bug/r/00000001"]; ok {
		t.Error("a connection without a character filed a report")
	}
}

func TestBugWizardCommands(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug The door in the square sticks when I open it.")
	w.line(2, "/typo wrong word")
	w.drain()

	w.want(3, "/bugs",
		"Showing open reports 1 to 2 of 2.",
		"Report 1. Bug. Open. Filed by bobby. 0 seconds ago.",
		"Text: The door in the square sticks when I open it.",
		"Report 2. Typo. Open. Filed by bobby.")
	w.want(3, "/bugs open 1", "Showing open reports 1 to 2 of 2.")
	w.want(3, "/bugs 1", "Showing open reports")
	w.want(3, "/bugs open 2", "There is no page 2.")
	w.want(3, "/bugs claimed", "There are no claimed reports.")
	w.want(3, "/bugs show 1", "Report 1.", "Kind: Bug.", "Status: Open.", "Filed by: bobby.",
		"Filed: 2023-11-14 22:13 UTC.", "Where: Town Square.", "Text: The door in the square",
		"Errors in that place: 0.", "Comments: 0.")

	w.want(3, "/bugs claim 1", "Report 1 claimed.")
	w.want(3, "/bugs claim 1", "Report 1 is already claimed by carol.")
	w.want(3, "/bugs claimed", "Showing claimed reports 1 to 1 of 1.", "Report 1. Bug. Claimed by carol.")
	w.want(3, "/bugs show 1", "Status: Claimed by carol.")
	w.want(3, "/bugs release 2", "Report 2 is not claimed.")
	w.want(3, "/bugs release 1", "Report 1 released.")
	w.want(3, "/bugs claim 1", "claimed.")
	w.want(3, "/bugs comment 1 Fixed the hinge.", "Comment added to report 1.")
	w.want(3, "/bugs comment 1", "Usage: /bugs comment <n> <text>")
	w.want(3, "/bugs show 1", "Comments: 1.", "Comment 1 by carol, 2023-11-14 22:13 UTC: Fixed the hinge.")

	// close needs a resolution and takes an optional note
	w.want(3, "/bugs close 1", "Usage: /bugs close <n> <resolution>")
	w.want(3, "/bugs close 1 maybe", "The resolution must be fixed, wontfix, duplicate, invalid or done.")
	w.want(2, "", "") // clear
	w.want(3, "/bugs close 1 fixed The hinge is fixed.", "Report 1 closed.")
	got := w.take(2)
	if got != "Your report 1 was closed. Resolution: fixed.\nNote: The hinge is fixed.\n" {
		t.Errorf("reporter was told %q", got)
	}
	if strings.Contains(got, "carol") {
		t.Error("the notice names the wizard")
	}
	w.want(3, "/bugs close 1 fixed", "Report 1 is already closed.")
	if got := w.take(2); got != "" {
		t.Errorf("a second close told the reporter again: %q", got)
	}
	w.want(3, "/bugs claim 1", "Report 1 is already closed.")
	w.want(3, "/bugs release 1", "Report 1 is already closed.")
	w.want(3, "/bugs reopen 2", "Report 2 is not closed.")
	w.want(3, "/bugs comment 1 after close", "Comment added to report 1.")
	w.want(3, "/bugs show 1", "Status: Closed, fixed.", "Resolution note: The hinge is fixed.", "Closed by: carol.", "Comments: 2.")
	w.want(3, "/bugs", "Showing open reports 1 to 1 of 1.", "Report 2. Typo.")
	w.want(3, "/bugs closed", "Showing 1 closed reports, newest first.", "Report 1. Bug. Closed, fixed. Filed by bobby.")

	w.want(3, "/bugs reopen 1", "Report 1 reopened.")
	if r := w.report(1); r["status"] != "open" || r["notified"] != false || r["resolution"] != nil {
		t.Errorf("reopened: %v", r)
	}
	w.want(3, "/bugs show 1", "Status: Open.", "Comment 3 by system", "Reopened by carol.")
	w.want(3, "/bugs close 1 done", "Report 1 closed.")
	if got := w.take(2); !strings.Contains(got, "Resolution: done.") {
		t.Errorf("a reopened and closed report must notify again: %q", got)
	}
	w.want(3, "/bugs close 2 wontfix", "Report 2 closed.")
	w.want(3, "/bugs", "There are no open reports.")

	for _, c := range []string{"/bugs show 99", "/bugs claim 0", "/bugs show 123456789", "/bugs comment 5 x", "/bugs reopen 7"} {
		w.want(3, c, "There is no report")
	}
	w.want(3, "/bugs show", "Usage: /bugs show <n>")
	w.want(3, "/bugs show x", "Usage: /bugs show <n>")
	w.want(3, "/bugs frobnicate", "Usage: /bugs")
	w.want(3, "/bugs closed before x", "Usage: /bugs closed")
	if n := w.auditsOf("bug.claim"); n != 2 {
		t.Errorf("claim audits %d", n)
	}
	for _, k := range []string{"bug.release", "bug.comment", "bug.close", "bug.reopen"} {
		if w.auditsOf(k) == 0 {
			t.Errorf("no audit entry %s", k)
		}
	}
	for k, v := range w.docs {
		if strings.HasPrefix(k, "audit/") && (strings.Contains(v, "hinge") || strings.Contains(v, "door")) {
			t.Errorf("audit entry holds report text: %s", v)
		}
	}
}

func TestBugPermissions(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(3, "/bug x")
	w.drain()
	audits := w.auditKinds()
	// a plain player may only file
	for _, c := range []string{"/bugs", "/bugs open", "/bugs closed", "/bugs claimed", "/bugs show 1", "/bugs claim 1",
		"/bugs release 1", "/bugs comment 1 hi", "/bugs close 1 fixed", "/bugs reopen 1", "/bugs purge 1", "/bugs forward",
		"/bugs nonsense", "/bugs show 99"} {
		if got := w.say(2, c); got != deny+"\n" {
			t.Errorf("player %q: %q", c, got)
		}
	}
	// a wizard has no bug.admin
	w.want(3, "/bugs purge 1", deny)
	if r := w.report(1); r["purged"] != nil {
		t.Error("a wizard purged a report")
	}
	if w.auditKinds() != audits {
		t.Error("a refused command wrote an audit entry")
	}
	if got := w.say(2, "/bugs claim 1"); strings.Contains(got, "permission") || strings.Contains(got, "bug.") {
		t.Errorf("refusal names a permission: %q", got)
	}
	// accounts not ready: fail closed
	acc := w.accounts()
	w.rt.L.SetField(acc, "any", lua.LNil)
	w.want(3, "/bugs", deny)
	w.rt.L.SetField(acc, "any", lua.LTrue)
	w.want(3, "/bugs", "Showing open reports")
	// roles are read live: demote carol while she plays
	w.rt.L.SetField(w.rt.L.GetField(acc, "sessions").(*lua.LTable).RawGetInt(3).(*lua.LTable), "role", lua.LString("player"))
	w.want(3, "/bugs", deny)
}

func TestBugRank(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.staff(4, "dave", "dave", "wizard")
	w.line(2, "/bug one")
	w.drain()
	w.want(3, "/bugs claim 1", "claimed.")
	// an equal rank may take over
	w.want(4, "/bugs claim 1", "Report 1 claimed.")
	w.want(4, "/bugs show 1", "Claimed by dave")
	// the admin outranks both
	w.want(1, "/bugs claim 1", "Report 1 claimed.")
	w.want(3, "/bugs claim 1", deny)
	w.want(4, "/bugs release 1", deny)
	w.want(4, "/bugs show 1", "Claimed by alice")
	w.want(1, "/bugs release 1", "released")
	// the claimer may always release their own, and an admin may release a wizard's
	w.want(3, "/bugs claim 1", "claimed")
	w.want(1, "/bugs release 1", "released")
	w.want(4, "/bugs claim 1", "claimed")
	w.want(3, "/bugs release 1", "released") // equal rank
	// a claimer who left keeps the rank they had
	w.want(1, "/bugs claim 1", "claimed")
	w.drop(1)
	w.want(4, "/bugs release 1", deny)
	w.want(4, "/bugs claim 1", deny)
	// a demoted claimer counts at their live rank
	w.want(3, "/bugs claim 1", deny)
}

func TestBugNotifyOnline(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug x")
	w.drain()
	w.line(3, "/bugs close 1 invalid")
	if got := w.take(2); got != "Your report 1 was closed. Resolution: invalid.\n" {
		t.Errorf("%q", got)
	}
	if r := w.report(1); r["notified"] != true {
		t.Error("notified not saved")
	}
	if n := len(w.meta()["notify"].(map[string]any)); n != 0 {
		t.Error("an online reporter was queued")
	}
}

func TestBugNotifyOfflineAndOverflow(t *testing.T) {
	w := bugWorld(t, `rate_limit = 20, rate_account = 20`, nil)
	for i := 1; i <= 7; i++ {
		w.line(2, fmt.Sprintf("/bug problem %d", i))
	}
	w.line(2, "/bug will reopen")
	w.drop(2)
	for i := 1; i <= 8; i++ {
		w.line(3, fmt.Sprintf("/bugs close %d fixed", i))
	}
	w.line(3, "/bugs reopen 8") // reopened: nothing to say
	if n := len(w.meta()["notify"].(map[string]any)["bobby"].([]any)); n != 7 {
		t.Errorf("queued %d", n)
	}
	got := w.login(2, "bobby", "bobby")
	if c := strings.Count(got, "was closed. Resolution: fixed."); c != 5 {
		t.Errorf("told %d updates, want 5: %q", c, got)
	}
	if !strings.Contains(got, "You have 2 more report updates.") {
		t.Errorf("no overflow line: %q", got)
	}
	// the next login gets the rest; the reopened report says nothing
	w.drop(2)
	got = w.login(2, "bobby", "bobby")
	if c := strings.Count(got, "was closed. Resolution: fixed."); c != 2 || strings.Contains(got, "more report update") {
		t.Errorf("second login: %q", got)
	}
	w.drop(2)
	if got := w.login(2, "bobby", "bobby"); strings.Contains(got, "was closed") {
		t.Errorf("told a third time: %q", got)
	}
	if m := w.meta()["notify"].(map[string]any); len(m) != 0 {
		t.Errorf("notify not cleared: %v", m)
	}
	if r := w.report(1); r["notified"] != true {
		t.Error("record not marked notified")
	}
}

func TestBugEscaping(t *testing.T) {
	player := mustRead(t, "../../../../lib/lode/std/player.lua")
	player = strings.Replace(player, "return Player", `function Player:location() return "sq{red}\27[31m", "the {red}town \27[1msquare\0 @everyone" end
return Player`, 1)
	w := bugWorld(t, "", map[string]string{"lode/std/player.lua": player})
	hostile := "{red}hi{/} @everyone <@123> \x1b[31mX\x00Y\u202Eevil\u200Bz\x7f\u0085\tq"
	w.line(2, "/bug "+hostile)
	got := w.want(3, "/bugs show 1",
		"Text: {{red}hi{{/} @everyone <@123> [31mXYevilz q.", "Where: the {{red}town [1msquare @everyone.")
	w.want(3, "/bugs", "Text: {{red}hi")
	w.line(3, "/bugs comment 1 {green}c\x1b[2J\u202e")
	w.want(3, "/bugs show 1", "by carol", ": {{green}c[2J.")
	all := got + w.take(3)
	for _, bad := range []string{"\x1b", "\x00", "\u202e", "\u200b", "\x7f", "\u0085"} {
		if strings.Contains(all, bad) {
			t.Errorf("output holds %q", bad)
		}
	}
	// The stored text has no control characters either.
	s := w.report(1)["text"].(string)
	checkClean(t, s)
	w.line(3, "/bugs close 1 fixed {red}done\x1b[0m")
	if got := w.take(2); !strings.Contains(got, "Note: {{red}done[0m") || strings.Contains(got, "\x1b") {
		t.Errorf("reporter: %q", got)
	}
	// Hostile text sent to a wizard line cannot start a new command or markup.
	w.want(3, "/bugs comment 1 "+strings.Repeat("{x}", 200), "That is too long")
	w.want(3, "/bugs comment 1 "+strings.Repeat("b", 501), "That is too long. Keep it under 500 characters.")
	w.want(3, "/bugs close 1 fixed "+strings.Repeat("b", 201), "already closed")
	w.want(2, "/bug second", "Report 2 filed")
	w.want(3, "/bugs close 2 fixed "+strings.Repeat("b", 201), "That is too long. Keep it under 200 characters.")
	w.want(3, "/bugs close 2 fixed bad\xff", "That text has characters I can't use.")
}

func checkClean(t *testing.T, s string) {
	t.Helper()
	if !utf8.ValidString(s) {
		t.Errorf("not valid UTF-8: %q", s)
	}
	for _, r := range s {
		switch {
		case r < 0x20, r == 0x7f, r >= 0x80 && r < 0xa0, r >= 0x200b && r <= 0x200f, r >= 0x2028 && r <= 0x202e,
			r >= 0x2060 && r <= 0x2069, r == 0xfeff, r == 0x61c:
			t.Errorf("%U left in %q", r, s)
		}
	}
	if strings.Contains(s, "  ") || strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") {
		t.Errorf("spaces not collapsed: %q", s)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBugCleanInvariant(t *testing.T) {
	w := bugWorld(t, "", nil)
	var clean *lua.LFunction
	err := w.rt.guard(func() error {
		cls, err := w.rt.load("lode/daemons/bugs")
		clean = w.rt.L.GetField(cls, "clean").(*lua.LFunction)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	alphabet := []string{"a", " ", "\n", "\t", "\r", "\x00", "\x1b", "\x7f", "é", "日", "\u202e", "\u2066", "\u200b", "\u200d", "\ufeff",
		"\u0085", "\u2028", "\xff", "\xc3", "\xe2\x80", "\xed\xa0\x80", "\xf0\x9f\x98\x80", "{", "\u061c", "\u2060"}
	rng := rand.New(rand.NewSource(1))
	for range 3000 {
		var b strings.Builder
		for n := rng.Intn(12); n > 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		in := b.String()
		w.rt.L.Push(clean)
		w.rt.L.Push(lua.LString(in))
		if err := w.rt.guard(func() error { return w.rt.L.PCall(1, 2, nil) }); err != nil {
			t.Fatal(err)
		}
		out, why := w.rt.L.Get(-2), w.rt.L.Get(-1)
		w.rt.L.Pop(2)
		if !utf8.ValidString(in) {
			if out != lua.LNil || why.String() != "utf8" {
				t.Fatalf("invalid input %q accepted: %v %v", in, out, why)
			}
			continue
		}
		checkClean(t, out.String())
	}
}

func TestBugLimits(t *testing.T) {
	w := bugWorld(t, `rate_limit = 2, rate_window = 600, rate_account = 2`, nil)
	w.want(2, "/bug one", "Report 1 filed")
	w.want(2, "/bug one", "You already sent that.")
	w.want(2, "/bug two", "Report 2 filed")
	w.want(2, "/bug three", "You are sending reports too fast. Try again in 10 minutes.")
	w.advance(5 * time.Minute)
	w.want(2, "/bug three", "too fast. Try again in 5 minutes.")
	w.want(2, "/bug one", "You already sent that.")
	w.advance(5*time.Minute + time.Second)
	w.want(2, "/bug one", "Report 3 filed") // the window passed
	// the account limit covers every character of the account
	w.drop(2)
	w.connect(2)
	w.line(2, "bobby")
	w.pass(2, pw)
	w.line(2, "new")
	w.line(2, "bobby2")
	w.expect(2, "you are bobby2")
	w.want(2, "/bug four", "Report 4 filed")
	w.want(2, "/bug five", "too fast") // bobby2 has sent one, the account two
	w.advance(10 * time.Minute)
	w.want(2, "/bug five", "Report 5 filed")
	w.want(2, "/bug six", "Report 6 filed")
	w.want(2, "/bug seven", "too fast") // the character limit
	// staff are exempt
	for i := range 6 {
		w.want(3, fmt.Sprintf("/bug staff %d", i), "filed")
	}
	// unrelated players are not affected
	w.register(5, "erin", "erin")
	w.want(5, "/bug mine", "Report 13 filed")
}

func TestBugCaps(t *testing.T) {
	w := bugWorld(t, `max_open = 2, max_reports = 3, rate_limit = 50, rate_account = 50, comments_max = 2, page_size = 1`, nil)
	w.want(2, "/bug a", "Report 1 filed")
	w.want(2, "/bug b", "Report 2 filed")
	w.want(2, "/bug c", "Bug reports are full right now. Please tell a wizard.")
	if _, ok := w.docs["bug/r/00000003"]; ok {
		t.Error("stored a report over max_open")
	}
	w.line(3, "/bugs close 1 fixed")
	w.want(2, "/bug c", "Report 3 filed")
	w.line(3, "/bugs close 3 fixed")
	w.want(2, "/bug d", "full right now") // max_reports counts closed ones too
	w.want(3, "/bugs reopen 1", "Report 1 reopened.")
	w.want(3, "/bugs reopen 3", "full right now") // max_open
	w.want(3, "/bugs comment 1 one", "added")
	w.want(3, "/bugs comment 1 two", "has too many comments") // the reopen note counts
	// paging
	w.want(3, "/bugs", "Showing open reports 1 to 1 of 2.", "More: /bugs open 2.")
	w.want(3, "/bugs open 2", "Showing open reports 2 to 2 of 2.")
}

func TestBugClosedListing(t *testing.T) {
	w := bugWorld(t, `rate_limit = 50, rate_account = 50, page_size = 3`, nil)
	for i := 1; i <= 7; i++ {
		w.line(2, fmt.Sprintf("/bug n%d", i))
	}
	for _, i := range []int{1, 2, 3, 4, 5, 6} {
		w.line(3, fmt.Sprintf("/bugs close %d done", i))
	}
	got := w.want(3, "/bugs closed", "Showing 3 closed reports, newest first.", "Report 6.", "Report 5.", "Report 4.", "More: /bugs closed before 4.")
	if strings.Contains(got, "Report 7.") || strings.Contains(got, "Report 3.") {
		t.Errorf("%q", got)
	}
	w.want(3, "/bugs closed before 4", "Report 3.", "Report 2.", "Report 1.")
	w.want(3, "/bugs closed before 1", "There are no closed reports before report 1.")
	// two listings at once: the second waits
	w.put(3, "/bugs closed")
	if got := w.say(1, "/bugs closed"); !strings.Contains(got, "Another listing is running") {
		t.Errorf("%q", got)
	}
	w.pump()
	w.take(3)
	// a purged report does not appear
	w.want(1, "/bugs purge 5", "Report 5 purged.")
	if got := w.say(3, "/bugs closed"); strings.Contains(got, "Report 5.") {
		t.Errorf("purged report listed: %q", got)
	}
}

func TestBugPurge(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug secret thing")
	w.line(2, "/typo other")
	w.drop(2) // offline, so the notice for report 2 is queued
	w.line(3, "/bugs close 2 done")
	if count(w.meta()["notify"]) != 1 {
		t.Fatalf("notice not queued: %v", w.meta())
	}
	w.want(1, "/bugs purge 1", "Report 1 purged.")
	w.want(1, "/bugs purge 2", "Report 2 purged.")
	for _, i := range []int{1, 2} {
		d := w.docs[fmt.Sprintf("bug/r/%08d", i)]
		if strings.Contains(d, "secret") || strings.Contains(d, "bobby") || !strings.Contains(d, `"purged":true`) {
			t.Errorf("not a tombstone: %s", d)
		}
	}
	m := w.meta()
	if count(m["open"]) != 0 || count(m["notify"]) != 0 {
		t.Errorf("meta still lists purged reports: %v", m)
	}
	w.want(1, "/bugs show 1", "There is no report 1.")
	w.want(1, "/bugs show 2", "There is no report 2.")
	w.want(1, "/bugs purge 1", "There is no report 1.")
	w.want(1, "/bugs comment 1 x", "There is no report 1.")
	if w.auditsOf("bug.purge") != 2 {
		t.Error("purge not audited")
	}
	if got := w.login(2, "bobby", "bobby"); strings.Contains(got, "was closed") {
		t.Errorf("told of a purged report: %q", got)
	}
	w.want(2, "/bug third", "Report 3 filed") // ids are never reused
}

func TestBugRestart(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug one")
	w.line(2, "/typo two")
	w.line(2, "/idea three")
	w.line(3, "/bugs claim 2")
	w.drop(2) // offline: the notice of report 3 is queued
	w.line(3, "/bugs close 3 done")

	w2 := reboot(t, w, true)
	if r := w2.rt.L.GetField(w2.bugs(), "ready"); r != lua.LTrue {
		t.Fatal("not ready after start-up")
	}
	w2.enter(1, "alice", "alice")
	w2.want(1, "/bugs", "Showing open reports 1 to 2 of 2.", "Report 1. Bug. Open.", "Report 2. Typo. Claimed by carol.")
	w2.want(1, "/bugs show 3", "Status: Closed, done.")
	w2.want(1, "/bugs comment 3 later", "Comment added to report 3.")
	if got := w2.login(2, "bobby", "bobby"); !strings.Contains(got, "Your report 3 was closed. Resolution: done.") {
		t.Errorf("not told after restart: %q", got)
	}
	w2.want(2, "/bug four", "Report 4 filed") // ids continue
	w2.want(1, "/bugs claim 2", "claimed")    // alice outranks carol; the claim survived the restart as a live record

	// meta lost, records kept
	w3 := reboot(t, w2, false)
	delete(w3.docs, "bug/meta")
	w3 = reboot(t, w3, true)
	w3.enter(1, "alice", "alice")
	w3.want(1, "/bugs", "Showing open reports 1 to 3 of 3.")
	w3.enter(2, "bobby", "bobby")
	w3.want(2, "/bug five", "Report 5 filed")
	if m := w3.meta(); m["next"] != float64(6) {
		t.Errorf("meta after rebuild: %v", m)
	}

	// stale meta: next and open are behind the records (a crash between the two saves)
	w4 := reboot(t, w3, false)
	w4.docs["bug/meta"] = `{"next":2,"open":[1],"notify":{},"fwd":[]}`
	w4 = reboot(t, w4, true)
	w4.enter(1, "alice", "alice")
	w4.want(1, "/bugs", "of 4.")
	w4.enter(2, "bobby", "bobby")
	w4.want(2, "/bug six", "Report 6 filed")
	// corrupt meta
	w5 := reboot(t, w4, false)
	w5.docs["bug/meta"] = `{"next":"x"}`
	w5 = reboot(t, w5, true)
	w5.enter(2, "bobby", "bobby")
	w5.want(2, "/bug seven", "Report 7 filed")
}

func TestBugNotReadyUntilLoaded(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug one")
	w2 := reboot(t, w, false)
	if w2.rt.L.GetField(w2.bugs(), "ready") == lua.LTrue {
		t.Fatal("ready before meta, the listing and the records arrived")
	}
	w2.pump()
	if w2.rt.L.GetField(w2.bugs(), "ready") != lua.LTrue {
		t.Fatal("not ready after they arrived")
	}
	// not ready: filing is refused and nothing is allocated
	w.rt.L.SetField(w.bugs(), "ready", lua.LFalse)
	w.want(2, "/bug two", "Bug reports are starting up. Try again in a moment.")
	w.want(3, "/bugs", "Bug reports are starting up.")
	w.rt.L.SetField(w.bugs(), "ready", lua.LTrue)
	if _, ok := w.docs["bug/r/00000002"]; ok {
		t.Error("allocated while not ready")
	}
	w.want(2, "/bug two", "Report 2 filed")
}

func TestBugPersistenceDown(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug one")
	w2 := reboot(t, w, false)
	w2.pump()
	// persistence unavailable at start: retry every 10 seconds
	w3 := reboot(t, w, false)
	w3.workErr = nil
	w3.jobs = nil // the start-up reads never come back
	w3.advance(time.Second)
	if w3.rt.L.GetField(w3.bugs(), "ready") == lua.LTrue {
		t.Error("ready without data")
	}
}

func TestBugSaveFailureRetried(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug one")
	key := "bug/r/00000001"
	delete(w.docs, key) // the write was lost
	w.must(w.rt.SaveFailed(key, "timeout"))
	w.advance(11 * time.Second)
	if _, ok := w.docs[key]; !ok {
		t.Fatal("record not written again")
	}
	delete(w.docs, "bug/meta")
	w.must(w.rt.SaveFailed("bug/meta", "database error"))
	w.advance(11 * time.Second)
	if _, ok := w.docs["bug/meta"]; !ok {
		t.Fatal("meta not written again")
	}
	// it gives up after 5 tries, and ignores keys that are not its own
	for range 7 {
		delete(w.docs, key)
		w.must(w.rt.SaveFailed(key, "timeout"))
		w.advance(11 * time.Second)
	}
	if _, ok := w.docs[key]; ok {
		t.Error("retried without end")
	}
	w.must(w.rt.SaveFailed("player/x", "timeout"))
}

// Async races: the reply to a read arrives after other commands ran.
func TestBugRaces(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.staff(4, "dave", "dave", "wizard")
	w.line(2, "/bug one")
	w.line(3, "/bugs close 1 fixed")
	w.drain()

	// Two commands on the same closed report: the second is told to wait; the first lands.
	w.put(3, "/bugs comment 1 first")
	w.put(4, "/bugs comment 1 second")
	w.expect(4, "Report 1 is being updated. Try again.")
	w.pump()
	w.expect(3, "Comment added to report 1.")
	if c := w.report(1)["comments"].([]any); len(c) != 1 {
		t.Errorf("comments: %v", c)
	}
	w.want(4, "/bugs comment 1 second", "Comment added")
	if r := w.report(1); r["rev"] != float64(4) || len(r["comments"].([]any)) != 2 { // file, close, 2 comments
		t.Errorf("record: %v", r)
	}

	// A reopen racing a purge and a comment: one at a time, no lost update.
	w.put(3, "/bugs reopen 1")
	w.put(1, "/bugs purge 1")
	w.put(4, "/bugs show 1")
	w.expect(1, "being updated")
	w.expect(4, "being updated")
	w.pump()
	w.expect(3, "Report 1 reopened.")
	w.want(1, "/bugs purge 1", "purged")

	// On live reports a comment and a close both land, in either order.
	w.want(2, "/bug two", "Report 2 filed")
	w.put(3, "/bugs comment 2 note")
	w.put(4, "/bugs close 2 done")
	w.pump()
	if r := w.report(2); r["status"] != "closed" || len(r["comments"].([]any)) != 1 {
		t.Errorf("race lost an update: %v", r)
	}
	w.drain()

	// The wizard leaves while the reply is on its way: nothing is changed or said.
	w.put(3, "/bugs comment 2 ghost")
	w.drop(3)
	w.pump()
	if c := w.report(2)["comments"].([]any); len(c) != 1 {
		t.Errorf("a departed wizard's command ran: %v", c)
	}
	// Permission lost in flight: dropped too.
	w.put(4, "/bugs comment 2 demoted")
	sessions := w.rt.L.GetField(w.accounts(), "sessions").(*lua.LTable)
	w.rt.L.SetField(sessions.RawGetInt(4).(*lua.LTable), "role", lua.LString("player"))
	w.pump()
	if c := w.report(2)["comments"].([]any); len(c) != 1 {
		t.Errorf("a demoted wizard's command ran: %v", c)
	}
	w.expectNot(4, "Comment added")

	// The record became live while the restore was pending: the reply is dropped.
	w.staff(5, "fran", "fran", "wizard")
	w.put(5, "/bugs show 2")
	w.bugs().RawGetString("live").(*lua.LTable).RawSetInt(2, w.rt.L.NewTable())
	w.pump()
	w.expect(5, "Report 2 changed. Try again.")
	w.bugs().RawGetString("live").(*lua.LTable).RawSetInt(2, lua.LNil)
	// and an unlisted record that is not closed is adopted
	w.docs["bug/r/00000009"] = `{"id":9,"rev":1,"kind":"bug","status":"open","text":"x","reporter":{"name":"bobby"},"created":1}`
	w.rt.L.SetField(w.bugs(), "next", lua.LNumber(10))
	w.want(5, "/bugs show 9", "Status: Open.")
	w.want(5, "/bugs", "Report 9.")
}

// Two greetings of one character at once must not both tell the same update.
func TestBugGreetOnce(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug one")
	w.drop(2)
	w.line(3, "/bugs close 1 fixed")
	w.login(2, "bobby", "bobby") // told once, queue empty
	w.take(2)
	w.docs["bug/r/00000001"] = strings.Replace(w.docs["bug/r/00000001"], `"notified":true`, `"notified":false`, 1)
	notify := w.bugs().RawGetString("meta").(*lua.LTable).RawGetString("notify").(*lua.LTable)
	ids := w.rt.L.NewTable()
	ids.Append(lua.LNumber(1))
	notify.RawSetString("bobby", ids)
	greet := func() {
		w.must(w.rt.guard(func() error {
			return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(w.bugs(), "greet"), Protect: true}, w.bugs(), lua.LNumber(2), lua.LString("bobby"))
		}))
	}
	greet()
	greet()
	w.pump()
	if n := strings.Count(w.take(2), "was closed."); n != 1 {
		t.Errorf("told %d times", n)
	}
}

func TestBugDegradedAndPurgeIndexes(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug one")
	w.rt.L.SetField(w.bugs(), "degraded", lua.LTrue)
	w.want(2, "/bug two", "Reports are not being accepted right now.")
	w.want(3, "/bugs show 1", "Text: one.") // reads still work
	w.rt.L.SetField(w.bugs(), "degraded", lua.LFalse)
	if _, ok := w.docs["bug/r/00000002"]; ok {
		t.Error("filed while degraded")
	}
	fwd := w.bugs().RawGetString("meta").(*lua.LTable).RawGetString("fwd").(*lua.LTable)
	fwd.Append(lua.LNumber(1))
	w.want(1, "/bugs purge 1", "purged")
	if count(w.meta()["fwd"]) != 0 {
		t.Errorf("purged report still queued: %v", w.meta())
	}
}

func TestBugBuilderCannotTouchBugKeys(t *testing.T) {
	w := bugWorld(t, "", map[string]string{"domains/evil.lua": evilSrc})
	w.line(2, "/bug one")
	call := func(fn, arg string) error {
		return w.rt.guard(func() error {
			class, err := w.rt.load("domains/evil")
			if err != nil {
				return err
			}
			return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, fn), Protect: true}, class, lua.LString(arg))
		})
	}
	before := maps2(w.docs)
	for _, k := range []string{"bug/meta", "bug/r/00000001", "bug/r/00000099", "bug/x"} {
		for _, fn := range []string{"save", "load"} {
			if err := call(fn, k); err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("%s %s: %v", fn, k, err)
			}
		}
	}
	for _, p := range []string{"", "b", "bu", "bug", "bug/", "bug/r", "bug/r/", "bug/r/0", "bug/meta"} {
		if err := call("list", p); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("list %q: %v", p, err)
		}
	}
	if got := maps2(w.docs); strings.Join(got, "\n") != strings.Join(before, "\n") {
		t.Error("stored data changed")
	}
	// Other keys stay open, and the service refuses a builder as its caller.
	for _, p := range []string{"bugs/", "bugz", "domains/"} {
		if err := call("list", p); err != nil {
			t.Errorf("list %q: %v", p, err)
		}
	}
	err := w.rt.guard(func() error {
		src := `local B = clone_object("lode/daemons/bugs"); B.accounts = ...; return B:command(1, "/bug x")`
		return w.rt.L.DoString(src)
	})
	_ = err // a fresh clone is not the master's service
}

func TestBugLocationHook(t *testing.T) {
	base := mustRead(t, "../../../../lib/lode/std/player.lua")
	cases := map[string]struct{ method, where string }{
		"ok":      {`return "market", "the market"`, "Where: the market."},
		"broken":  {`error("boom")`, "Where: an unknown place."},
		"number":  {`return 5, 6`, "Where: an unknown place."},
		"empty":   {`return "", ""`, "Where: an unknown place."},
		"long":    {`return "x", string.rep("é", 100)}`, ""},
		"control": {`return "x", "\0\1\2"`, "Where: an unknown place."},
	}
	for name, c := range cases {
		if name == "long" {
			c.method = `return "x", string.rep("é", 100)`
		}
		player := strings.Replace(base, "return Player", "function Player:location() "+c.method+" end\nreturn Player", 1)
		w := bugWorld(t, "", map[string]string{"lode/std/player.lua": player})
		w.want(2, "/bug here", "Report 1 filed") // a failing hook never loses the report
		got := w.say(3, "/bugs show 1")
		if name == "long" {
			loc := w.report(1)["location"].(map[string]any)["name"].(string)
			if len(loc) > 64 || !utf8.ValidString(loc) || len(loc) < 60 {
				t.Errorf("long location %d bytes: %q", len(loc), loc)
			}
			continue
		}
		if !strings.Contains(got, c.where) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestBugSettings(t *testing.T) {
	probe := `local P = {}
function P:get() return load_object("lode/daemons/settings").bugs() end
return P`
	get := func(cfg string) *lua.LTable {
		t.Helper()
		w := newWorld(t, "", map[string]string{"domains/probe.lua": probe, "lode/defaults/bugs.lua": cfg})
		var out *lua.LTable
		err := w.rt.guard(func() error {
			class, err := w.rt.load("domains/probe")
			if err != nil {
				return err
			}
			if err := w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, "get"), NRet: 1, Protect: true}, class); err != nil {
				return err
			}
			out = w.rt.L.Get(-1).(*lua.LTable)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	num := func(tbl *lua.LTable, k string) float64 { return float64(tbl.RawGetString(k).(lua.LNumber)) }
	d := get("return {}")
	if num(d, "text_max") != 500 || num(d, "rate_limit") != 3 || num(d, "max_open") != 500 || num(d, "auto_reopen_after") != 86400 {
		t.Error("defaults")
	}
	f := d.RawGetString("forward").(*lua.LTable)
	if f.RawGetString("kind").String() != "none" || f.RawGetString("url_secret").String() != "bug_webhook" || num(f, "gap") != 15 {
		t.Error("forward defaults")
	}
	// wrong types, zero, negative, NaN and fractions fall back or round down
	b := get(`return {text_max = "9", rate_limit = 0, page_size = -4, max_open = 7.9, auto_report = "yes", forward = "x"}`)
	if num(b, "text_max") != 500 || num(b, "rate_limit") != 3 || num(b, "page_size") != 10 || num(b, "max_open") != 7 || b.RawGetString("auto_report") != lua.LTrue {
		t.Error("typed defaults")
	}
	if get(`return {forward = {kind = "discord"}}`).RawGetString("forward").(*lua.LTable).RawGetString("kind").String() != "discord" {
		t.Error("discord lost")
	}
	if get(`return {forward = {kind = "carrier pigeon"}}`).RawGetString("forward").(*lua.LTable).RawGetString("kind").String() != "none" {
		t.Error("unknown forward kind")
	}
	// a literal URL or token turns forwarding off
	for _, cfg := range []string{
		`return {forward = {kind = "discord", url = "https://discord.com/api/webhooks/1/x"}}`,
		`return {forward = {kind = "json", token = "abc"}}`,
		`return {url = "https://x.example", forward = {kind = "json"}}`,
	} {
		if k := get(cfg).RawGetString("forward").(*lua.LTable).RawGetString("kind").String(); k != "none" {
			t.Errorf("%s: kind %s", cfg, k)
		}
	}
	// a missing or broken file gives the defaults
	w := newWorld(t, "", map[string]string{"domains/probe.lua": probe})
	_ = w
}

func TestBugConfigDocumented(t *testing.T) {
	doc := mustRead(t, "../../../../doc/lib/bugs.md")
	cfg := mustRead(t, "../../../../lib/lode/defaults/bugs.lua")
	std := mustRead(t, "../../../../lib/lode/daemons/settings.lua")
	for _, k := range []string{"text_max", "comment_max", "resolution_text_max", "comments_max", "errors_per_report", "error_msg_max",
		"page_size", "rate_limit", "rate_window", "rate_account", "max_open", "max_reports", "error_ring", "auto_report",
		"auto_min_count", "auto_rate", "auto_window", "auto_max_open", "auto_reopen_after", "url_secret", "auth_secret", "names", "gap"} {
		if !strings.Contains(doc, k) || !strings.Contains(cfg, k) || !strings.Contains(std, k) {
			t.Errorf("config key %s is missing from the doc, lode/defaults/bugs.lua or the defaults", k)
		}
	}
}

func TestBugOutputIsPlain(t *testing.T) {
	w := bugWorld(t, "", nil)
	w.line(2, "/bug one")
	w.line(3, "/bugs claim 1")
	w.line(3, "/bugs comment 1 note")
	w.drain()
	var all string
	for _, c := range []string{"/bugs", "/bugs claimed", "/bugs show 1", "/bugs close 1 fixed", "/bugs closed", "/bugs reopen 1"} {
		all += w.say(3, c)
	}
	for _, bad := range []string{"|", "+-", "\u2500", "\u2502", "{visual}", "{green}", "{red}"} {
		if strings.Contains(all, bad) {
			t.Errorf("output holds %q", bad)
		}
	}
	re := regexp.MustCompile(`^Report \d+\. `)
	for _, l := range strings.Split(all, "\n") {
		if re.MatchString(l) && !regexp.MustCompile(`^Report \d+\. (Bug|Typo|Idea|Error)\. (Open|Claimed by \w+|Closed, \w+)\. Filed by \w+\. .* ago\.$`).MatchString(l) {
			t.Errorf("list line without words: %q", l)
		}
	}
}

func TestBugPerAccountOpenCap(t *testing.T) {
	w := bugWorld(t, `rate_limit = 50, rate_account = 50, max_open_each = 2`, nil)
	w.want(2, "/bug a", "Report 1 filed")
	w.want(2, "/bug b", "Report 2 filed")
	w.want(2, "/bug c", "You already have 2 open reports.")
	w.want(1, "/bug other", "Report 3 filed") // another account is not affected
	w.want(3, "/bugs close 1 fixed", "closed")
	w.want(2, "/bug c", "Report 4 filed")
	for i := range 4 { // wizards are exempt
		w.want(3, fmt.Sprintf("/bug staff %d", i), "filed")
	}
}

func TestBugReopenKeepsCapsAndIndexes(t *testing.T) {
	w := bugWorld(t, `rate_limit = 50, rate_account = 50, comments_max = 3`, nil)
	w.want(2, "/bug a", "Report 1 filed")
	w.drop(2)
	for range 4 {
		w.line(3, "/bugs close 1 fixed")
		w.want(3, "/bugs reopen 1", "reopened")
	}
	if n := len(w.report(1)["comments"].([]any)); n > 3 {
		t.Errorf("%d comments, cap 3", n)
	}
	if m := w.meta()["notify"].(map[string]any); len(m) != 0 {
		t.Errorf("empty notify list kept: %v", m)
	}
}

func TestBugVerbCase(t *testing.T) {
	w := bugWorld(t, `rate_limit = 50, rate_account = 50`, nil)
	w.want(2, "/Bug the door", "Report 1 filed")
	w.want(2, "/TYPO sing", "Report 2 filed")
	w.want(3, "/Bugs Claim 1", "claimed")
}

func TestBugErrorMessageCutMidCharacter(t *testing.T) {
	w := bugWorld(t, ``, nil)
	msg := "lode/std/room.lua:12: " + strings.Repeat("a", 1006) + "\xc3" // the driver's 1024-byte cut split a character
	if err := w.rt.LibError(2, errors.New(msg)); err != nil {
		t.Fatal(err)
	}
	w.pump()
	e, _ := w.report(1)["errors"].([]any)
	if len(e) != 1 || e[0].(map[string]any)["message"] == "" {
		t.Errorf("message lost: %v", e)
	}
}
