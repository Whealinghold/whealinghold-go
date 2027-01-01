package laws_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// ---------------------------------------------------------------------------
// The harness the bug laws share: the real lib in the real runtime, an
// in-memory store, a fake clock, and (for the forwarding law) a fake HTTP host.

type bugSend struct {
	id   vm.ConnID
	text string
}

type bugReq struct {
	req  vm.HTTPRequest
	done func(vm.HTTPResponse, error) error
}

// bugHost is accHost that also records every send and plays outbound HTTP.
type bugHost struct {
	*accHost
	log     []bugSend
	prompts map[vm.ConnID]string // kept apart from log: the prompt format may change
	mode    string               // "ok": requests wait for a reply; "off": not configured; "busy": refused at once
	reqs    []*bugReq            // accepted, not yet answered
	// events is every attempt of the lib to send, in order, with the time of the attempt.
	events []bugEvent
}

type bugEvent struct {
	t      int64
	req    vm.HTTPRequest
	result string // "ok", "off" or "busy": what the host answered
}

func (h *bugHost) Send(id vm.ConnID, text string) {
	h.accHost.Send(id, text)
	h.log = append(h.log, bugSend{id, text})
}

func (h *bugHost) Prompt(id vm.ConnID, text string) {
	if h.prompts == nil {
		h.prompts = map[vm.ConnID]string{}
	}
	h.prompts[id] += text
}

func (h *bugHost) HTTPRequest(r vm.HTTPRequest, done func(vm.HTTPResponse, error) error) error {
	h.events = append(h.events, bugEvent{h.now.Unix(), r, h.mode})
	switch h.mode {
	case "off":
		return errors.New("outbound http is not configured")
	case "busy":
		return errors.New("busy")
	}
	h.reqs = append(h.reqs, &bugReq{r, done})
	return nil
}

type bugChar struct {
	name, acct string
	conn       vm.ConnID
	role       string
}

var bugChars = []bugChar{
	{"alice", "alice", 1, "player"}, {"alicia", "alice", 2, "player"}, {"bobby", "bobby", 3, "player"},
	{"wanda", "wanda", 4, "wizard"}, {"wendy", "wendy", 5, "wizard"},
	{"sean", "sean", 6, "senior"}, {"adam", "adam", 7, "admin"},
}

var bugRank = map[string]int{"player": 1, "wizard": 2, "senior": 3, "admin": 4}

func (c bugChar) manage() bool { return bugRank[c.role] >= 2 }
func (c bugChar) admin() bool  { return c.role == "admin" }

func bugCharOf(name string) bugChar {
	for _, c := range bugChars {
		if c.name == name {
			return c
		}
	}
	panic("no character " + name)
}

func bugCharOfConn(id vm.ConnID) (bugChar, bool) {
	for _, c := range bugChars {
		if c.conn == id {
			return c, true
		}
	}
	return bugChar{}, false
}

const bugAccountsCfg = `return {
  roles = { player = {}, wizard = { "bug.manage" }, senior = { "bug.manage" }, admin = { "bug.manage", "bug.admin" } },
  role_order = { "player", "wizard", "senior", "admin" },
  elevated_roles = {}, max_characters = 3, first_account_role = "admin",
  max_failures = 50, reset_limit = 1000,
}`

// A builder file, called on every accounts settings read (so once per new second), that
// tries every way into the bug/ key family and reports each result to connection 0.
const bugEvilSrc = `local E = {}
local KEYS = {"bug/meta", "bug/r/00000001", "bug/r/00000002", "bug/r/00000099", "bug/zzz"}
local PREFIXES = {"", "b", "bu", "bug", "bug/", "bug/r", "bug/r/", "bug/r/0000", "bug/m", "bug/meta"}
function E:got() end
local function try(op, key, fn)
  local ok, err = pcall(fn)
  send(0, "P " .. op .. " " .. key .. " " .. (ok and "ok" or (tostring(err):find("permission denied") and "denied" or "error")) .. ";")
end
function E:probe()
  local t = time()
  if self.last == t then return end
  self.last = t
  for _, k in ipairs(KEYS) do
    try("save", k, function() save_object(k, {pwned = true}) end)
    try("load", k, function() restore_object(k, self, "got") end)
  end
  for _, p in ipairs(PREFIXES) do try("list", p, function() list_objects(p, self, "got") end) end
end
return E`

// bugLibDir copies the real lib, with the builder file wired in and the given body of lode/defaults/bugs.lua.
func bugLibDir(t *testing.T, bugsCfg string) string {
	t.Helper()
	dir := accLib(t, accCfg{configSrc: bugAccountsCfg})
	for name, body := range map[string]string{"domains/evil.lua": bugEvilSrc, "lode/defaults/bugs.lua": "return {" + bugsCfg + "}"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type bugEnv struct {
	dir     string
	docs    map[string]string
	now     time.Time
	h       *bugHost
	rt      *luart.Runtime
	online  map[string]bool
	history []bugSend // every send of every run, in order
	bad     error     // the first thing wrong with anything a client was sent
}

func (e *bugEnv) boot() error {
	h := &bugHost{accHost: &accHost{
		now: e.now, docs: e.docs, buf: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]func(string) error{}, prompts: map[vm.ConnID]string{},
		open: map[vm.ConnID]bool{}, used: map[vm.ConnID]bool{}, disc: map[vm.ConnID]int{},
	}, mode: "ok"}
	if e.h != nil {
		h.mode = e.h.mode
	}
	rt, err := luart.New(luart.Config{LibDir: e.dir, Master: "game/master", Argon2: secret.Params{Memory: 64, Time: 1, Threads: 1},
		Now: func() time.Time { return h.now }}, h)
	if err != nil {
		return err
	}
	h.rt, e.h, e.rt = rt, h, rt
	e.online = map[string]bool{}
	return h.pump()
}

func (e *bugEnv) close() {
	if e.rt != nil {
		_ = e.rt.Close()
		e.rt = nil
	}
}

// setup makes the world: adam registers first and so is the admin; the others are made players
// and given their roles in the database; everyone leaves.
func (e *bugEnv) setup() error {
	e.docs, e.now = map[string]string{}, time.Unix(1_700_000_000, 0)
	if err := e.boot(); err != nil {
		return err
	}
	h := e.h
	for _, n := range []string{"adam", "alice", "bobby", "wanda", "wendy", "sean"} {
		c := bugCharOf(n)
		for _, step := range []func() error{
			func() error { return h.connect(c.conn) },
			func() error { return h.line(c.conn, "new") },
			func() error { return h.line(c.conn, c.acct) },
			func() error { return h.pass(c.conn, bugPass) },
			func() error { return h.pass(c.conn, bugPass) },
			func() error { return h.line(c.conn, c.name) },
		} {
			if err := step(); err != nil {
				return err
			}
		}
		if got := h.take(c.conn); !strings.Contains(got, "you are "+c.name) {
			return fmt.Errorf("%s did not start playing: %q", c.name, got)
		}
	}
	// alicia: a second character on alice's account.
	a := bugCharOf("alicia")
	for _, step := range []func() error{
		func() error { return h.drop(1) },
		func() error { return h.connect(a.conn) },
		func() error { return h.line(a.conn, "alice") },
		func() error { return h.pass(a.conn, bugPass) },
		func() error { return h.line(a.conn, "new") },
		func() error { return h.line(a.conn, a.name) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	if got := h.take(a.conn); !strings.Contains(got, "you are alicia") {
		return fmt.Errorf("alicia did not start playing: %q", got)
	}
	for _, c := range bugChars {
		if err := h.drop(c.conn); err != nil {
			return err
		}
	}
	for _, c := range bugChars {
		if c.role != "player" && c.role != "admin" {
			if err := e.setRole(c.acct, c.name, c.role); err != nil {
				return err
			}
		}
	}
	e.h.log, e.history, e.online = nil, nil, map[string]bool{}
	return nil
}

var bugPass = accGood1

// login plays char c and returns what every connection was sent meanwhile.
func (e *bugEnv) login(c bugChar) (map[vm.ConnID]string, error) {
	h := e.h
	for _, step := range []func() error{
		func() error { return h.connect(c.conn) },
		func() error { return h.line(c.conn, c.acct) },
		func() error { return h.pass(c.conn, bugPass) },
		func() error { return h.line(c.conn, c.name) },
	} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	e.online[c.name] = true
	out := e.drain()
	if !strings.Contains(out[c.conn], "you are "+c.name) {
		return out, fmt.Errorf("%s did not start playing: %q", c.name, out[c.conn])
	}
	return out, nil
}

func (e *bugEnv) logout(c bugChar) error {
	delete(e.online, c.name)
	err := e.h.drop(c.conn)
	e.drain()
	return err
}

// stop is the server going away: everybody leaves and the runtime ends. boot starts it again.
func (e *bugEnv) stop() error {
	for _, c := range bugChars {
		if e.online[c.name] {
			if err := e.logout(c); err != nil {
				return err
			}
		}
	}
	e.drain()
	e.now = e.h.now
	e.close()
	return nil
}

func (e *bugEnv) advance(d time.Duration) error {
	err := e.h.advance(d)
	e.now = e.h.now
	e.drain()
	return err
}

// drain returns what each connection was sent since the last drain, and records it.
func (e *bugEnv) drain() map[vm.ConnID]string {
	out := map[vm.ConnID]string{}
	for _, s := range e.h.log {
		out[s.id] += s.text
		e.history = append(e.history, s)
		if e.bad == nil {
			e.bad = bugVet(s)
		}
	}
	e.h.log = nil
	return out
}

var bugCtl = regexp.MustCompile("[\x00-\x09\x0b-\x1f\x7f]")

// Tags a player could type. The lib never writes them itself, so one that is not doubled is a leak.
var bugHostileTags = []string{"{red}", "{evil}", "{visual}", "{reader}", "{/visual}", "{x}"}

// boxTag matches the decoration lode/util/box.lua writes: a {visual} block that holds only border
// glyphs, spaces, newlines and colour tags, and a titled top line (corner, border, a plain-text title,
// border, corner) followed by its {reader} twin. A player's {visual}text{/visual} has no corners round
// its text, so it still does not match.
var boxTag = func() *regexp.Regexp {
	const glyph = `[ \n\x{250c}\x{2510}\x{2514}\x{2518}\x{2500}\x{2502}\x{2554}\x{2557}\x{255a}\x{255d}\x{2550}\x{2551}+|\-]`
	const tag = `\{(?:#[0-9a-fA-F]{6}|c[0-9]{1,3}|black|red|green|yellow|blue|magenta|cyan|white|/)\}`
	plain := `\{visual\}(?:` + glyph + `|` + tag + `)*\{/visual\}`
	titled := `\{visual\}(?:` + tag + `)*[\x{250c}\x{2554}+](?:` + glyph + `|` + tag + `)*[A-Za-z0-9 ]+(?:` + glyph + `|` + tag + `)*` +
		`[\x{2510}\x{2557}+](?:` + tag + `)*\{/visual\}\{reader\}[A-Za-z0-9 ]+:\{/reader\}`
	return regexp.MustCompile(titled + `|` + plain)
}()

var (
	readerHalf = regexp.MustCompile(`(?s)\{reader\}.*?\{/reader\}`)
	visualHalf = regexp.MustCompile(`(?s)\{visual\}.*?\{/visual\}`)
)

// trustedScreens are the shipped screen files (welcome, goodbye, motd). The lib sends them as
// written, and their author may use {visual} blocks, so the markup check skips them. Text a
// player typed is never in a screen file, so nothing is hidden by this.
var trustedScreens = func() []string {
	var out []string
	files, _ := filepath.Glob("../../lib/*/screens/*.txt")
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && strings.TrimSpace(string(b)) != "" {
			text := strings.TrimRight(string(b), " \t\r\n")
			// What Text.wrap_for sends: a client sees one half of each {visual}/{reader} pair.
			out = append(out, text, readerHalf.ReplaceAllString(text, ""), visualHalf.ReplaceAllString(text, ""))
		}
	}
	return out
}()

// bugVet is every rule about the bytes a client is sent that holds for any output.
func bugVet(s bugSend) error {
	if s.id == 0 {
		return nil // the builder file's probe reports
	}
	t := s.text
	if !utf8.ValidString(t) {
		return fmt.Errorf("conn %d was sent invalid UTF-8: %q", s.id, t)
	}
	if bugCtl.MatchString(t) {
		return fmt.Errorf("conn %d was sent a control character: %q", s.id, t)
	}
	for _, bad := range []string{"\u202a", "\u202b", "\u202c", "\u202d", "\u202e", "\u2066", "\u2067", "\u2068", "\u2069",
		"\u200b", "\u200c", "\u200d", "\ufeff", "\u2028", "\u2029", "\u061c", "\u2060", "\u200e", "\u200f"} {
		if strings.Contains(t, bad) {
			return fmt.Errorf("conn %d was sent a bidi or invisible character: %q", s.id, t)
		}
	}
	t = boxTag.ReplaceAllString(t, "")
	for _, screen := range trustedScreens {
		t = strings.ReplaceAll(t, screen, "")
	}
	for i := 0; i < len(t); i++ {
		if t[i] != '{' {
			continue
		}
		if i+1 < len(t) && t[i+1] == '{' {
			i++
			continue
		}
		for _, tag := range bugHostileTags {
			if strings.HasPrefix(t[i:], tag) {
				return fmt.Errorf("conn %d was sent player markup %s unescaped: %q", s.id, tag, t)
			}
		}
	}
	for _, pw := range []string{accGood1, accWrong} {
		if strings.Contains(t, pw) {
			return fmt.Errorf("conn %d was sent a password", s.id)
		}
	}
	return nil
}

// setRole edits a stored account so that the character has the role.
func (e *bugEnv) setRole(acct, char, role string) error {
	for k, v := range e.docs {
		if !strings.HasPrefix(k, "account/") || !strings.Contains(v, `"login":"`+acct+`"`) {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(v), &m); err != nil {
			return err
		}
		for _, c := range m["characters"].([]any) {
			if c.(map[string]any)["name"] == char {
				c.(map[string]any)["role"] = role
			}
		}
		b, _ := json.Marshal(m)
		e.docs[k] = string(b)
		return nil
	}
	return fmt.Errorf("no account %s", acct)
}

// ---------------------------------------------------------------------------
// BugsLaw: the real lib/lode/daemons/bugs.lua, lode/daemons/accounts.lua, master.lua and the real
// config, against a plain model of the reports.

const bugCfg = `text_max = 100, comment_max = 60, resolution_text_max = 40, comments_max = 4, page_size = 3,
  rate_limit = 2, rate_window = 600, rate_account = 3, max_open = 6, max_reports = 30, auto_report = false,`

const (
	bugTextMax, bugCommentMax, bugNoteMax, bugCommentsMax = 100, 60, 40, 4
	bugPage, bugRateChar, bugRateAcct, bugWindow          = 3, 2, 3, 600
	bugMaxOpen, bugMaxTotal, bugGreetMax, bugNotifyIDs    = 6, 30, 5, 20

	bugDeny     = "You may not do that."
	bugBadChars = "That text has characters I can't use."
	bugFull     = "Bug reports are full right now. Please tell a wizard."
	bugRes      = "fixed, wontfix, duplicate, invalid or done"
)

// bugTxt is a thing a player might type, and what the lib must keep of it.
type bugTxt struct {
	raw, clean string
	bad        bool // not valid UTF-8: refused
}

var bugTexts = []bugTxt{
	{"the door is stuck", "the door is stuck", false},
	{"{red}boom{/} {evil} {{x}} {visual}", "{red}boom{/} {evil} {{x}} {visual}", false},
	{"ping @everyone <@123> `x` *y* [z](http://e.x)", "ping @everyone <@123> `x` *y* [z](http://e.x)", false},
	{"\x1b[31mred\x1b[0m alert", "[31mred[0m alert", false},
	{"bidi \u202eevil\u202c end \u2066x\u2069", "bidi evil end x", false},
	{"zero\u200bwidth\ufeff join\u2060er", "zerowidth joiner", false},
	{"tab\there\nline two\r\nthree", "tab here line two three", false},
	{"   padded    spaces   ", "padded spaces", false},
	{"caf\u00e9 \u2603 \U0001F600 ok", "caf\u00e9 \u2603 \U0001F600 ok", false},
	{"bad \xff utf8", "", true},
	{"", "", false},
	{"   \t ", "", false},
	{strings.Repeat("a", 100), strings.Repeat("a", 100), false},
	{strings.Repeat("b", 101), strings.Repeat("b", 101), false},
	{strings.Repeat("c ", 60000), "", false},
	{strings.Repeat("\u00e9", 50), strings.Repeat("\u00e9", 50), false},
	{"x\x7fy\x00z", "xyz", false},
	{"password: hunter2 {visual}hidden{/visual}", "password: hunter2 {visual}hidden{/visual}", false},
	{"a\u2028b\u2029c", "abc", false},
	{"C1\u0085\u009dx\u061cy", "C1xy", false},
	{"@everyone {reader}", "@everyone {reader}", false},
}

// vet: "" if the lib keeps the text, "utf8" or "long" (the lib's refusal) otherwise, for a cap of max bytes.
func (p bugTxt) vet(max int) string {
	switch {
	case len(p.raw) > 4*max:
		return "long"
	case p.bad:
		return "utf8"
	case len(p.clean) > max:
		return "long"
	}
	return ""
}

var bugSeen = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

func bugHit(what string) { bugSeen.Lock(); bugSeen.n[what]++; bugSeen.Unlock() }

func bugEsc(s string) string { return strings.ReplaceAll(s, "{", "{{") }

func bugPlural(n int64, w string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, w)
	}
	return fmt.Sprintf("%d %ss", n, w)
}

func bugAgo(then, now int64) string {
	d := max(now-then, 0)
	switch {
	case d < 60:
		return bugPlural(d, "second") + " ago"
	case d < 3600:
		return bugPlural(d/60, "minute") + " ago"
	case d < 86400:
		return bugPlural(d/3600, "hour") + " ago"
	}
	return bugPlural(d/86400, "day") + " ago"
}

func bugStamp(t int64) string { return time.Unix(t, 0).UTC().Format("2006-01-02 15:04") + " UTC" }

// bugCut60 is the first 60 bytes of s, without splitting a character.
func bugCut60(s string) string {
	if len(s) <= 60 {
		return s
	}
	e := 60
	for e > 0 && s[e] >= 0x80 && s[e] < 0xC0 {
		e--
	}
	return s[:e]
}

type bugCom struct {
	by, text string
	at       int64
}

type bugRep struct {
	id                int
	kind, status      string
	reporter, acct    string
	text              string
	claimedBy         string
	claimedRank       int
	res, note         string
	comments          []bugCom
	created, closedAt int64
	closedBy          string
	purged, notified  bool
}

var bugKindName = map[string]string{"bug": "Bug", "typo": "Typo", "idea": "Idea"}
var bugUsageFile = map[string]string{
	"bug":  "Usage: /bug <what went wrong>. Do not put passwords in a report.",
	"typo": "Usage: /typo <the mistake and where you saw it>. Do not put passwords in a report.",
	"idea": "Usage: /idea <your suggestion>. Do not put passwords in a report.",
}

type bugOut map[vm.ConnID]string

func (o bugOut) to(name string, lines ...string) {
	c := bugCharOf(name)
	for _, l := range lines {
		o[c.conn] += l + "\n"
	}
}

type BugsLaw struct {
	dir string
	e   *bugEnv

	reps         map[int]*bugRep
	next, total  int
	notify       map[string][]int
	hitsC, hitsA map[string][]int64
	sent         map[string]int64
	told         map[string]int // "char#id": notices the model says were sent
	audits       map[string]int
	rev          map[int]float64
	histAt       int // history entries already read
	gotTold      map[string]int
	probes       int
	inputs       int
}

var bugClosedRe = regexp.MustCompile(`Your report (\d+) was closed\. Resolution: (\w+)\.`)
var bugProbeRe = regexp.MustCompile(`P (\w+) (\S*) (\w+);`)

func (l *BugsLaw) Given() error {
	l.e = &bugEnv{dir: l.dir}
	l.reps, l.notify, l.told, l.audits, l.rev, l.gotTold = map[int]*bugRep{}, map[string][]int{}, map[string]int{}, map[string]int{}, map[int]float64{}, map[string]int{}
	l.next, l.total, l.histAt, l.probes, l.inputs = 1, 0, 0, 0, 0
	l.resetMemory()
	return l.e.setup()
}

func (l *BugsLaw) AfterRun() error { l.e.close(); return nil }

// resetMemory is what a restart forgets: the rate counters.
func (l *BugsLaw) resetMemory() {
	l.hitsC, l.hitsA, l.sent = map[string][]int64{}, map[string][]int64{}, map[string]int64{}
}

func (l *BugsLaw) now() int64 { return l.e.h.now.Unix() }

func (l *BugsLaw) openCount() int {
	n := 0
	for _, r := range l.reps {
		if !r.purged && (r.status == "open" || r.status == "claimed") {
			n++
		}
	}
	return n
}

func (l *BugsLaw) ids() []int {
	ids := []int{}
	for id := range l.reps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// listed: open and claimed (only "open") or claimed (only "claimed") reports, oldest first.
func (l *BugsLaw) listed(only string) []*bugRep {
	var out []*bugRep
	for _, id := range l.ids() {
		r := l.reps[id]
		if !r.purged && (r.status == "claimed" || (only == "open" && r.status == "open")) {
			out = append(out, r)
		}
	}
	return out
}

func bugRemove(list []int, id int) []int {
	out := []int{}
	for _, x := range list {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}

func (l *BugsLaw) audit(kind string) { l.audits["bug."+kind]++ }

// strip drops what a login says besides bug news: the join announcements.
func bugStrip(s string) string {
	var out strings.Builder
	for _, ln := range strings.SplitAfter(s, "\n") {
		if !strings.HasPrefix(ln, "* ") {
			out.WriteString(ln)
		}
	}
	return out.String()
}

func (l *BugsLaw) compare(what string, want bugOut, got map[vm.ConnID]string) error {
	conns := map[vm.ConnID]bool{}
	for c := range want {
		conns[c] = true
	}
	for c := range got {
		conns[c] = true
	}
	for c := range conns {
		if c == 0 {
			continue
		}
		g := bugStrip(got[c])
		if g != want[c] {
			who, _ := bugCharOfConn(c)
			return fmt.Errorf("%s\n%s was sent:\n%q\nwant:\n%q", what, who.name, g, want[c])
		}
	}
	return nil
}

// login plays ch, checking that exactly the due report updates are told.
func (l *BugsLaw) login(ch bugChar) error {
	o := bugOut{}
	l.greet(o, ch.name)
	out, err := l.e.login(ch)
	if err != nil {
		return err
	}
	marker := "you are " + ch.name + ".\n"
	i := strings.Index(out[ch.conn], marker)
	rest := out[ch.conn][i+len(marker):]
	out[ch.conn] = rest
	if !strings.Contains(l.e.h.prompts[ch.conn], ">") { // the format is not fixed
		return fmt.Errorf("%s got no prompt: %q", ch.name, l.e.h.prompts[ch.conn])
	}
	return l.compare("login of "+ch.name, o, out)
}

// greet is the model of the news told at login: up to 5 closed reports, then a count of the rest.
func (l *BugsLaw) greet(o bugOut, name string) {
	list := l.notify[name]
	if len(list) == 0 {
		return
	}
	var done []int
	told := 0
	for _, id := range slices.Clone(list) {
		if told >= bugGreetMax {
			break
		}
		done = append(done, id)
		r := l.reps[id]
		if r.status == "closed" && !r.purged && !r.notified {
			l.tellClosed(o, r)
			told++
			bugHit("notify-offline")
		}
	}
	for _, id := range done {
		list = bugRemove(list, id)
	}
	if len(list) == 0 {
		delete(l.notify, name)
		return
	}
	l.notify[name] = list
	bugHit("notify-overflow")
	o.to(name, fmt.Sprintf("You have %s.", bugPlural(int64(len(list)), "more report update")))
}

func (l *BugsLaw) tellClosed(o bugOut, r *bugRep) {
	o.to(r.reporter, fmt.Sprintf("Your report %d was closed. Resolution: %s.", r.id, bugEsc(r.res)))
	if r.note != "" {
		o.to(r.reporter, "Note: "+bugEsc(r.note))
	}
	r.notified = true
	l.told[fmt.Sprintf("%s#%d", r.reporter, r.id)]++
}

// cmd types a line as ch (logging in first if needed) after the model has predicted the answer.
func (l *BugsLaw) cmd(ch bugChar, line string, predict func(o bugOut)) error {
	if !l.e.online[ch.name] {
		if err := l.login(ch); err != nil {
			return err
		}
	}
	l.inputs++
	o := bugOut{}
	predict(o)
	if err := l.e.h.line(ch.conn, line); err != nil {
		return err
	}
	if err := l.compare(fmt.Sprintf("%s typed %.200q", ch.name, line), o, l.e.drain()); err != nil {
		return err
	}
	chk := &bugChecker{}
	l.verify(chk) // the rules hold after every command, not only after a whole script
	if chk.err != nil {
		return fmt.Errorf("after %s typed %.100q: %w", ch.name, line, chk.err)
	}
	return nil
}

func (l *BugsLaw) logout(ch bugChar) error {
	if !l.e.online[ch.name] {
		return nil
	}
	return l.e.logout(ch)
}

func (l *BugsLaw) wait(d time.Duration) error { return l.e.advance(d) }

// ----- filing

func bugWindowOf(list []int64, now int64) []int64 {
	var keep []int64
	for _, t := range list {
		if now-t < bugWindow {
			keep = append(keep, t)
		}
	}
	return keep
}

func bugWaitFor(list []int64, limit int, now int64) int64 {
	if len(list) >= limit {
		return list[len(list)-limit] + bugWindow - now
	}
	return 0
}

func (l *BugsLaw) file(ch bugChar, kind string, p bugTxt) error {
	return l.cmd(ch, "/"+kind+" "+p.raw, func(o bugOut) { l.pFile(o, ch, kind, p) })
}

func (l *BugsLaw) pFile(o bugOut, ch bugChar, kind string, p bugTxt) {
	switch why := p.vet(bugTextMax); {
	case why == "utf8":
		bugHit("badchars")
		o.to(ch.name, bugBadChars)
		return
	case why == "long":
		bugHit("toolong")
		o.to(ch.name, "That is too long. Keep it under 100 characters.")
		return
	case p.clean == "":
		bugHit("usage")
		o.to(ch.name, bugUsageFile[kind])
		return
	}
	now := l.now()
	mine, theirs := bugWindowOf(l.hitsC[ch.name], now), bugWindowOf(l.hitsA[ch.acct], now)
	key := ch.name + "\x00" + p.clean
	if t, ok := l.sent[key]; ok && now-t < bugWindow {
		bugHit("dup")
		o.to(ch.name, "You already sent that.")
		return
	}
	if !ch.manage() {
		wc, wa := bugWaitFor(mine, bugRateChar, now), bugWaitFor(theirs, bugRateAcct, now)
		if w := max(wc, wa); w > 0 {
			if wc > 0 {
				bugHit("rate")
			} else {
				bugHit("rateacct")
			}
			o.to(ch.name, "You are sending reports too fast. Try again in "+bugPlural((w+59)/60, "minute")+".")
			return
		}
	}
	if l.openCount() >= bugMaxOpen {
		bugHit("full-open")
		o.to(ch.name, bugFull)
		return
	}
	if l.total >= bugMaxTotal {
		bugHit("full-total")
		o.to(ch.name, bugFull)
		return
	}
	id := l.next
	l.next++
	l.total++
	l.reps[id] = &bugRep{id: id, kind: kind, status: "open", reporter: ch.name, acct: ch.acct, text: p.clean, created: now}
	l.hitsC[ch.name], l.hitsA[ch.acct] = append(mine, now), append(theirs, now)
	l.sent[key] = now
	bugHit("filed")
	if !ch.manage() {
		bugHit("filed-player")
	}
	o.to(ch.name, fmt.Sprintf("Report %d filed. Thank you.", id), "A wizard will see it. You will be told when it is closed.")
}

// ----- the /bugs verbs

func (l *BugsLaw) allowed(o bugOut, ch bugChar, admin bool) bool {
	if (admin && ch.admin()) || (!admin && ch.manage()) {
		return true
	}
	bugHit("deny")
	o.to(ch.name, bugDeny)
	return false
}

func bugNoSuch(id int) string { return fmt.Sprintf("There is no report %d.", id) }

// target finds report id for a verb, or answers "no such report".
func (l *BugsLaw) target(o bugOut, ch bugChar, id int) *bugRep {
	if id < 1 || id >= l.next || l.reps[id] == nil || l.reps[id].purged {
		bugHit("nosuch")
		o.to(ch.name, bugNoSuch(id))
		return nil
	}
	return l.reps[id]
}

func (l *BugsLaw) statusText(r *bugRep) string {
	switch r.status {
	case "claimed":
		return "Claimed by " + bugEsc(r.claimedBy)
	case "closed":
		return "Closed, " + bugEsc(r.res)
	}
	return "Open"
}

func (l *BugsLaw) summary(r *bugRep) []string {
	return []string{
		fmt.Sprintf("Report %d. %s. %s. Filed by %s. %s.", r.id, bugKindName[r.kind], l.statusText(r), bugEsc(r.reporter), bugAgo(r.created, l.now())),
		"Text: " + bugEsc(bugCut60(r.text)) + ".",
	}
}

func (l *BugsLaw) pList(o bugOut, ch bugChar, only string, page int, hasArg bool) {
	if !l.allowed(o, ch, false) {
		return
	}
	if hasArg && page < 1 {
		o.to(ch.name, "Usage: /bugs "+only+" [page]")
		return
	}
	if !hasArg {
		page = 1
	}
	items := l.listed(only)
	if len(items) == 0 {
		bugHit("list-empty")
		o.to(ch.name, "There are no "+only+" reports.")
		return
	}
	first := (page-1)*bugPage + 1
	if first > len(items) {
		o.to(ch.name, fmt.Sprintf("There is no page %d.", page))
		return
	}
	last := min(first+bugPage-1, len(items))
	o.to(ch.name, fmt.Sprintf("Showing %s reports %d to %d of %d.", only, first, last, len(items)))
	for _, r := range items[first-1 : last] {
		o.to(ch.name, l.summary(r)...)
	}
	if last < len(items) {
		bugHit("list-more")
		o.to(ch.name, fmt.Sprintf("More: /bugs %s %d.", only, page+1))
	}
	if only == "claimed" {
		bugHit("list-claimed")
	}
}

// pClosed answers "/bugs closed [before n]" and returns the id its "More" line names, or 0.
func (l *BugsLaw) pClosed(o bugOut, ch bugChar, before int, hasArg bool) int {
	if !l.allowed(o, ch, false) {
		return 0
	}
	var ids []int
	for _, id := range l.ids() {
		if !hasArg || id < before {
			ids = append(ids, id)
		}
	}
	slices.Reverse(ids)
	var found []*bugRep
	k := 0
	for k < len(ids) && len(found) < bugPage {
		r := l.reps[ids[k]]
		k++
		if r.status == "closed" && !r.purged {
			found = append(found, r)
		}
	}
	if len(found) == 0 && k >= len(ids) {
		suffix := ""
		if hasArg {
			suffix = fmt.Sprintf(" before report %d", before)
		}
		o.to(ch.name, "There are no closed reports"+suffix+".")
		return 0
	}
	bugHit("closed-list")
	o.to(ch.name, fmt.Sprintf("Showing %d closed reports, newest first.", len(found)))
	for _, r := range found {
		o.to(ch.name, l.summary(r)...)
	}
	if k < len(ids) {
		bugHit("closed-more")
		o.to(ch.name, fmt.Sprintf("More: /bugs closed before %d.", ids[k-1]))
		return ids[k-1]
	}
	return 0
}

func (l *BugsLaw) pShow(o bugOut, ch bugChar, id int) {
	if !l.allowed(o, ch, false) {
		return
	}
	r := l.target(o, ch, id)
	if r == nil {
		return
	}
	bugHit("show")
	lines := []string{
		fmt.Sprintf("Report %d.", r.id), "Kind: " + bugKindName[r.kind] + ".", "Status: " + l.statusText(r) + ".",
		"Filed by: " + bugEsc(r.reporter) + ".", "Filed: " + bugStamp(r.created) + ".", "Where: an unknown place.",
		"Text: " + bugEsc(r.text) + ".",
	}
	if r.status == "closed" {
		if r.note != "" {
			lines = append(lines, "Resolution note: "+bugEsc(r.note)+".")
		}
		lines = append(lines, "Closed by: "+bugEsc(r.closedBy)+". "+bugStamp(r.closedAt)+".")
	}
	lines = append(lines, "Errors in that place: 0.", fmt.Sprintf("Comments: %d.", len(r.comments)))
	for i, c := range r.comments {
		lines = append(lines, fmt.Sprintf("Comment %d by %s, %s: %s.", i+1, bugEsc(c.by), bugStamp(c.at), bugEsc(c.text)))
	}
	o.to(ch.name, lines...)
}

func (l *BugsLaw) pClaim(o bugOut, ch bugChar, id int) {
	if !l.allowed(o, ch, false) {
		return
	}
	r := l.target(o, ch, id)
	if r == nil {
		return
	}
	switch {
	case r.status == "closed":
		o.to(ch.name, fmt.Sprintf("Report %d is already closed.", id))
		return
	case r.status == "claimed" && r.claimedBy == ch.name:
		o.to(ch.name, fmt.Sprintf("Report %d is already claimed by %s.", id, ch.name))
		return
	case r.status == "claimed":
		if bugRank[ch.role] < r.claimedRank {
			bugHit("takeover-denied")
			if !l.e.online[r.claimedBy] {
				bugHit("offline-claimer-rank")
			}
			o.to(ch.name, bugDeny)
			return
		}
		bugHit("takeover")
	}
	r.status, r.claimedBy, r.claimedRank = "claimed", ch.name, bugRank[ch.role]
	l.audit("claim")
	bugHit("claim")
	o.to(ch.name, fmt.Sprintf("Report %d claimed.", id))
}

func (l *BugsLaw) pRelease(o bugOut, ch bugChar, id int) {
	if !l.allowed(o, ch, false) {
		return
	}
	r := l.target(o, ch, id)
	if r == nil {
		return
	}
	switch {
	case r.status == "closed":
		o.to(ch.name, fmt.Sprintf("Report %d is already closed.", id))
		return
	case r.status != "claimed":
		o.to(ch.name, fmt.Sprintf("Report %d is not claimed.", id))
		return
	case r.claimedBy != ch.name && bugRank[ch.role] < r.claimedRank:
		bugHit("release-denied")
		if !l.e.online[r.claimedBy] {
			bugHit("offline-claimer-rank")
		}
		o.to(ch.name, bugDeny)
		return
	}
	if r.claimedBy != ch.name {
		bugHit("release-other")
	}
	r.status, r.claimedBy, r.claimedRank = "open", "", 0
	l.audit("release")
	bugHit("release")
	o.to(ch.name, fmt.Sprintf("Report %d released.", id))
}

func (l *BugsLaw) pComment(o bugOut, ch bugChar, id int, p bugTxt) {
	if !l.allowed(o, ch, false) {
		return
	}
	r := l.target(o, ch, id)
	if r == nil {
		return
	}
	switch why := p.vet(bugCommentMax); {
	case why == "utf8":
		o.to(ch.name, bugBadChars)
	case why == "long":
		o.to(ch.name, "That is too long. Keep it under 60 characters.")
	case p.clean == "":
		o.to(ch.name, "Usage: /bugs comment <n> <text>")
	case len(r.comments) >= bugCommentsMax:
		bugHit("comment-cap")
		o.to(ch.name, fmt.Sprintf("Report %d has too many comments.", id))
	default:
		r.comments = append(r.comments, bugCom{ch.name, p.clean, l.now()})
		l.audit("comment")
		bugHit("comment")
		o.to(ch.name, fmt.Sprintf("Comment added to report %d.", id))
	}
}

func (l *BugsLaw) pClose(o bugOut, ch bugChar, id int, res string, note bugTxt) {
	if !l.allowed(o, ch, false) {
		return
	}
	r := l.target(o, ch, id)
	if r == nil {
		return
	}
	switch {
	case res == "":
		o.to(ch.name, "Usage: /bugs close <n> <resolution> [text]. The resolution is "+bugRes+".")
		return
	case r.status == "closed":
		bugHit("closed-twice")
		o.to(ch.name, fmt.Sprintf("Report %d is already closed.", id))
		return
	case !slices.Contains([]string{"fixed", "wontfix", "duplicate", "invalid", "done"}, res):
		o.to(ch.name, "The resolution must be "+bugRes+".")
		return
	}
	switch why := note.vet(bugNoteMax); why {
	case "utf8":
		o.to(ch.name, bugBadChars)
		return
	case "long":
		o.to(ch.name, "That is too long. Keep it under 40 characters.")
		return
	}
	r.status, r.res, r.note, r.closedBy, r.closedAt = "closed", res, note.clean, ch.name, l.now()
	r.claimedBy, r.claimedRank = "", 0
	if l.e.online[r.reporter] {
		bugHit("notify-online")
		l.tellClosed(o, r)
	} else {
		list := append(l.notify[r.reporter], id)
		if len(list) > bugNotifyIDs {
			list = list[1:]
		}
		l.notify[r.reporter] = list
	}
	l.audit("close")
	bugHit("close")
	o.to(ch.name, fmt.Sprintf("Report %d closed.", id))
}

func (l *BugsLaw) pReopen(o bugOut, ch bugChar, id int) {
	if !l.allowed(o, ch, false) {
		return
	}
	r := l.target(o, ch, id)
	if r == nil {
		return
	}
	if r.status != "closed" {
		o.to(ch.name, fmt.Sprintf("Report %d is not closed.", id))
		return
	}
	if l.openCount() >= bugMaxOpen {
		bugHit("reopen-full")
		o.to(ch.name, bugFull)
		return
	}
	if slices.Contains(l.notify[r.reporter], id) {
		bugHit("reopen-clears-notice")
		l.notify[r.reporter] = bugRemove(l.notify[r.reporter], id)
		if len(l.notify[r.reporter]) == 0 {
			delete(l.notify, r.reporter)
		}
	}
	r.status, r.res, r.note, r.closedBy, r.closedAt, r.notified = "open", "", "", "", 0, false
	if len(r.comments) < bugCommentsMax { // contract: only while the report has room
		r.comments = append(r.comments, bugCom{"system", "Reopened by " + ch.name + ".", l.now()})
	}
	l.audit("reopen")
	bugHit("reopen")
	o.to(ch.name, fmt.Sprintf("Report %d reopened.", id))
}

func (l *BugsLaw) pPurge(o bugOut, ch bugChar, id int) {
	if !l.allowed(o, ch, true) {
		return
	}
	r := l.target(o, ch, id)
	if r == nil {
		return
	}
	for name, list := range l.notify {
		if slices.Contains(list, id) {
			bugHit("purge-clears-notice")
		}
		l.notify[name] = bugRemove(list, id)
		if len(l.notify[name]) == 0 {
			delete(l.notify, name)
		}
	}
	r.purged, r.status, r.closedAt = true, "closed", l.now()
	l.audit("purge")
	bugHit("purge")
	o.to(ch.name, fmt.Sprintf("Report %d purged.", id))
}

func (l *BugsLaw) pForward(o bugOut, ch bugChar) {
	if l.allowed(o, ch, true) {
		o.to(ch.name, "Forwarding is off.")
	}
}

func (l *BugsLaw) pUnknown(o bugOut, ch bugChar) {
	if l.allowed(o, ch, false) {
		o.to(ch.name, "Usage: /bugs [open|claimed|closed|show|claim|release|comment|close|reopen] ...")
	}
}

// ----- one function per command, for the actions

func (l *BugsLaw) show(ch bugChar, id int) error {
	return l.cmd(ch, fmt.Sprintf("/bugs show %d", id), func(o bugOut) { l.pShow(o, ch, id) })
}
func (l *BugsLaw) claim(ch bugChar, id int) error {
	return l.cmd(ch, fmt.Sprintf("/bugs claim %d", id), func(o bugOut) { l.pClaim(o, ch, id) })
}
func (l *BugsLaw) release(ch bugChar, id int) error {
	return l.cmd(ch, fmt.Sprintf("/bugs release %d", id), func(o bugOut) { l.pRelease(o, ch, id) })
}
func (l *BugsLaw) comment(ch bugChar, id int, p bugTxt) error {
	return l.cmd(ch, fmt.Sprintf("/bugs comment %d %s", id, p.raw), func(o bugOut) { l.pComment(o, ch, id, p) })
}
func (l *BugsLaw) closeRep(ch bugChar, id int, res string, note bugTxt) error {
	line := fmt.Sprintf("/bugs close %d", id)
	if res != "" {
		line += " " + res + " " + note.raw
	}
	return l.cmd(ch, line, func(o bugOut) { l.pClose(o, ch, id, res, note) })
}
func (l *BugsLaw) reopen(ch bugChar, id int) error {
	return l.cmd(ch, fmt.Sprintf("/bugs reopen %d", id), func(o bugOut) { l.pReopen(o, ch, id) })
}
func (l *BugsLaw) purge(ch bugChar, id int) error {
	return l.cmd(ch, fmt.Sprintf("/bugs purge %d", id), func(o bugOut) { l.pPurge(o, ch, id) })
}

func (l *BugsLaw) list(ch bugChar, only string, page int, hasArg bool) error {
	line := "/bugs " + only
	if hasArg {
		line += fmt.Sprintf(" %d", page)
	}
	return l.cmd(ch, line, func(o bugOut) { l.pList(o, ch, only, page, hasArg) })
}

func (l *BugsLaw) closedList(ch bugChar, before int, hasArg bool) (int, error) {
	line, more := "/bugs closed", 0
	if hasArg {
		line += fmt.Sprintf(" before %d", before)
	}
	err := l.cmd(ch, line, func(o bugOut) { more = l.pClosed(o, ch, before, hasArg) })
	return more, err
}

// pickID turns a number into an id: mostly a real one, sometimes the next, 0 or a far one.
func (l *BugsLaw) pickID(n int) int {
	ids := l.ids()
	switch k := n % (len(ids) + 3); {
	case k < len(ids):
		return ids[k]
	case k == len(ids):
		return l.next
	case k == len(ids)+1:
		return 0
	}
	return l.next + 40
}

var bugResolutions = []string{"", "fixed", "wontfix", "duplicate", "invalid", "done", "bogus"}

// restart is a crash and a start on the same database. How the database looks after the crash varies.
func (l *BugsLaw) restart(how string) error {
	if err := l.e.stop(); err != nil {
		return err
	}
	switch how {
	case "stale": // the last write of bug/meta never happened
		if v, ok := l.e.docs["bug/meta"]; ok {
			var m map[string]any
			if err := json.Unmarshal([]byte(v), &m); err != nil {
				return err
			}
			m["next"], m["open"] = 1, map[string]any{}
			b, _ := json.Marshal(m)
			l.e.docs["bug/meta"] = string(b)
			bugHit("restart-stale")
		}
	case "lost":
		if _, ok := l.e.docs["bug/meta"]; ok {
			delete(l.e.docs, "bug/meta")
			l.notify = map[string][]int{} // the pending notices lived there only
			bugHit("restart-lost")
		}
	}
	l.resetMemory()
	bugHit("restart")
	return l.e.boot()
}

// ----- fixed scripts: the rare cases, reached on every run that draws them, not by luck

func bugPlain(s string) bugTxt { return bugTxt{raw: s, clean: s} }

func (l *BugsLaw) sweep() error { // adam closes everything that is open
	for _, r := range l.listed("open") {
		if err := l.closeRep(bugCharOf("adam"), r.id, "done", bugTexts[10]); err != nil {
			return err
		}
	}
	return nil
}

func (l *BugsLaw) fresh() error { // nothing open, and every rate window over
	if err := l.sweep(); err != nil {
		return err
	}
	return l.wait(11 * time.Minute)
}

func bugDo(steps ...func() error) error {
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	return nil
}

func (l *BugsLaw) scriptRates() error {
	alice, alicia := bugCharOf("alice"), bugCharOf("alicia")
	if err := l.fresh(); err != nil {
		return err
	}
	for _, s := range []string{"rate A 1", "rate A 2", "rate A 3", "rate A 1"} { // the third is too fast, the last a repeat
		if err := l.file(alice, "bug", bugPlain(s)); err != nil {
			return err
		}
	}
	for _, s := range []string{"rate B 1", "rate B 2"} { // the account has no room for the second
		if err := l.file(alicia, "idea", bugPlain(s)); err != nil {
			return err
		}
	}
	return nil
}

func (l *BugsLaw) scriptNotices() error {
	bobby, wanda, wendy := bugCharOf("bobby"), bugCharOf("wanda"), bugCharOf("wendy")
	if err := l.fresh(); err != nil {
		return err
	}
	a := l.next
	if err := bugDo(
		func() error { return l.file(bobby, "bug", bugPlain("notice online")) },
		func() error { return l.claim(wanda, a) },
		func() error { return l.closeRep(wendy, a, "fixed", bugTexts[1]) }, // told at once, with a note
		func() error { return l.file(bobby, "typo", bugPlain("notice offline")) },
		func() error { return l.logout(bobby) },
		func() error { return l.closeRep(wanda, a+1, "done", bugTexts[7]) },
		func() error { return l.login(bobby) }, // told now
		func() error { return l.logout(bobby) },
		func() error { return l.login(bobby) }, // not told again
		func() error { return l.wait(11 * time.Minute) },
		func() error { return l.file(bobby, "idea", bugPlain("notice reopened")) },
		func() error { return l.logout(bobby) },
		func() error { return l.closeRep(wanda, a+2, "invalid", bugTexts[0]) },
		func() error { return l.reopen(wendy, a+2) },
		func() error { return l.login(bobby) }, // a reopened report tells nobody
		func() error { return l.closeRep(wanda, a+2, "wontfix", bugTexts[10]) },
		func() error { return l.closeRep(wanda, a+2, "fixed", bugTexts[10]) }, // closed twice: no second notice
	); err != nil {
		return err
	}
	return nil
}

func (l *BugsLaw) scriptOverflow() error {
	wendy, wanda := bugCharOf("wendy"), bugCharOf("wanda")
	if err := l.fresh(); err != nil {
		return err
	}
	var mine []int
	for i := 1; i <= 6; i++ {
		id := l.next
		if err := l.file(wendy, "bug", bugPlain(fmt.Sprintf("overflow %d", i))); err != nil {
			return err
		}
		if l.reps[id] != nil {
			mine = append(mine, id)
		}
	}
	if err := l.logout(wendy); err != nil {
		return err
	}
	for _, id := range mine {
		if err := l.closeRep(wanda, id, "fixed", bugTexts[10]); err != nil {
			return err
		}
	}
	return bugDo(func() error { return l.login(wendy) }, func() error { return l.logout(wendy) }, func() error { return l.login(wendy) })
}

func (l *BugsLaw) scriptRanks() error {
	wendy, wanda, sean, adam := bugCharOf("wendy"), bugCharOf("wanda"), bugCharOf("sean"), bugCharOf("adam")
	if err := l.fresh(); err != nil {
		return err
	}
	r := l.next
	return bugDo(
		func() error { return l.file(wendy, "bug", bugPlain("rank test")) },
		func() error { return l.claim(sean, r) },
		func() error { return l.claim(wanda, r) },   // below the claimer: refused
		func() error { return l.release(wanda, r) }, // likewise
		func() error { return l.logout(sean) },
		func() error { return l.release(wanda, r) }, // sean is away: his rank at the claim counts
		func() error { return l.claim(wanda, r) },
		func() error { return l.claim(adam, r) },    // higher: takes over
		func() error { return l.release(wendy, r) }, // refused
		func() error { return l.release(adam, r) },
		func() error { return l.claim(wanda, r) },
		func() error { return l.claim(wendy, r) },   // equal rank: takes over
		func() error { return l.claim(wendy, r) },   // already hers
		func() error { return l.release(wanda, r) }, // equal rank releases another's claim
		func() error { return l.claim(sean, r) },
		func() error { return l.list(sean, "claimed", 0, false) },
		func() error { return l.release(sean, r) },
		func() error { return l.release(sean, r) }, // not claimed
	)
}

func (l *BugsLaw) scriptFlood() error {
	wendy, wanda := bugCharOf("wendy"), bugCharOf("wanda")
	if err := l.fresh(); err != nil {
		return err
	}
	first := l.next
	for i := 1; i <= 8; i++ { // wizards have no rate limit; the open cap stops the last two
		if err := l.file(wendy, "bug", bugPlain(fmt.Sprintf("flood %d", i))); err != nil {
			return err
		}
	}
	return bugDo(
		func() error { return l.closeRep(wanda, first, "fixed", bugTexts[10]) },
		func() error { return l.file(wendy, "bug", bugPlain("flood extra")) },
		func() error { return l.reopen(wanda, first) }, // no room
		func() error { return l.closeRep(wanda, first+1, "fixed", bugTexts[10]) },
		func() error { return l.reopen(wanda, first) },
	)
}

func (l *BugsLaw) scriptChurn() error {
	wendy, wanda := bugCharOf("wendy"), bugCharOf("wanda")
	if err := l.sweep(); err != nil {
		return err
	}
	for i := 1; i <= bugMaxTotal+2; i++ {
		id := l.next
		if err := l.file(wendy, "idea", bugPlain(fmt.Sprintf("churn %d", i))); err != nil {
			return err
		}
		if l.reps[id] == nil { // refused: the total cap
			return nil
		}
		if err := l.closeRep(wanda, id, "done", bugTexts[10]); err != nil {
			return err
		}
	}
	return nil
}

func (l *BugsLaw) scriptComments() error {
	wendy, wanda := bugCharOf("wendy"), bugCharOf("wanda")
	if err := l.fresh(); err != nil {
		return err
	}
	c := l.next
	if err := l.file(wendy, "bug", bugPlain("comment test")); err != nil {
		return err
	}
	for i := 1; i <= 5; i++ { // the fifth is over the cap
		if err := l.comment(wanda, c, bugPlain(fmt.Sprintf("c%d {red}", i))); err != nil {
			return err
		}
	}
	return bugDo(
		func() error { return l.comment(wanda, c, bugTexts[9]) },
		func() error { return l.comment(wanda, c, bugTexts[13]) },
		func() error { return l.closeRep(wanda, c, "fixed", bugTexts[2]) },
		func() error { return l.reopen(wanda, c) },
		func() error { return l.show(wanda, c) },
	)
}

func (l *BugsLaw) scriptLists() error {
	wendy, wanda := bugCharOf("wendy"), bugCharOf("wanda")
	if err := l.fresh(); err != nil {
		return err
	}
	var ids []int
	for i := 1; i <= 6; i++ {
		ids = append(ids, l.next)
		if err := l.file(wendy, "typo", bugPlain(fmt.Sprintf("list %d é", i))); err != nil {
			return err
		}
	}
	for _, id := range ids[:2] {
		if err := l.closeRep(wanda, id, "fixed", bugTexts[10]); err != nil {
			return err
		}
	}
	for _, step := range []func() error{
		func() error { return l.claim(wanda, ids[5]) },
		func() error { return l.list(wanda, "open", 0, false) },
		func() error { return l.list(wanda, "open", 1, true) },
		func() error { return l.list(wanda, "claimed", 1, true) },
		func() error { return l.list(wanda, "open", 0, true) },
		func() error { return l.list(wanda, "open", 99, true) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	before, hasArg := 0, false
	for range 4 { // follow the "More:" lines of /bugs closed
		more, err := l.closedList(wanda, before, hasArg)
		if err != nil {
			return err
		}
		if more == 0 {
			break
		}
		before, hasArg = more, true
	}
	return nil
}

func (l *BugsLaw) scriptHostile() error {
	wendy, wanda := bugCharOf("wendy"), bugCharOf("wanda")
	if err := l.sweep(); err != nil {
		return err
	}
	for _, t := range bugTexts {
		id := l.next
		if err := l.file(wendy, "bug", t); err != nil {
			return err
		}
		if l.reps[id] == nil {
			continue
		}
		if err := bugDo(
			func() error { return l.show(wanda, id) },
			func() error { return l.comment(wanda, id, t) },
			func() error { return l.closeRep(wanda, id, "fixed", t) },
			func() error { return l.show(wanda, id) },
		); err != nil {
			return err
		}
	}
	_, err := l.closedList(wanda, 0, false)
	return err
}

func (l *BugsLaw) scriptPurge() error {
	bobby, wanda, adam := bugCharOf("bobby"), bugCharOf("wanda"), bugCharOf("adam")
	if err := l.fresh(); err != nil {
		return err
	}
	p := l.next
	return bugDo(
		func() error { return l.file(bobby, "bug", bugPlain("purge test")) },
		func() error { return l.logout(bobby) },
		func() error { return l.closeRep(wanda, p, "fixed", bugTexts[0]) },
		func() error { return l.purge(wanda, p) }, // not an admin
		func() error { return l.purge(adam, p) },
		func() error { return l.login(bobby) }, // nothing to tell
		func() error { return l.show(wanda, p) },
		func() error { return l.comment(wanda, p, bugPlain("x")) },
		func() error { return l.reopen(wanda, p) },
		func() error { return l.purge(adam, p) },
		func() error { _, err := l.closedList(wanda, 0, false); return err },
	)
}

// ----- the actions

func bugNames(staff bool) []string {
	if staff {
		return []string{"wanda", "wendy", "sean", "adam", "wanda", "wendy", "alice", "bobby"}
	}
	return []string{"alice", "alicia", "bobby", "wanda", "wendy", "sean", "adam", "wendy", "alice"}
}

func (l *BugsLaw) Actions() []lexlegis.ActionDef {
	ch := func(staff bool) lexlegis.Input { return lexlegis.In("who", gen.Choice(bugNames(staff))) }
	idn := lexlegis.In("id", gen.Int(0, 40))
	txt := lexlegis.In("text", gen.Int(0, len(bugTexts)-1))
	fixed := func(name string, f func() error) lexlegis.ActionDef {
		return lexlegis.Action(name, lexlegis.Inputs{}, f)
	}
	return []lexlegis.ActionDef{
		lexlegis.Action("file", lexlegis.Inputs{ch(false), lexlegis.In("kind", gen.Choice([]string{"bug", "typo", "idea"})), txt},
			func(who, kind string, t int) error { return l.file(bugCharOf(who), kind, bugTexts[t]) }),
		lexlegis.Action("list", lexlegis.Inputs{ch(true), lexlegis.In("which", gen.Choice([]string{"open", "claimed", "closed"})), lexlegis.In("page", gen.Int(0, 4)), lexlegis.In("arg", gen.Bool())},
			func(who, which string, page int, arg bool) error {
				if which == "closed" {
					_, err := l.closedList(bugCharOf(who), page*3, arg)
					return err
				}
				return l.list(bugCharOf(who), which, page, arg)
			}),
		lexlegis.Action("show", lexlegis.Inputs{ch(true), idn}, func(who string, n int) error { return l.show(bugCharOf(who), l.pickID(n)) }),
		lexlegis.Action("claim", lexlegis.Inputs{ch(true), idn}, func(who string, n int) error { return l.claim(bugCharOf(who), l.pickID(n)) }),
		lexlegis.Action("release", lexlegis.Inputs{ch(true), idn}, func(who string, n int) error { return l.release(bugCharOf(who), l.pickID(n)) }),
		lexlegis.Action("comment", lexlegis.Inputs{ch(true), idn, txt}, func(who string, n, t int) error {
			return l.comment(bugCharOf(who), l.pickID(n), bugTexts[t])
		}),
		lexlegis.Action("close", lexlegis.Inputs{ch(true), idn, lexlegis.In("res", gen.Int(0, len(bugResolutions)-1)), txt}, func(who string, n, r, t int) error {
			return l.closeRep(bugCharOf(who), l.pickID(n), bugResolutions[r], bugTexts[t])
		}),
		lexlegis.Action("reopen", lexlegis.Inputs{ch(true), idn}, func(who string, n int) error { return l.reopen(bugCharOf(who), l.pickID(n)) }),
		lexlegis.Action("purge", lexlegis.Inputs{ch(true), idn}, func(who string, n int) error { return l.purge(bugCharOf(who), l.pickID(n)) }),
		lexlegis.Action("forward", lexlegis.Inputs{ch(true)}, func(who string) error {
			c := bugCharOf(who)
			return l.cmd(c, "/bugs forward", func(o bugOut) { l.pForward(o, c) })
		}),
		lexlegis.Action("unknown", lexlegis.Inputs{ch(true)}, func(who string) error {
			c := bugCharOf(who)
			return l.cmd(c, "/bugs frobnicate 3", func(o bugOut) { l.pUnknown(o, c) })
		}),
		lexlegis.Action("login", lexlegis.Inputs{ch(false)}, func(who string) error {
			if c := bugCharOf(who); !l.e.online[c.name] {
				return l.login(c)
			}
			return nil
		}),
		lexlegis.Action("logout", lexlegis.Inputs{ch(false)}, func(who string) error { return l.logout(bugCharOf(who)) }),
		lexlegis.Action("wait", lexlegis.Inputs{lexlegis.In("secs", gen.Choice([]int{1, 30, 120, 599, 601, 3000, 90000}))},
			func(s int) error { return l.wait(time.Duration(s) * time.Second) }),
		fixed("restart", func() error { return l.restart("clean") }),
		fixed("restart_stale_meta", func() error { return l.restart("stale") }),
		fixed("restart_lost_meta", func() error { return l.restart("lost") }),
		fixed("script_rates", l.scriptRates),
		fixed("script_notices", l.scriptNotices),
		fixed("script_overflow", l.scriptOverflow),
		fixed("script_ranks", l.scriptRanks),
		fixed("script_flood", l.scriptFlood),
		fixed("script_churn", l.scriptChurn),
		fixed("script_comments", l.scriptComments),
		fixed("script_lists", l.scriptLists),
		fixed("script_hostile", l.scriptHostile),
		fixed("script_purge", l.scriptPurge),
	}
}

// ----- the rules checked after every action

func bugIDs(v any) []int {
	out := []int{}
	list, _ := v.([]any) // an empty Lua table is stored as {}
	for _, x := range list {
		out = append(out, int(x.(float64)))
	}
	return out
}

// verifier is what the checks need of lexlegis.C, so they can also run between the steps of a script.
type verifier interface {
	Verify(ok bool, format string, args ...any)
}

type bugChecker struct{ err error }

func (b *bugChecker) Verify(ok bool, format string, args ...any) {
	if !ok && b.err == nil {
		b.err = fmt.Errorf(format, args...)
	}
}

func (l *BugsLaw) Check(c *lexlegis.C) { l.verify(c) }

func (l *BugsLaw) verify(c verifier) {
	e := l.e
	c.Verify(e.bad == nil, "%v", e.bad)
	// What clients were told: report closings exactly as often as the model says, nothing from the probes.
	for ; l.histAt < len(e.history); l.histAt++ {
		s := e.history[l.histAt]
		if s.id == 0 {
			for _, m := range bugProbeRe.FindAllStringSubmatch(s.text, -1) {
				c.Verify(m[3] == "denied", "the builder file's %s of %q was %s", m[1], m[2], m[3])
				l.probes++
			}
			continue
		}
		who, _ := bugCharOfConn(s.id)
		for _, m := range bugClosedRe.FindAllStringSubmatch(s.text, -1) {
			l.gotTold[who.name+"#"+m[1]]++
		}
	}
	c.Verify(fmt.Sprint(l.gotTold) == fmt.Sprint(l.told), "report closings told: %v, model %v", l.gotTold, l.told)

	audits := map[string]int{}
	for k, v := range e.docs {
		c.Verify(!strings.Contains(v, "pwned"), "the builder file wrote %s", k)
		c.Verify(!strings.Contains(v, accGood1) && !strings.Contains(v, accWrong), "a password was stored in %s", k)
		c.Verify(len(v) < 8000, "%s is %d bytes", k, len(v))
		if strings.HasPrefix(k, "audit/") {
			var a map[string]any
			c.Verify(json.Unmarshal([]byte(v), &a) == nil, "audit %s", k)
			if kind, _ := a["kind"].(string); strings.HasPrefix(kind, "bug.") {
				audits[kind]++
			}
		}
	}
	c.Verify(fmt.Sprint(audits) == fmt.Sprint(l.audits), "audit entries %v, model %v", audits, l.audits)

	stored := 0
	for k, v := range e.docs {
		if !strings.HasPrefix(k, "bug/r/") {
			continue
		}
		stored++
		var d map[string]any
		c.Verify(json.Unmarshal([]byte(v), &d) == nil, "%s is not JSON", k)
		idf, isNum := d["id"].(float64)
		c.Verify(isNum, "%s holds no report: %s", k, v)
		if !isNum {
			continue
		}
		id := int(idf)
		c.Verify(k == fmt.Sprintf("bug/r/%08d", id), "key %s holds report %d", k, id)
		r := l.reps[id]
		c.Verify(r != nil, "stored report %d is not in the model", id)
		if r == nil {
			continue
		}
		rev, _ := d["rev"].(float64)
		c.Verify(rev >= l.rev[id], "report %d: rev went from %v to %v", id, l.rev[id], rev)
		l.rev[id] = rev
		if r.purged {
			c.Verify(d["purged"] == true && d["text"] == nil && d["reporter"] == nil && d["status"] == "closed", "report %d is not a tombstone: %s", id, v)
			continue
		}
		c.Verify(d["purged"] == nil && d["kind"] == r.kind && d["status"] == r.status && d["text"] == r.text, "report %d is %s, model %+v", id, v, r)
		rep, _ := d["reporter"].(map[string]any)
		c.Verify(rep["name"] == r.reporter && rep["account"] != nil, "report %d reporter %v", id, rep)
		str := func(key string) string { s, _ := d[key].(string); return s }
		c.Verify(str("claimed_by") == r.claimedBy && str("resolution") == r.res && str("resolution_text") == r.note, "report %d: %s", id, v)
		c.Verify(len(r.text) <= bugTextMax && len(r.note) <= bugNoteMax, "report %d is over its caps", id)
		coms, _ := d["comments"].([]any)
		c.Verify(len(coms) == len(r.comments), "report %d has %d comments, model %d", id, len(coms), len(r.comments))
		for i, cm := range coms {
			if i < len(r.comments) {
				m := cm.(map[string]any)
				c.Verify(m["text"] == r.comments[i].text && m["by"] == r.comments[i].by, "report %d comment %d is %v", id, i, m)
			}
		}
		n, _ := d["notified"].(bool)
		c.Verify(n == r.notified, "report %d notified=%v, model %v", id, n, r.notified)
		if r.status == "closed" {
			c.Verify(str("closed_by") == r.closedBy, "report %d closed_by %q", id, str("closed_by"))
		}
	}
	c.Verify(stored == len(l.reps), "%d reports stored, model has %d (ids are never reused or lost)", stored, len(l.reps))

	if v, ok := e.docs["bug/meta"]; ok {
		var m map[string]any
		c.Verify(json.Unmarshal([]byte(v), &m) == nil, "meta is not JSON")
		next, _ := m["next"].(float64)
		// A stale meta may sit in the database until the next write; the lib's own count is what hands out ids.
		c.Verify(int(next) <= l.next && int(next) >= 1, "meta.next %v, model %d", next, l.next)
		var open []int
		for _, id := range l.ids() {
			if r := l.reps[id]; !r.purged && r.status != "closed" {
				open = append(open, id)
			}
		}
		c.Verify(fmt.Sprint(bugIDs(m["open"])) == fmt.Sprint(append([]int{}, open...)) || (len(open) == 0 && len(bugIDs(m["open"])) == 0),
			"meta.open %v, model %v", m["open"], open)
		notify := map[string]string{}
		if nm, ok := m["notify"].(map[string]any); ok {
			for name, list := range nm {
				// A reopen leaves an empty list behind in the lib (it counts toward the 500-name cap); not a rule here.
				if ids := bugIDs(list); len(ids) > 0 {
					notify[name] = fmt.Sprint(ids)
				}
			}
		}
		want := map[string]string{}
		for name, list := range l.notify {
			want[name] = fmt.Sprint(list)
		}
		c.Verify(fmt.Sprint(notify) == fmt.Sprint(want), "meta.notify %v, model %v", notify, want)
	} else {
		c.Verify(len(l.reps) == 0, "reports exist but there is no meta")
	}
}

func (*BugsLaw) Runs() int       { return 30 }
func (*BugsLaw) MaxActions() int { return 25 }

func TestBugsLaw(t *testing.T) {
	dir := bugLibDir(t, bugCfg)
	keys := []string{"filed", "filed-player", "dup", "rate", "rateacct", "full-open", "full-total", "toolong", "badchars", "usage",
		"claim", "takeover", "takeover-denied", "offline-claimer-rank", "release", "release-denied", "release-other",
		"comment", "comment-cap", "close", "closed-twice", "reopen", "reopen-full", "reopen-clears-notice", "purge", "purge-clears-notice",
		"show", "list-more", "list-empty", "list-claimed", "closed-list", "closed-more", "deny", "nosuch",
		"notify-online", "notify-offline", "notify-overflow", "restart", "restart-stale", "restart-lost"}
	reach(t, func() { lexlegis.Run(t, func() *BugsLaw { return &BugsLaw{dir: dir} }) }, func() bool {
		bugSeen.Lock()
		defer bugSeen.Unlock()
		for _, k := range keys {
			if bugSeen.n[k] == 0 {
				return false
			}
		}
		return true
	})
	bugSeen.Lock()
	defer bugSeen.Unlock()
	for _, k := range keys {
		t.Logf("%s: %d", k, bugSeen.n[k])
		if bugSeen.n[k] == 0 {
			t.Errorf("the law never exercised %s, so it checks nothing about it", k)
		}
	}
}

// The law lets the box's own decoration through and still catches a player's tags.
func TestBugVetAllowsBoxMarkupOnly(t *testing.T) {
	ok := []string{
		"{visual}┌──────┐\n{/visual}{visual}│ {/visual}hi{visual}    │{/visual}\n",
		"{visual}{#ff0000}┌{#e00020}─{/}{/visual}",
		"{visual}{cyan}╔═{/}{/visual}{visual}{c33}+-|{/}{/visual}",
		"{visual}{#3b82f6}┌{#3d81f6}─{/} Your characters {#5e74f6}─{#a855f7}┐{/}{/visual}{reader}Your characters:{/reader}\n",
		"{visual}+- Pick one -----+{/visual}{reader}Pick one:{/reader}\n",
	}
	bad := []string{
		"{visual}hidden{/visual}",
		"{visual}",
		"{reader}x{/reader}",
		"{visual}{red}text{/}{/visual}",
		"{red}boom",
		"{visual}hidden text{/visual}{reader}x:{/reader}",
		"{visual}┌ evil{/}{/visual}",
		"{visual}┌ evil ┐ {red}x{/visual}",
	}
	for _, s := range ok {
		if err := bugVet(bugSend{id: 1, text: s}); err != nil {
			t.Errorf("box markup refused %q: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := bugVet(bugSend{id: 1, text: s}); err == nil {
			t.Errorf("player markup allowed: %q", s)
		}
	}
}
