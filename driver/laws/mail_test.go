package laws_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// MailLaw: lib/lode/daemons/mail.lua in the real runtime, with a fake HTTP provider that answers whatever the
// law chooses, against a model of the contract (doc/contracts/mail.md): which sends are accepted, one
// request in flight, no attempt before its backoff, what each answer does, the tries cap, and what a
// request may hold. The model's queue, sent and dropped counts must equal the service's after every action.

const (
	mailTries   = 4
	mailBackoff = 30
	mailWindow  = 600
	mailPerRcpt = 2
	mailQueue   = 5
	mailSubjMax = 40
	mailBodyMax = 60
)

const mailLawCfg = `kind = "resend", from = "noreply@example.org", url_secret = "mailhook", auth_secret = "mailtok",
  tries = 4, backoff = 30, gap = 5, queue_max = 5, per_recipient = 2, rate_window = 600, recipients_max = 1000,
  subject_max = 40, body_max = 60,`

const mailLawMaster = `local M = {}
function M:create() end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
function M:input(id, line)
  if line == "status" then
    local s = load_object("lode/daemons/mail").status()
    return send(id, s.queued .. "/" .. s.sent .. "/" .. s.dropped .. ";")
  end
  local to, s, b = line:match("^(.-)|(.-)|(.*)$")
  local function raw(x) return (x:gsub("\\n", "\n"):gsub("\\r", "\r"):gsub("\\0", "\0")) end
  local ok, why = load_object("lode/daemons/mail").send(raw(to), raw(s), raw(b))
  send(id, tostring(ok) .. "/" .. tostring(why) .. ";")
end
return M`

type mailAddr struct {
	raw   string
	valid bool
}

var mailAddrs = []mailAddr{
	{"bob@example.com", true}, {"Bob@Example.com", true}, {"carol@example.org", true}, {"dave+x@sub.example.co", true},
	{"o'neil@example.com", true}, {"bad", false}, {"a@b", false}, {"x@y@z.com", false}, {"a b@example.com", false},
	{"bob@example.com\r\nBcc: eve@example.com", false}, {"<bob@example.com>", false}, {"bob@example.com,eve@example.com", false},
	{"\u00e9@example.com", false}, {".a@example.com", false}, {"a\x00@example.com", false}, {"a@127.0.0.1", false},
}

// A text field: what the contract says of it (reason "" is accepted) and the text the provider receives.
type mailText struct{ raw, reason, want string }

var mailSubjects = []mailText{
	{"Hello", "", "Hello"}, {"Hi\r\nBcc: x@y.co", "", "Hi Bcc: x@y.co"}, {"  spaced   out  ", "", "spaced out"},
	{"", "subject", ""}, {"\r\n \t", "subject", ""}, {strings.Repeat("s", mailSubjMax+1), "subject", ""},
	{"caf\u00e9", "", "caf\u00e9"}, {"bad \xff", "utf8", ""}, {"tab\there", "", "tab here"}, {"ctl\x01\x7fx", "", "ctlx"},
	{"\u202e rtl", "", "rtl"}, {strings.Repeat("s", mailSubjMax), "", strings.Repeat("s", mailSubjMax)},
}

var mailBodies = []mailText{
	{"hello", "", "hello"}, {"l1\r\nl2\rl3\nl4", "", "l1\nl2\nl3\nl4"}, {"ctl\x01\x00x", "", "ctlx"}, {"", "body", ""},
	{strings.Repeat("b", 200), "body", ""}, {"bad \xc0\x80", "utf8", ""}, {"caf\u00e9 \u2603", "", "caf\u00e9 \u2603"},
	{"a\u2028b", "", "a\nb"}, {"only\x01", "", "only"}, {"\x01\x02", "body", ""},
}

type mailMsg struct {
	token         int
	to            string
	subject, text string
	tries         int
	nextAt        int64
	inflight      bool
}

type mailEvent struct {
	t      int64
	req    vm.HTTPRequest
	result string
}

type mailHost struct {
	*accHost
	mode     string // "ok": a request waits for its answer; "busy": refused at once
	events   []mailEvent
	pending  []func(vm.HTTPResponse, error) error
	pendingR []vm.HTTPRequest
}

func (h *mailHost) HTTPRequest(r vm.HTTPRequest, done func(vm.HTTPResponse, error) error) error {
	h.events = append(h.events, mailEvent{h.now.Unix(), r, h.mode})
	if h.mode == "busy" {
		return errors.New("busy")
	}
	h.pending, h.pendingR = append(h.pending, done), append(h.pendingR, r)
	return nil
}

type MailLaw struct {
	dir  string
	h    *mailHost
	rt   *luart.Runtime
	docs map[string]string

	msgs    map[int]*mailMsg // by token, every message still queued
	hits    map[string][]int64
	counter int
	inflt   *mailMsg
	sent    int
	dropped int
	bad     error
}

var mailSeen = map[string]*atomic.Int64{}

func init() {
	for _, k := range []string{"accepted", "address", "utf8", "subject", "body", "full", "rate", "sent", "retry", "retry-after",
		"fatal", "dropped-by-tries", "busy"} {
		mailSeen[k] = &atomic.Int64{}
	}
}

func mailHit(k string) { mailSeen[k].Add(1) }

func (l *MailLaw) fail(format string, a ...any) {
	if l.bad == nil {
		l.bad = fmt.Errorf(format, a...)
	}
}

func (l *MailLaw) now() int64 { return l.h.now.Unix() }

func (l *MailLaw) Given() error {
	l.docs = map[string]string{}
	l.msgs, l.hits, l.counter, l.inflt, l.sent, l.dropped, l.bad = map[int]*mailMsg{}, map[string][]int64{}, 0, nil, 0, 0, nil
	h := &mailHost{accHost: &accHost{
		now: time.Unix(1_700_000_000, 0), docs: l.docs, buf: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]func(string) error{}, prompts: map[vm.ConnID]string{},
		open: map[vm.ConnID]bool{}, used: map[vm.ConnID]bool{}, disc: map[vm.ConnID]int{},
	}, mode: "ok"}
	rt, err := luart.New(luart.Config{LibDir: l.dir, Timeout: 5 * time.Second, Now: func() time.Time { return h.now }}, h)
	if err != nil {
		return err
	}
	h.rt, l.h, l.rt = rt, h, rt
	return nil
}

func (l *MailLaw) AfterRun() error { _ = l.rt.Close(); return nil }

func mailEscape(s string) string {
	return strings.NewReplacer("\r", `\r`, "\n", `\n`, "\x00", `\0`).Replace(s)
}

func (l *MailLaw) ask(line string) (string, error) {
	if err := l.rt.Input(1, line); err != nil {
		return "", err
	}
	if err := l.h.pump(); err != nil {
		return "", err
	}
	return strings.TrimSuffix(l.h.take(1), ";"), nil
}

func (l *MailLaw) send(a, s, b int) error {
	// the odd half of the range is the five good addresses, so most sends can be accepted
	addr, subj, body := mailAddrs[a%len(mailAddrs)], mailSubjects[s], mailBodies[b]
	if a >= len(mailAddrs) {
		addr = mailAddrs[a%5]
	}
	now := l.now()
	key := strings.ToLower(addr.raw)
	want := "true/nil"
	switch {
	case !addr.valid:
		want = "nil/address"
	case subj.reason == "utf8" || body.reason == "utf8":
		want = "nil/utf8"
	case subj.reason != "":
		want = "nil/subject"
	case body.reason != "":
		want = "nil/body"
	case len(l.msgs) >= mailQueue:
		want = "nil/full"
	default:
		recent := l.hits[key][:0:0]
		for _, t := range l.hits[key] {
			if t > now-mailWindow {
				recent = append(recent, t)
			}
		}
		l.hits[key] = recent
		if len(recent) >= mailPerRcpt {
			want = "nil/rate"
		}
	}
	rawBody := body.raw
	var m *mailMsg
	if subj.reason == "" && body.reason == "" {
		l.counter++
		rawBody = fmt.Sprintf("m%d %s", l.counter, body.raw)
		m = &mailMsg{token: l.counter, to: addr.raw, subject: subj.want, text: fmt.Sprintf("m%d %s", l.counter, body.want), nextAt: now}
	}
	got, err := l.ask(mailEscape(addr.raw) + "|" + mailEscape(subj.raw) + "|" + mailEscape(rawBody))
	if err != nil {
		return err
	}
	if got != want {
		l.fail("send %q %q %q: got %s, want %s", addr.raw, subj.raw, body.raw, got, want)
	}
	reason := strings.TrimPrefix(want, "nil/")
	if want == "true/nil" {
		reason = "accepted"
		l.hits[key] = append(l.hits[key], now)
		l.msgs[m.token] = m
	}
	mailHit(reason)
	return l.after()
}

func (l *MailLaw) answer(a int) error {
	if l.inflt == nil {
		return nil
	}
	ans := fwdAnswers[a]
	var err error
	if ans.err != "" {
		err = errors.New(ans.err)
	}
	hdr := map[string]string{}
	if ans.retry != "" {
		hdr["retry-after"] = ans.retry
	}
	done := l.h.pending[0]
	l.h.pending, l.h.pendingR = l.h.pending[1:], l.h.pendingR[1:]
	m := l.inflt
	l.inflt = nil
	if e := done(vm.HTTPResponse{Status: ans.status, Headers: hdr, Body: []byte("the server said: mailtok mailhook")}, err); e != nil {
		return e
	}
	if e := l.h.pump(); e != nil {
		return e
	}
	retry := 0
	if ans.status == 429 || ans.status >= 500 {
		retry, _ = strconv.Atoi(ans.retry) // an unreadable value is no value
	}
	l.outcome(m, ans.kind, retry)
	return l.after()
}

// outcome is the contract's table for one answer (or one refused attempt).
func (l *MailLaw) outcome(m *mailMsg, kind string, retry int) {
	m.inflight = false
	if kind == "sent" {
		delete(l.msgs, m.token)
		l.sent++
		mailHit("sent")
		return
	}
	m.tries++
	if kind == "fatal" {
		delete(l.msgs, m.token)
		l.dropped++
		mailHit("fatal")
		return
	}
	mailHit("retry")
	if m.tries >= mailTries {
		delete(l.msgs, m.token)
		l.dropped++
		mailHit("dropped-by-tries")
		return
	}
	wait := min(3600, mailBackoff<<(m.tries-1))
	if retry > wait {
		mailHit("retry-after")
	}
	m.nextAt = l.now() + int64(max(wait, min(retry, 3600)))
}

func (l *MailLaw) advance(secs int) error {
	if err := l.h.advance(time.Duration(secs) * time.Second); err != nil {
		return err
	}
	return l.after()
}

// after reads every attempt the lib made since the last action.
func (l *MailLaw) after() error {
	for _, ev := range l.h.events {
		l.event(ev)
	}
	l.h.events = nil
	return l.bad
}

func (l *MailLaw) event(ev mailEvent) {
	r := ev.req
	if r.URL != "" || r.URLSecret != "mailhook" || r.Method != http.MethodPost {
		l.fail("request target: %+v", r)
	}
	for _, h := range r.Headers {
		switch {
		case h.Name == "Authorization" && h.Secret == "mailtok" && h.Value == "" && h.Prefix == "Bearer ":
		case h.Name == "Content-Type" && h.Value == "application/json":
		default:
			l.fail("unexpected header %+v", h)
		}
	}
	var body struct {
		From, Subject, Text string
		To                  []string
	}
	if err := json.Unmarshal(r.Body, &body); err != nil {
		l.fail("body is not JSON: %v", err)
		return
	}
	if strings.Contains(string(r.Body), "mailtok") || strings.Contains(string(r.Body), "mailhook") {
		l.fail("a secret name is in the body")
	}
	tok := 0
	if _, err := fmt.Sscanf(body.Text, "m%d ", &tok); err != nil || l.msgs[tok] == nil {
		l.fail("request for no queued message: %q", body.Text)
		return
	}
	m := l.msgs[tok]
	if body.From != "noreply@example.org" || len(body.To) != 1 || body.To[0] != m.to || body.Subject != m.subject || body.Text != m.text {
		l.fail("payload %+v differs from message %+v", body, m)
	}
	for _, c := range body.Subject {
		if c < 0x20 || c == 0x7f {
			l.fail("control character in the subject: %q", body.Subject)
		}
	}
	for _, c := range body.Text {
		if (c < 0x20 && c != '\n') || c == 0x7f {
			l.fail("control character in the text: %q", body.Text)
		}
	}
	if len(body.Subject) > mailSubjMax || len(body.Text) > mailBodyMax+8 {
		l.fail("over a length cap: %d, %d", len(body.Subject), len(body.Text))
	}
	if ev.t < m.nextAt {
		l.fail("message %d sent at %d, before its time %d", tok, ev.t, m.nextAt)
	}
	if l.inflt != nil {
		l.fail("a second request while message %d is unanswered", l.inflt.token)
	}
	if ev.result == "busy" {
		mailHit("busy")
		l.outcomeAt(m, ev.t)
		return
	}
	m.inflight = true
	l.inflt = m
}

// outcomeAt is a refused attempt: a retry, timed from the attempt.
func (l *MailLaw) outcomeAt(m *mailMsg, t int64) {
	m.tries++
	if m.tries >= mailTries {
		delete(l.msgs, m.token)
		l.dropped++
		mailHit("dropped-by-tries")
		return
	}
	m.nextAt = t + int64(min(3600, mailBackoff<<(m.tries-1)))
}

// scriptRate: one recipient past its allowance, then the window passes.
func (l *MailLaw) scriptRate() error {
	for range mailPerRcpt + 1 {
		if err := l.send(2, 0, 0); err != nil {
			return err
		}
	}
	if err := l.advance(mailWindow + 1); err != nil {
		return err
	}
	return l.send(2, 0, 0)
}

// scriptFull: more recipients than the queue holds, with the provider silent.
func (l *MailLaw) scriptFull() error {
	for i := range mailQueue + 2 {
		if err := l.send(i%5, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

// scriptRetryAfter: a 429 whose retry-after is longer than our own backoff.
func (l *MailLaw) scriptRetryAfter() error {
	if err := l.send(0, 0, 0); err != nil {
		return err
	}
	if err := l.advance(10); err != nil {
		return err
	}
	for i, a := range fwdAnswers {
		if a.status == 429 && a.retry == "120" {
			return l.answer(i)
		}
	}
	return errors.New("no 429 answer with retry-after 120")
}

// mailAnswer is the index of the provider answer with this status and error text.
func mailAnswer(status int, err string) int {
	for i, a := range fwdAnswers {
		if a.status == status && a.err == err && a.retry == "" {
			return i
		}
	}
	panic(fmt.Sprintf("no provider answer %d %q", status, err))
}

// scriptDropByTries: the provider fails every attempt with a retryable error until the tries cap drops the message.
func (l *MailLaw) scriptDropByTries() error {
	if err := l.send(0, 0, 0); err != nil {
		return err
	}
	for range mailTries {
		if err := l.advance(3700); err != nil {
			return err
		}
		if err := l.answer(mailAnswer(500, "")); err != nil {
			return err
		}
	}
	return nil
}

// scriptFatal: the provider refuses the message for good, so it is dropped at once.
func (l *MailLaw) scriptFatal() error {
	if err := l.send(0, 0, 0); err != nil {
		return err
	}
	if err := l.advance(10); err != nil {
		return err
	}
	return l.answer(mailAnswer(400, ""))
}

// settle: the provider works again; every accepted message is sent or dropped, none is lost.
func (l *MailLaw) settle() error {
	l.h.mode = "ok"
	for range 200 {
		if len(l.msgs) == 0 {
			return nil
		}
		if err := l.advance(3700); err != nil {
			return err
		}
		if l.inflt != nil {
			if err := l.answer(0); err != nil {
				return err
			}
		}
	}
	l.fail("the queue did not drain: %d left", len(l.msgs))
	return l.bad
}

func (l *MailLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("send", lexlegis.Inputs{
			lexlegis.In("a", gen.Int(0, 2*len(mailAddrs)-1)), lexlegis.In("s", gen.Int(0, len(mailSubjects)-1)), lexlegis.In("b", gen.Int(0, len(mailBodies)-1)),
		}, l.send),
		lexlegis.Action("answer", lexlegis.Inputs{lexlegis.In("a", gen.Int(0, len(fwdAnswers)-1))}, l.answer),
		lexlegis.Action("wait", lexlegis.Inputs{lexlegis.In("secs", gen.Choice([]int{1, 5, 10, 31, 61, 200, 601, 3700}))}, l.advance),
		lexlegis.Action("mode", lexlegis.Inputs{lexlegis.In("busy", gen.Bool())}, func(b bool) {
			l.h.mode = "ok"
			if b {
				l.h.mode = "busy"
			}
		}),
		lexlegis.Action("settle", lexlegis.Inputs{}, l.settle),
		lexlegis.Action("script_rate", lexlegis.Inputs{}, l.scriptRate),
		lexlegis.Action("script_full", lexlegis.Inputs{}, l.scriptFull),
		lexlegis.Action("script_retry_after", lexlegis.Inputs{}, l.scriptRetryAfter),
		lexlegis.Action("script_drop_by_tries", lexlegis.Inputs{}, l.scriptDropByTries),
		lexlegis.Action("script_fatal", lexlegis.Inputs{}, l.scriptFatal),
	}
}

func (l *MailLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == nil, "%v", l.bad)
	c.Verify(len(l.h.pending) <= 1, "%d requests in flight", len(l.h.pending))
	c.Verify(len(l.msgs) <= mailQueue, "%d queued, cap %d", len(l.msgs), mailQueue)
	got, err := l.ask("status")
	c.Verify(err == nil, "status: %v", err)
	c.Verify(got == fmt.Sprintf("%d/%d/%d", len(l.msgs), l.sent, l.dropped), "service says queued/sent/dropped %s, model %d/%d/%d", got, len(l.msgs), l.sent, l.dropped)
	for _, v := range l.docs {
		c.Verify(!strings.Contains(v, "mailtok"), "a secret name is stored")
	}
}

func (*MailLaw) Runs() int       { return 60 }
func (*MailLaw) MaxActions() int { return 20 }

func TestMailLaw(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"lode/daemons/mail.lua", "lode/util/json.lua", "lode/util/config.lua"} {
		data, err := os.ReadFile(filepath.Join("../../lib", f))
		if err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{f: string(data)} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, body := range map[string]string{"lode/defaults/mail.lua": "return {" + mailLawCfg + "}", "master.lua": mailLawMaster} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The random run reaches the rare outcomes only most of the time, and a test that can fail for want of luck is
	// worse than none. These scripts reach them every time, each checked by the model as the random run is.
	for name, script := range map[string]func(*MailLaw) error{
		"dropped-by-tries": (*MailLaw).scriptDropByTries, "fatal": (*MailLaw).scriptFatal,
	} {
		before := mailSeen[name].Load()
		l := &MailLaw{dir: dir}
		if err := l.Given(); err != nil {
			t.Fatal(err)
		}
		if err := script(l); err != nil {
			t.Fatalf("directed %s: %v", name, err)
		}
		if err := l.settle(); err != nil {
			t.Fatalf("directed %s: %v", name, err)
		}
		if l.bad != nil {
			t.Fatalf("directed %s: %v", name, l.bad)
		}
		if got, err := l.ask("status"); err != nil || got != fmt.Sprintf("%d/%d/%d", len(l.msgs), l.sent, l.dropped) {
			t.Fatalf("directed %s: service says %q (%v), model %d/%d/%d", name, got, err, len(l.msgs), l.sent, l.dropped)
		}
		_ = l.AfterRun()
		if mailSeen[name].Load() == before {
			t.Fatalf("the directed script for %s no longer reaches it", name)
		}
	}
	reach(t, func() { lexlegis.Run(t, func() *MailLaw { return &MailLaw{dir: dir} }) }, func() bool {
		for _, n := range mailSeen {
			if n.Load() == 0 {
				return false
			}
		}
		return true
	})
	for k, n := range mailSeen {
		t.Logf("%s: %d", k, n.Load())
		if n.Load() == 0 {
			t.Errorf("the law never exercised %s, so it checks nothing about it", k)
		}
	}
}
