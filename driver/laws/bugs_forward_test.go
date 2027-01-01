package laws_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// ForwardLaw: the real bug service forwarding reports to a fake Discord or JSON endpoint, with
// errors from lib_error filing reports on their own. The fake HTTP host answers whatever the law
// chooses (success, 429 with retry-after, 5xx, 3xx, 4xx, driver errors, "busy", "not configured").
// The model is the contract's delivery table: which attempts are allowed and when, what each
// answer does to a report, and what every request may hold.

const (
	fwdTries     = 6
	fwdMax       = 120
	fwdAutoRate  = 3
	fwdAutoOpen  = 4
	fwdAutoWin   = 600
	fwdErrPer    = 3
	fwdErrMsgMax = 60
)

func fwdCfg(kind string, names bool, literal bool) string {
	extra := ""
	if literal {
		extra = `url = "https://discord.example/api/webhooks/1/abc",`
	}
	return fmt.Sprintf(`text_max = 100, page_size = 5, rate_limit = 1000, rate_account = 1000, max_open = 400, max_reports = 600,
  auto_report = true, auto_min_count = 1, auto_rate = %d, auto_window = %d, auto_max_open = %d, auto_reopen_after = 3600,
  error_ring = 5, errors_per_report = %d, error_msg_max = %d,
  forward = { kind = %q, names = %v, url_secret = "bug_webhook", auth_secret = "bug_token", tries = %d, gap = 15, max = %d, %s },`,
		fwdAutoRate, fwdAutoWin, fwdAutoOpen, fwdErrPer, fwdErrMsgMax, kind, names, fwdTries, fwdMax, extra)
}

// What a player or an error may carry that must never reach the outside service.
var fwdSecrets = []string{"hunter2", "10.1.2.3", "evil.example", "SECRETTOKEN", "bob@example.com", "2001:db8", "abcdefghijklmnopqrstuvwxyz0123"}

var fwdErrors = []struct {
	conn bool // from a connected player
	msg  string
}{
	{true, "lode/std/room.lua:12: boom 17"},
	{false, "lode/std/room.lua:12: boom 99"},
	{true, "lode/std/room.lua:40: other {red} @everyone"},
	{false, "std/a.lua:3: bad password=hunter2 for 10.1.2.3"},
	{true, "std/b.lua:4: cannot reach http://evil.example/hook?token=SECRETTOKENxxxxxxxxxxxxxxxxxxxx now"},
	{false, "std/c.lua:5: mail bob@example.com failed from 2001:db8::1"},
	{true, "std/d.lua:6: key: abcdefghijklmnopqrstuvwxyz0123 rejected"},
	{false, "error while handling a hidden line (message withheld)"},
	{true, "timed out after 5s"},
	{false, "std/e.lua:7: " + strings.Repeat("long ", 200)},
	{true, "std/f.lua:8: <@123> **bold** `code` [l](u) _x_ ~y~ |s| #h \\ end"},
}

var fwdTexts = []string{
	"the door is stuck",
	"{red}boom{/} @everyone <@123> @here",
	"**bold** _it_ ~x~ `c` |s| #h [a](b) \\ back\\ \\\\",
	"caf\u00e9 \u2603 \U0001F600 " + strings.Repeat("\u00e9", 40),
	strings.Repeat("a", 90),
	strings.Repeat("(*)", 30),
}

// What the fake service can answer. kind is the contract's table.
var fwdAnswers = []struct {
	status int
	retry  string
	err    string
	kind   string // "sent", "retry", "fatal"
}{
	{200, "", "", "sent"}, {204, "", "", "sent"}, {201, "", "", "sent"},
	{429, "120", "", "retry"}, {429, "", "", "retry"}, {429, "999999", "", "retry"}, {429, "abc", "", "retry"}, {429, "0", "", "retry"},
	{500, "", "", "retry"}, {503, "7", "", "retry"}, {502, "", "", "retry"},
	{302, "", "", "fatal"}, {400, "", "", "fatal"}, {403, "", "", "fatal"}, {404, "", "", "fatal"},
	{0, "", "denied: not allowed", "fatal"}, {0, "", "bad request: x", "fatal"},
	{0, "", "failed: timeout", "retry"}, {0, "", "rate limited", "retry"},
}

type fwdRep struct {
	id               int
	kind             string
	auto             bool
	eligible         bool
	state            string // pending, sent, failed, "" (not forwarded)
	tries            int
	due              int64
	closed, purged   bool
	created          int64
	attempts, sentOK int
	epoch            int // which start of the server filed it
}

type ForwardLaw struct {
	dirs    map[string]string
	variant string
	kind    string
	names   bool
	literal bool

	e    *bugEnv
	reps map[int]*fwdRep

	inflight int
	off      bool
	streak   int
	rest     int64

	bad     error
	histAt  int
	bodies  []string
	epoch   int
	autoSeq int
	storm   int
}

var fwdVariants = []string{"discord", "discord-names", "json", "json-names", "literal"}
var fwdRun atomic.Int64

var fwdSeen = struct {
	m map[string]*atomic.Int64
}{m: map[string]*atomic.Int64{}}

func init() {
	for _, k := range []string{"sent", "retry-429", "retry-5xx", "retry-after-used", "retry-error", "fatal", "failed-by-tries", "busy", "off",
		"rest", "resend-after-restart", "late-reply-purged", "not-forwarded", "auto", "storm-capped", "closed-forwarded", "retry-cmd",
		"settled", "discord", "json", "names", "literal", "scrubbed", "cut", "dedup"} {
		fwdSeen.m[k] = &atomic.Int64{}
	}
}

func fwdHit(k string) { fwdSeen.m[k].Add(1) }

func (l *ForwardLaw) fail(format string, a ...any) {
	if l.bad == nil {
		l.bad = fmt.Errorf(format, a...)
	}
}

func (l *ForwardLaw) now() int64 { return l.e.h.now.Unix() }

func (l *ForwardLaw) Given() error {
	n := fwdRun.Add(1)
	l.variant = fwdVariants[int(n)%len(fwdVariants)]
	l.literal = l.variant == "literal"
	l.kind = strings.TrimSuffix(l.variant, "-names")
	l.names = strings.HasSuffix(l.variant, "-names")
	if l.literal {
		l.kind = "discord"
	}
	l.e = &bugEnv{dir: l.dirs[l.variant]}
	l.reps = map[int]*fwdRep{}
	l.inflight, l.off, l.streak, l.rest, l.histAt, l.bad = 0, false, 0, 0, 0, nil
	l.bodies, l.autoSeq, l.storm, l.epoch = nil, 0, 0, 0
	if err := l.e.setup(); err != nil {
		return err
	}
	// Every run starts the same way, so what it must catch does not depend on the draw: one error
	// repeating far apart (one open report takes all repeats); then a storm of five different errors,
	// the first three carrying every kind of secret (the cap lets three through); then the service
	// takes every report that was filed.
	steps := []func() error{
		func() error { return l.libError(0, "std/same.lua:2: again 5") },
		func() error { return l.libError(0, "std/same.lua:2: again 6") },
		func() error { return l.advance(4000) },
		func() error { return l.libError(0, "std/same.lua:2: again 7") },
		func() error { return l.closeRep(1) }, // the open cap must not be what stops the storm
	}
	for _, e := range fwdErrors[3:7] {
		steps = append(steps, func() error { return l.libError(0, e.msg) })
	}
	steps = append(steps, func() error { return l.libError(0, "std/p1.lua:1: five") })
	for range 6 {
		steps = append(steps, func() error { return l.advance(31) }, func() error { return l.answer(0) })
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return l.after()
}

func (l *ForwardLaw) AfterRun() error { l.e.close(); return nil }

// ----- the primitives. Each ends in after(), which reads what the lib did.

func (l *ForwardLaw) player(ch bugChar) error {
	if l.e.online[ch.name] {
		return nil
	}
	_, err := l.e.login(ch)
	return err
}

func (l *ForwardLaw) say(ch bugChar, line string) error {
	if err := l.player(ch); err != nil {
		return err
	}
	if err := l.e.h.line(ch.conn, line); err != nil {
		return err
	}
	l.e.drain()
	return l.after()
}

func (l *ForwardLaw) advance(secs int) error {
	if err := l.e.advance(time.Duration(secs) * time.Second); err != nil {
		return err
	}
	return l.after()
}

func (l *ForwardLaw) libError(conn vm.ConnID, msg string) error {
	if err := l.e.rt.LibError(conn, errors.New(msg)); err != nil {
		return err
	}
	if err := l.e.h.pump(); err != nil {
		return err
	}
	l.e.drain()
	return l.after()
}

func (l *ForwardLaw) restart(mode string) error {
	if err := l.after(); err != nil {
		return err
	}
	if l.inflight != 0 {
		l.inflight = 0
		fwdHit("resend-after-restart")
	}
	if err := l.e.stop(); err != nil {
		return err
	}
	l.off, l.streak, l.rest = false, 0, 0
	l.epoch++ // the caps on automatic reports are counted in memory, per start of the server
	for _, r := range l.reps {
		r.due = 0
	}
	l.e.h.mode = mode // the new host takes over the mode
	if err := l.e.boot(); err != nil {
		return err
	}
	return l.after()
}

func (l *ForwardLaw) setMode(mode string) { l.e.h.mode = mode }

// ----- reading the lib's work

var fwdIDJSON = regexp.MustCompile(`"id":(\d+)`)
var fwdIDDiscord = regexp.MustCompile(`\\#(\d+)`)

// after registers new reports and checks every request attempt the lib has made since.
func (l *ForwardLaw) after() error {
	l.sync()
	for _, ev := range l.e.h.events {
		l.event(ev)
	}
	l.e.h.events = nil
	l.vetHistory()
	if l.bad == nil { // the rules hold after every step of a script, not only at its end
		chk := &bugChecker{}
		l.verify(chk)
		l.bad = chk.err
	}
	return l.bad
}

func (l *ForwardLaw) sync() {
	for k, v := range l.e.docs {
		if !strings.HasPrefix(k, "bug/r/") {
			continue
		}
		var d map[string]any
		if json.Unmarshal([]byte(v), &d) != nil {
			l.fail("%s is not JSON", k)
			continue
		}
		id := int(d["id"].(float64))
		if l.reps[id] != nil {
			continue
		}
		kind, _ := d["kind"].(string)
		r := &fwdRep{id: id, kind: kind, created: int64(d["created"].(float64)), epoch: l.epoch}
		r.auto, _ = d["auto"].(bool)
		r.eligible = !l.literal && (kind == "bug" || kind == "error")
		l.reps[id] = r
		fw, has := d["forward"].(map[string]any)
		switch {
		case r.eligible:
			r.state = "pending"
			if !has || fw["state"] != "pending" || fw["tries"] != float64(0) {
				l.fail("new report %d (%s) should wait to be forwarded: %s", id, kind, v)
			}
		case has:
			l.fail("report %d (%s) is not forwarded but has %v", id, kind, fw)
		default:
			fwdHit("not-forwarded")
		}
		if r.auto {
			fwdHit("auto")
		}
	}
}

func (l *ForwardLaw) event(ev bugEvent) {
	var m []string
	if l.kind == "json" {
		m = fwdIDJSON.FindStringSubmatch(string(ev.req.Body))
	} else {
		m = fwdIDDiscord.FindStringSubmatch(string(ev.req.Body))
	}
	if m == nil {
		l.fail("cannot find the report id in the request %q", string(ev.req.Body))
		return
	}
	id, _ := strconv.Atoi(m[1])
	r := l.reps[id]
	switch {
	case l.literal:
		l.fail("a request was made although the config has a literal url")
		return
	case r == nil || !r.eligible:
		l.fail("a request for report %d, which is not to be forwarded", id)
		return
	case r.purged:
		l.fail("a request for purged report %d", id)
		return
	case r.state != "pending":
		l.fail("a request for report %d, which is %s", id, r.state)
		return
	case l.off:
		l.fail("a request after the host said http is not configured (report %d)", id)
		return
	case l.rest > 0 && ev.t < l.rest:
		l.fail("a request at %d during the rest until %d (report %d)", ev.t, l.rest, id)
		return
	case ev.t < r.due:
		l.fail("report %d was sent at %d, %ds before its backoff ended", id, ev.t, r.due-ev.t)
		return
	case l.inflight != 0:
		l.fail("a request for report %d while report %d is still in flight", id, l.inflight)
		return
	}
	l.vetRequest(ev.req, r)
	r.attempts++
	if r.closed {
		fwdHit("closed-forwarded")
	}
	switch ev.result {
	case "ok":
		l.inflight = id
	case "off":
		fwdHit("off")
		l.off = true
	case "busy":
		fwdHit("busy")
		l.failure(r, "retry", 0, ev.t)
	}
}

// failure is what the lib must do after an attempt that did not deliver.
func (l *ForwardLaw) failure(r *fwdRep, kind string, retry int, t int64) {
	r.tries++
	l.streak++
	if kind == "fatal" || r.tries >= fwdTries {
		r.state = "failed"
		if kind != "fatal" {
			fwdHit("failed-by-tries")
		}
	} else {
		base := min(3600, 30<<(r.tries-1))
		wait := max(min(retry, 3600), base)
		if wait > base {
			fwdHit("retry-after-used")
		}
		r.due = t + int64(wait)
	}
	if l.streak == 20 {
		l.rest = t + 3600
		fwdHit("rest")
	}
}

// vetRequest holds every rule about what leaves for the outside service.
func (l *ForwardLaw) vetRequest(q vm.HTTPRequest, r *fwdRep) {
	body := string(q.Body)
	l.bodies = append(l.bodies, body)
	if strings.Contains(body, "[removed]") || strings.Contains(body, "\\[removed\\]") {
		fwdHit("scrubbed")
	}
	if q.URL != "" || q.URLSecret != "bug_webhook" || q.Method != http.MethodPost {
		l.fail("the request names a url or the wrong secret: %+v", q)
	}
	for _, h := range q.Headers {
		switch {
		case h.Name == "Content-Type" && h.Value == "application/json" && h.Secret == "":
		case h.Name == "Authorization" && l.kind == "json" && h.Secret == "bug_token" && h.Prefix == "Bearer " && h.Value == "":
		default:
			l.fail("unexpected header %+v", h)
		}
	}
	if l.kind == "json" && !slices.ContainsFunc(q.Headers, func(h vm.HTTPHeader) bool { return h.Name == "Authorization" }) {
		l.fail("the json request has no Authorization header")
	}
	for _, s := range fwdSecrets {
		if strings.Contains(body, s) {
			l.fail("the request holds %q: %s", s, body)
		}
	}
	if regexp.MustCompile(`\d+\.\d+\.\d+\.\d+`).MatchString(body) || strings.Contains(body, "://") {
		l.fail("the request holds an address: %s", body)
	}
	if !utf8.ValidString(body) || len(body) > 4096 {
		l.fail("the request body is invalid or too big (%d bytes)", len(body))
	}
	for _, c := range bugChars {
		if !l.names && strings.Contains(body, c.name) {
			l.fail("the request names character %s although names is off: %s", c.name, body)
		}
		_ = c
	}
	for k, v := range l.e.docs {
		if strings.HasPrefix(k, "account/") {
			var a map[string]any
			if json.Unmarshal([]byte(v), &a) == nil {
				if id, _ := a["id"].(string); id != "" && strings.Contains(body, id) {
					l.fail("the request holds an account id")
				}
			}
		}
	}
	if l.kind == "json" {
		fwdHit("json")
		var d map[string]any
		if err := json.Unmarshal([]byte(body), &d); err != nil {
			l.fail("json body does not parse: %v", err)
			return
		}
		for k := range d {
			if !slices.Contains([]string{"id", "kind", "status", "location", "text", "reporter", "auto", "created", "errors"}, k) {
				l.fail("json body has an unexpected key %q", k)
			}
		}
		rep, _ := d["reporter"].(string)
		known := rep == "system" || slices.ContainsFunc(bugChars, func(c bugChar) bool { return c.name == rep })
		if (!l.names && rep != "a player") || (l.names && !known) {
			l.fail("json reporter %q (names=%v)", rep, l.names)
		}
		if errs, _ := d["errors"].([]any); len(errs) > fwdErrPer {
			l.fail("json body has %d errors", len(errs))
		}
		return
	}
	fwdHit("discord")
	var d struct {
		Content string `json:"content"`
		Allowed struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		l.fail("discord body does not parse: %v", err)
		return
	}
	if !strings.Contains(body, `"allowed_mentions":{"parse":[]}`) || d.Allowed.Parse == nil || len(d.Allowed.Parse) != 0 {
		l.fail("discord body can ping: %s", body)
	}
	if len(d.Content) > fwdMax || len(d.Content) > 2000 || d.Content == "" {
		l.fail("discord content is %d bytes (cap %d)", len(d.Content), fwdMax)
	}
	if len(d.Content) > fwdMax-6 {
		fwdHit("cut")
	}
	c := d.Content
	for i := 0; i < len(c); i++ {
		switch ch := c[i]; {
		case ch == '\\':
			if i+1 >= len(c) || !strings.ContainsRune("\\*_~`|#[]()", rune(c[i+1])) {
				l.fail("discord content has a stray backslash at %d: %q", i, c)
				return
			}
			i++
		case strings.ContainsRune("*_~`|#[]()", rune(ch)):
			l.fail("discord content has unescaped %q: %q", ch, c)
			return
		case ch == '<' || ch == '>':
			l.fail("discord content has %q: %q", ch, c)
			return
		case ch == '@' && !strings.HasPrefix(c[i:], "@\u200b"):
			l.fail("discord content has a live @: %q", c)
			return
		}
	}
	if l.names && !r.auto && r.attempts == 1 && !strings.Contains(c, "From: ") && len(c) < fwdMax-30 {
		l.fail("names is on but there is no From line: %q", c)
	}
	if !l.names && strings.Contains(c, "From: ") && !strings.Contains(c, "From: a player") {
		l.fail("names is off but there is a From line: %q", c)
	}
}

// vetHistory: nothing planted ever reached a client.
func (l *ForwardLaw) vetHistory() {
	for ; l.histAt < len(l.e.history); l.histAt++ {
		s := l.e.history[l.histAt]
		for _, p := range fwdSecrets {
			if s.id != 0 && strings.Contains(s.text, p) {
				l.fail("client %d was sent %q: %q", s.id, p, s.text)
			}
		}
	}
	if l.e.bad != nil {
		l.fail("%v", l.e.bad)
	}
}

// ----- answering the service

func (l *ForwardLaw) answer(a int) error {
	h := l.e.h
	if len(h.reqs) == 0 {
		return nil
	}
	q := h.reqs[0]
	h.reqs = h.reqs[1:]
	ans := fwdAnswers[a%len(fwdAnswers)]
	res := vm.HTTPResponse{Status: ans.status, Body: []byte("the server said: bug_webhook https://x.example/secret")}
	if ans.retry != "" {
		res.Headers = map[string]string{"retry-after": ans.retry}
	}
	var err error
	if ans.err != "" {
		err = errors.New(ans.err)
	}
	if err2 := q.done(res, err); err2 != nil {
		return err2
	}
	if err2 := h.pump(); err2 != nil {
		return err2
	}
	id := l.inflight
	l.inflight = 0
	r := l.reps[id]
	if r == nil {
		return fmt.Errorf("an answer with nothing in flight")
	}
	t := l.now()
	switch {
	case r.purged:
		fwdHit("late-reply-purged") // ignored: nothing changes
	case ans.kind == "sent":
		fwdHit("sent")
		r.state, r.sentOK, l.streak = "sent", r.sentOK+1, 0
	default:
		switch {
		case ans.err != "":
			if ans.kind == "retry" {
				fwdHit("retry-error")
			}
		case ans.status == 429:
			fwdHit("retry-429")
		case ans.status >= 500:
			fwdHit("retry-5xx")
		}
		if ans.kind == "fatal" {
			fwdHit("fatal")
		}
		retry := 0
		if ans.status == 429 || ans.status >= 500 {
			retry, _ = strconv.Atoi(ans.retry) // "abc" is no number: ignored
		}
		l.failure(r, ans.kind, retry, t)
	}
	l.e.drain()
	return l.after()
}

// ----- other commands

func (l *ForwardLaw) file(who, kind string, text int) error {
	ch := bugCharOf(who)
	return l.say(ch, "/"+kind+" "+fwdTexts[text%len(fwdTexts)]+" "+strconv.Itoa(l.autoSeq))
}

func (l *ForwardLaw) fileFresh(kind string) (int, error) {
	l.autoSeq++
	before := len(l.reps)
	err := l.say(bugCharOf("wendy"), fmt.Sprintf("/%s fresh %d", kind, l.autoSeq))
	if err != nil {
		return 0, err
	}
	if len(l.reps) != before+1 {
		return 0, fmt.Errorf("a report was not filed")
	}
	ids := l.ids()
	return ids[len(ids)-1], nil
}

func (l *ForwardLaw) ids() []int {
	ids := []int{}
	for id := range l.reps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (l *ForwardLaw) pick(n int) int {
	ids := l.ids()
	if len(ids) == 0 {
		return 1
	}
	return ids[n%len(ids)]
}

func (l *ForwardLaw) closeRep(id int) error {
	if r := l.reps[id]; r != nil && !r.closed && !r.purged {
		r.closed = true
	}
	return l.say(bugCharOf("wanda"), fmt.Sprintf("/bugs close %d done", id))
}

func (l *ForwardLaw) purge(id int) error {
	if r := l.reps[id]; r != nil && !r.purged {
		r.purged = true
	}
	return l.say(bugCharOf("adam"), fmt.Sprintf("/bugs purge %d", id))
}

func (l *ForwardLaw) retryCmd(all bool, id int) error {
	n := 0
	requeue := func(r *fwdRep) {
		r.state, r.tries, r.due = "pending", 0, l.now()
		n++
	}
	if all {
		for _, i := range l.ids() {
			if r := l.reps[i]; r.eligible && r.state == "failed" && !r.closed && !r.purged {
				requeue(r)
			}
		}
	} else if r := l.reps[id]; r != nil && r.eligible && r.state == "failed" && !r.purged {
		requeue(r)
	}
	if n > 0 {
		l.off, l.rest, l.streak = false, 0, 0
		fwdHit("retry-cmd")
	}
	line := fmt.Sprintf("/bugs forward retry %d", id)
	if all {
		line = "/bugs forward retry all"
	}
	return l.say(bugCharOf("adam"), line)
}

// settle: the service now answers 200 to everything, and time passes. Every report that is to
// be forwarded must end sent or failed.
func (l *ForwardLaw) settle() error {
	if l.literal {
		return nil
	}
	if l.e.h.mode != "ok" || l.off {
		if err := l.restart("ok"); err != nil {
			return err
		}
	}
	for range 80 {
		if err := l.answer(0); err != nil {
			return err
		}
		pending := 0
		for _, r := range l.reps {
			if r.eligible && !r.purged && r.state == "pending" {
				pending++
			}
		}
		if pending == 0 && len(l.e.h.reqs) == 0 {
			fwdHit("settled")
			return l.checkTerminal()
		}
		if err := l.advance(3700); err != nil {
			return err
		}
	}
	return fmt.Errorf("the queue never emptied: %v", l.states())
}

func (l *ForwardLaw) states() map[int]string {
	out := map[int]string{}
	for id, r := range l.reps {
		if r.eligible && !r.purged {
			out[id] = fmt.Sprintf("%s/%d", r.state, r.tries)
		}
	}
	return out
}

func (l *ForwardLaw) checkTerminal() error {
	for id, r := range l.reps {
		if r.eligible && !r.purged && r.state == "pending" {
			return fmt.Errorf("report %d is still pending after settling", id)
		}
	}
	if v, ok := l.e.docs["bug/meta"]; ok {
		var m map[string]any
		_ = json.Unmarshal([]byte(v), &m)
		if q := bugIDs(m["fwd"]); len(q) != 0 {
			return fmt.Errorf("meta.fwd still holds %v after settling", q)
		}
	}
	return nil
}

// ----- fixed scripts

func (l *ForwardLaw) script(steps ...func() error) error {
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	return nil
}

// scriptAnswers: one fresh report per answer the service can give; each is answered, and time
// passes through each backoff (retry-after included).
func (l *ForwardLaw) scriptAnswers() error {
	if l.literal {
		return nil
	}
	for i := range fwdTexts { // every kind of text a player may send, wizards have no rate limit
		l.autoSeq++
		if err := l.file("wendy", "bug", i); err != nil {
			return err
		}
	}
	for a := range fwdAnswers {
		if _, err := l.fileFresh("bug"); err != nil {
			return err
		}
		if err := l.waitForRequest(); err != nil {
			return err
		}
		if err := l.answer(a); err != nil {
			return err
		}
		if err := l.advance(100); err != nil {
			return err
		}
	}
	return l.settle()
}

func (l *ForwardLaw) waitForRequest() error {
	for i := 0; i < 400 && len(l.e.h.reqs) == 0; i++ {
		if err := l.advance(20); err != nil {
			return err
		}
	}
	return nil
}

// scriptStreak: the service fails every request; after 20 failures in a row the pump rests an hour.
func (l *ForwardLaw) scriptStreak() error {
	if l.literal {
		return nil
	}
	for range 5 {
		if _, err := l.fileFresh("bug"); err != nil {
			return err
		}
	}
	for i := 0; i < 300 && l.rest == 0; i++ {
		if err := l.advance(31); err != nil {
			return err
		}
		if err := l.answer(8); err != nil {
			return err
		}
	}
	return l.script(func() error { return l.advance(1900) }, func() error { return l.advance(1900) }, l.settle)
}

func (l *ForwardLaw) scriptBusy() error {
	if l.literal {
		return nil
	}
	l.setMode("busy")
	id, err := l.fileFresh("bug")
	if err != nil {
		return err
	}
	for i := 0; i < 60 && l.reps[id].state == "pending"; i++ {
		if err := l.advance(61); err != nil {
			return err
		}
	}
	l.setMode("ok")
	return l.script(
		func() error { return l.retryCmd(false, id) }, // failed after its tries: an admin puts it back
		l.waitForRequest,
		func() error { return l.answer(0) },
		l.settle,
	)
}

func (l *ForwardLaw) scriptOff() error {
	if l.literal {
		return nil
	}
	l.setMode("off")
	return l.script(
		func() error { _, err := l.fileFresh("bug"); return err },
		func() error { return l.advance(30) },
		func() error { _, err := l.fileFresh("typo"); return err },
		func() error { _, err := l.fileFresh("bug"); return err },
		func() error { return l.advance(3700) }, // nothing more is tried
		func() error { return l.restart("ok") },
		l.settle,
	)
}

func (l *ForwardLaw) scriptRestartInflight() error {
	if l.literal {
		return nil
	}
	return l.script(
		func() error { _, err := l.fileFresh("bug"); return err },
		l.waitForRequest,
		func() error { return l.restart("ok") }, // the request is lost with the process
		l.waitForRequest,
		func() error { return l.answer(0) },
		l.settle,
	)
}

func (l *ForwardLaw) scriptPurgeInflight() error {
	if l.literal {
		return nil
	}
	id, err := l.fileFresh("bug")
	if err != nil {
		return err
	}
	return l.script(
		l.waitForRequest,
		func() error { return l.purge(id) },
		func() error { return l.answer(0) }, // a late reply for a purged report
		func() error { return l.advance(100) },
		l.settle,
	)
}

func (l *ForwardLaw) scriptClosed() error {
	if l.literal {
		return nil
	}
	id, err := l.fileFresh("bug")
	if err != nil {
		return err
	}
	return l.script(
		func() error { return l.closeRep(id) },
		l.waitForRequest,
		func() error { return l.answer(8) },
		func() error { return l.advance(100) },
		l.settle,
	)
}

// scriptStorm: many different errors at once, and one error again and again.
func (l *ForwardLaw) scriptStorm() error {
	wendy := bugCharOf("wendy")
	if err := l.player(wendy); err != nil {
		return err
	}
	for range 10 {
		if err := l.libError(0, "std/same.lua:2: again 5"); err != nil {
			return err
		}
	}
	for i := range 12 {
		l.storm++
		if err := l.libError(wendy.conn, fmt.Sprintf("std/storm%d.lua:1: storm %d", l.storm, i)); err != nil {
			return err
		}
	}
	if !l.literal { // a report filed right after the storm carries at most errors_per_report of wendy's errors
		if _, err := l.fileFresh("bug"); err != nil {
			return err
		}
	}
	fwdHit("dedup")
	n := 0
	for _, r := range l.reps {
		if r.auto && r.created >= l.now()-fwdAutoWin {
			n++
		}
	}
	if n <= fwdAutoRate {
		fwdHit("storm-capped")
	}
	for _, e := range fwdErrors { // each in a window of its own, with the secrets of every kind
		if err := l.advance(601); err != nil {
			return err
		}
		before := l.ids()
		if err := l.libError(0, e.msg); err != nil {
			return err
		}
		for _, id := range l.ids()[len(before):] {
			if err := l.closeRep(id); err != nil {
				return err
			}
		}
	}
	return l.script(
		func() error { return l.advance(601) },
		func() error { return l.libError(0, "std/after.lua:3: later") },
		func() error { return l.advance(4000) }, // far past auto_reopen_after: the open report still takes the repeat
		func() error { return l.libError(0, "std/same.lua:2: again 5") },
		l.settle,
	)
}

// scriptRetryOff: "not configured" stops everything, and an admin retry of a failed report starts it again.
func (l *ForwardLaw) scriptRetryOff() error {
	if l.literal {
		return nil
	}
	id, err := l.fileFresh("bug")
	if err != nil {
		return err
	}
	return l.script(
		l.waitForRequest,
		func() error { return l.answer(13) }, // 403: failed at once
		func() error { l.setMode("off"); _, err := l.fileFresh("bug"); return err },
		func() error { return l.advance(30) }, // the attempt: not configured
		func() error { return l.retryCmd(false, id) },
		func() error { l.setMode("ok"); return nil },
		l.waitForRequest,
		func() error { return l.answer(0) },
		l.settle,
	)
}

// ----- actions

func (l *ForwardLaw) Actions() []lexlegis.ActionDef {
	fixed := func(name string, f func() error) lexlegis.ActionDef {
		return lexlegis.Action(name, lexlegis.Inputs{}, f)
	}
	who := lexlegis.In("who", gen.Choice([]string{"alice", "bobby", "wendy", "alicia", "wendy"}))
	return []lexlegis.ActionDef{
		lexlegis.Action("file", lexlegis.Inputs{who, lexlegis.In("kind", gen.Choice([]string{"bug", "bug", "typo", "idea"})), lexlegis.In("text", gen.Int(0, 20))},
			func(w, k string, t int) error { l.autoSeq++; return l.file(w, k, t) }),
		lexlegis.Action("error", lexlegis.Inputs{lexlegis.In("msg", gen.Int(0, len(fwdErrors)-1)), lexlegis.In("who", gen.Choice([]string{"alice", "wendy", "bobby"}))},
			func(m int, w string) error {
				conn := vm.ConnID(0)
				if c := bugCharOf(w); fwdErrors[m].conn && l.e.online[c.name] {
					conn = c.conn
				}
				return l.libError(conn, fwdErrors[m].msg)
			}),
		lexlegis.Action("answer", lexlegis.Inputs{lexlegis.In("a", gen.Int(0, len(fwdAnswers)-1))}, l.answer),
		lexlegis.Action("wait", lexlegis.Inputs{lexlegis.In("secs", gen.Choice([]int{1, 10, 15, 30, 61, 200, 700, 3700}))}, l.advance),
		lexlegis.Action("mode", lexlegis.Inputs{lexlegis.In("busy", gen.Bool())}, func(b bool) error {
			if b {
				l.setMode("busy")
			} else {
				l.setMode("ok")
			}
			return nil
		}),
		lexlegis.Action("restart", lexlegis.Inputs{lexlegis.In("off", gen.Bool())}, func(off bool) error {
			if off {
				return l.restart("off")
			}
			return l.restart("ok")
		}),
		lexlegis.Action("retry", lexlegis.Inputs{lexlegis.In("all", gen.Bool()), lexlegis.In("n", gen.Int(0, 30))},
			func(all bool, n int) error { return l.retryCmd(all, l.pick(n)) }),
		lexlegis.Action("close", lexlegis.Inputs{lexlegis.In("n", gen.Int(0, 30))}, func(n int) error { return l.closeRep(l.pick(n)) }),
		lexlegis.Action("purge", lexlegis.Inputs{lexlegis.In("n", gen.Int(0, 30))}, func(n int) error { return l.purge(l.pick(n)) }),
		lexlegis.Action("show", lexlegis.Inputs{lexlegis.In("n", gen.Int(0, 30))}, func(n int) error {
			return l.say(bugCharOf("wanda"), fmt.Sprintf("/bugs show %d", l.pick(n)))
		}),
		lexlegis.Action("status", lexlegis.Inputs{}, func() error { return l.say(bugCharOf("adam"), "/bugs forward") }),
		fixed("settle", l.settle),
		fixed("script_answers", l.scriptAnswers),
		fixed("script_streak", l.scriptStreak),
		fixed("script_busy", l.scriptBusy),
		fixed("script_off", l.scriptOff),
		fixed("script_restart_inflight", l.scriptRestartInflight),
		fixed("script_purge_inflight", l.scriptPurgeInflight),
		fixed("script_closed", l.scriptClosed),
		fixed("script_storm", l.scriptStorm),
		fixed("script_retry_off", l.scriptRetryOff),
	}
}

// ----- the rules checked after every action

func (l *ForwardLaw) Check(c *lexlegis.C) { l.verify(c) }

func (l *ForwardLaw) verify(c verifier) {
	c.Verify(l.bad == nil, "%v", l.bad)
	if l.literal {
		fwdHit("literal")
	}
	if l.names {
		fwdHit("names")
	}
	autoTimes := map[int][]int64{}
	openAuto := map[string]int{}
	var queue []int
	for k, v := range l.e.docs {
		for _, p := range fwdSecrets {
			c.Verify(!strings.Contains(v, p), "%s holds %q", k, p)
		}
		c.Verify(!strings.Contains(v, "://"), "%s holds an address: %s", k, v)
		if k == "bug/meta" {
			var m map[string]any
			_ = json.Unmarshal([]byte(v), &m)
			queue = bugIDs(m["fwd"])
		}
		if !strings.HasPrefix(k, "bug/r/") {
			continue
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(v), &d)
		id := int(d["id"].(float64))
		r := l.reps[id]
		c.Verify(r != nil, "report %d is not registered", id)
		if r == nil {
			continue
		}
		if d["purged"] == true {
			c.Verify(r.purged, "report %d is purged in the database only", id)
			continue
		}
		c.Verify(len(v) < 8000, "report %d is %d bytes", id, len(v))
		errs, _ := d["errors"].([]any)
		c.Verify(len(errs) <= fwdErrPer, "report %d holds %d errors", id, len(errs))
		for _, e := range errs {
			if msg, ok := e.(map[string]any)["message"].(string); ok {
				c.Verify(len(msg) <= fwdErrMsgMax, "error message of %d bytes", len(msg))
			}
		}
		if d["auto"] == true {
			autoTimes[r.epoch] = append(autoTimes[r.epoch], r.created)
			if d["status"] != "closed" && len(errs) > 0 {
				fp, _ := errs[0].(map[string]any)["fp"].(string)
				openAuto[fp]++
			}
		}
		fw, _ := d["forward"].(map[string]any)
		if r.eligible {
			c.Verify(fw["state"] == r.state && fw["tries"] == float64(r.tries), "report %d is %v, model %s/%d", id, fw, r.state, r.tries)
			c.Verify(r.tries <= fwdTries, "report %d tried %d times", id, r.tries)
			c.Verify(r.sentOK <= 1, "report %d was sent twice", id)
		}
		if d["status"] == "closed" {
			c.Verify(r.closed, "report %d closed in the database only", id)
		}
	}
	// A storm cannot exceed the global caps.
	for _, times := range autoTimes {
		slices.Sort(times)
		for i := 0; i+fwdAutoRate < len(times); i++ {
			c.Verify(times[i+fwdAutoRate]-times[i] >= fwdAutoWin, "more than %d automatic reports in %ds: %v", fwdAutoRate, fwdAutoWin, times)
		}
	}
	open := 0
	for fp, n := range openAuto {
		c.Verify(n == 1, "%d open automatic reports for one error %s", n, fp)
		open += n
	}
	c.Verify(open <= fwdAutoOpen, "%d open automatic reports (cap %d)", open, fwdAutoOpen)
	if !l.literal {
		var pending []int
		for id, r := range l.reps {
			if r.eligible && !r.purged && r.state == "pending" {
				pending = append(pending, id)
			}
		}
		slices.Sort(pending)
		slices.Sort(queue)
		c.Verify(fmt.Sprint(pending) == fmt.Sprint(queue) || (len(pending) == 0 && len(queue) == 0), "queue %v, model %v", queue, pending)
	}
	c.Verify(len(l.e.h.reqs) <= 1, "%d requests in flight", len(l.e.h.reqs))
}

func (*ForwardLaw) Runs() int       { return 25 }
func (*ForwardLaw) MaxActions() int { return 14 }

func TestForwardLaw(t *testing.T) {
	dirs := map[string]string{}
	for _, v := range fwdVariants {
		kind := strings.TrimSuffix(v, "-names")
		if v == "literal" {
			kind = "discord"
		}
		dirs[v] = bugLibDir(t, fwdCfg(kind, strings.HasSuffix(v, "-names"), v == "literal"))
	}
	reach(t, func() { lexlegis.Run(t, func() *ForwardLaw { return &ForwardLaw{dirs: dirs} }) }, func() bool {
		for _, n := range fwdSeen.m {
			if n.Load() == 0 {
				return false
			}
		}
		return true
	})
	for k, n := range fwdSeen.m {
		t.Logf("%s: %d", k, n.Load())
		if n.Load() == 0 {
			t.Errorf("the law never exercised %s, so it checks nothing about it", k)
		}
	}
}
