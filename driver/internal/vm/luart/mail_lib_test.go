package luart

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Tests for lib/lode/daemons/mail.lua. The host is the bug-forward fake: it records every
// http_request and answers when the test says so.

const mailMaster = `local M = {}
function M:create() end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
-- "to|subject|body": \n in the text is a newline, \r a carriage return
function M:input(id, line)
  if line == "status" then
    local s = load_object("lode/daemons/mail").status()
    return send(id, s.queued .. "/" .. s.sent .. "/" .. s.dropped .. ";")
  end
  local to, s, b = line:match("^(.-)|(.-)|(.*)$")
  local function raw(x) return (x:gsub("\\n", "\n"):gsub("\\r", "\r"):gsub("\\0", "\0")) end
  to, s, b = raw(to), raw(s), raw(b)
  local ok, why = load_object("lode/daemons/mail").send(to, s, b)
  send(id, tostring(ok) .. "/" .. tostring(why) .. ";")
end
return M`

// newMail starts a lib that holds only the mail service, with lode/defaults/mail.lua = return {cfg}.
func newMail(t *testing.T, cfg string) *fwdWorld { return newMailHost(t, cfg, true) }

// newMailHost is newMail; withHTTP false gives a host that has no outbound HTTP.
func newMailHost(t *testing.T, cfg string, withHTTP bool) *fwdWorld {
	t.Helper()
	w := &world{
		t: t, now: fixedNow, docs: map[string]string{}, sent: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]*secretWait{}, prompts: map[vm.ConnID][]string{},
		kicked: map[vm.ConnID][]string{}, open: map[vm.ConnID]bool{}, dir: t.TempDir(),
	}
	for _, f := range []string{"lode/daemons/mail.lua", "lode/util/json.lua", "lode/util/config.lua"} {
		data, err := os.ReadFile("../../../../lib/" + f)
		if err != nil {
			t.Fatal(err)
		}
		write(t, w.dir, f, string(data))
	}
	write(t, w.dir, "lode/defaults/mail.lua", "return {"+cfg+"}")
	write(t, w.dir, "master.lua", mailMaster)
	f := &fwdWorld{world: w}
	var host vm.Host = f
	if !withHTTP {
		host = w
	}
	rt, err := New(Config{LibDir: w.dir, Timeout: 5 * time.Second, Now: func() time.Time { return w.now }}, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	w.rt = rt
	return f
}

// send calls Mail.send and returns "ok/why", e.g. "true/nil" or "nil/address".
func (f *fwdWorld) mail(to, subject, body string) string {
	f.t.Helper()
	f.must(f.rt.Input(1, to+"|"+subject+"|"+body))
	f.pump()
	return strings.TrimSuffix(f.take(1), ";")
}

const mailJSON = `kind = "json", from = "noreply@example.org", per_recipient = 100, `

func (f *fwdWorld) mailBody(i int) map[string]any {
	f.t.Helper()
	var m map[string]any
	if err := json.Unmarshal(f.reqs[i].Body, &m); err != nil {
		f.t.Fatal(err)
	}
	return m
}

func TestMailOffByDefault(t *testing.T) {
	for _, cfg := range []string{
		``,
		`kind = "json",`, // no sender
		`kind = "json", from = "bad", `,
		`kind = "postmark", from = "a@example.org", auth_secret = "",`, // postmark needs its token
		`kind = "smtp", from = "a@example.org",`,
		`kind = "json", from = "a@example.org", url = "https://x.example/mail", url_secret = "",`, // a literal URL is not a secret
	} {
		f := newMail(t, cfg)
		if got := f.mail("bob@example.com", "hi", "there"); got != "nil/off" {
			t.Errorf("%q: %s", cfg, got)
		}
		f.advance(time.Minute)
		if len(f.reqs) != 0 {
			t.Errorf("%q: sent a request", cfg)
		}
	}
}

func TestMailAddressValidation(t *testing.T) {
	f := newMail(t, mailJSON)
	good := []string{"a@b.co", "first.last+tag@sub.example.com", "o'brien@example.org", "x_y-z@a-b.example", "A@EXAMPLE.COM"}
	bad := []string{
		"", "a", "a@b", "@b.co", "a@", "a@@b.co", "a b@example.com", "a@exa mple.com", "a,b@example.com",
		"a@example.com,b@example.com", "<a@example.com>", `"a"@example.com`, "a@example.com\r\nBcc: x@y.co",
		"a@example.com\n", ".a@example.com", "a.@example.com", "a..b@example.com", "a@-example.com", "a@example-.com",
		"a@example..com", "a@example.com.", "a@127.0.0.1", "a@[127.0.0.1]", "é@example.com", "a@exämple.com",
		"a\x00@example.com", strings.Repeat("a", 65) + "@example.com", "a@" + strings.Repeat("b", 64) + ".com",
		"a@" + strings.Repeat("b.", 130) + "com", "a(b)@example.com", "a;b@example.com", "a:b@example.com",
	}
	for _, a := range good {
		if got := f.mail(strings.ReplaceAll(a, "|", ""), "s", "b"); got != "true/nil" {
			t.Errorf("good %q: %s", a, got)
		}
	}
	for _, a := range bad {
		a = strings.NewReplacer("\r", `\r`, "\n", `\n`, "|", "").Replace(a)
		a = strings.ReplaceAll(a, "\x00", `\0`)
		if got := f.mail(a, "s", "b"); got != "nil/address" {
			t.Errorf("bad %q: %s", a, got)
		}
	}
}

func TestMailSubjectAndBody(t *testing.T) {
	f := newMail(t, mailJSON+`subject_max = 20, body_max = 30,`)
	to := "bob@example.com"
	// A header injection through the subject cannot make a second line.
	if got := f.mail(to, `Hi\r\nBcc: x@y.co`, "line one\\r\\nline two\\rthree\x01"); got != "true/nil" {
		t.Fatal(got)
	}
	f.advance(time.Second)
	m := f.mailBody(0)
	if m["subject"] != "Hi Bcc: x@y.co" {
		t.Errorf("subject %q", m["subject"])
	}
	if strings.ContainsAny(m["subject"].(string), "\r\n\x00") {
		t.Errorf("control bytes in the subject: %q", m["subject"])
	}
	if got := m["text"]; got != "line one\nline two\nthree" {
		t.Errorf("body %q", got)
	}
	cases := []struct{ s, b, want string }{
		{"", "x", "nil/subject"},
		{`\n \r`, "x", "nil/subject"},
		{strings.Repeat("s", 21), "x", "nil/subject"},
		{"s", "", "nil/body"},
		{"s", strings.Repeat("b", 31), "nil/body"},
		{"s", strings.Repeat("b", 10000), "nil/body"},
		{"s", "bad \xff utf8", "nil/utf8"},
		{"bad \xc0\x80", "x", "nil/utf8"},
		{strings.Repeat("s", 20), strings.Repeat("b", 30), "true/nil"},
		{"caf\u00e9", "\u2603 snow", "true/nil"},
	}
	for _, c := range cases {
		if got := f.mail(fmt.Sprintf("c%d_%d@example.com", len(c.b), len(c.s)), c.s, c.b); got != c.want {
			t.Errorf("subject %.30q body %.30q: %s, want %s", c.s, c.b, got, c.want)
		}
	}
}

func TestMailPresets(t *testing.T) {
	type req struct {
		cfg    string
		auth   string // header name that carries the secret
		prefix string
		check  func(m map[string]any) bool
	}
	for name, c := range map[string]req{
		"json": {`kind = "json", from = "noreply@example.org", auth_secret = "tok",`, "Authorization", "Bearer ",
			func(m map[string]any) bool {
				return m["from"] == "noreply@example.org" && m["to"] == "bob@example.com" && m["subject"] == "hi" && m["text"] == "there"
			}},
		"resend": {`kind = "resend", from = "noreply@example.org", auth_secret = "tok",`, "Authorization", "Bearer ",
			func(m map[string]any) bool {
				to, _ := m["to"].([]any)
				return m["from"] == "noreply@example.org" && len(to) == 1 && to[0] == "bob@example.com" && m["subject"] == "hi" && m["text"] == "there"
			}},
		"postmark": {`kind = "postmark", from = "noreply@example.org", auth_secret = "tok",`, "X-Postmark-Server-Token", "",
			func(m map[string]any) bool {
				return m["From"] == "noreply@example.org" && m["To"] == "bob@example.com" && m["Subject"] == "hi" && m["TextBody"] == "there" && m["MessageStream"] == "outbound"
			}},
	} {
		f := newMail(t, c.cfg+`url_secret = "mailhook",`)
		if got := f.mail("bob@example.com", "hi", "there"); got != "true/nil" {
			t.Fatalf("%s: %s", name, got)
		}
		f.advance(time.Second)
		if len(f.reqs) != 1 {
			t.Fatalf("%s: %d requests", name, len(f.reqs))
		}
		r := f.reqs[0]
		if r.URL != "" || r.URLSecret != "mailhook" || r.Method != http.MethodPost {
			t.Errorf("%s: %+v", name, r)
		}
		found := false
		for _, h := range r.Headers {
			if h.Name == c.auth {
				found = h.Secret == "tok" && h.Value == "" && h.Prefix == c.prefix
			} else if h.Secret != "" {
				t.Errorf("%s: unexpected secret header %+v", name, h)
			}
		}
		if !found {
			t.Errorf("%s: token header: %+v", name, r.Headers)
		}
		if !c.check(f.mailBody(0)) {
			t.Errorf("%s: body %s", name, r.Body)
		}
		if strings.Contains(string(r.Body), "tok") {
			t.Errorf("%s: secret name in the body", name)
		}
	}
	// The generic preset needs no token when none is named.
	f := newMail(t, `kind = "json", from = "noreply@example.org",`)
	f.mail("bob@example.com", "hi", "there")
	f.advance(time.Second)
	for _, h := range f.reqs[0].Headers {
		if h.Secret != "" || strings.EqualFold(h.Name, "Authorization") {
			t.Errorf("open json provider sent %+v", h)
		}
	}
}

func TestMailRetryBackoffAndGiveUp(t *testing.T) {
	f := newMail(t, mailJSON+`tries = 3, backoff = 30, gap = 5,`)
	f.mail("bob@example.com", "hi", "there")
	f.advance(time.Second)
	if len(f.reqs) != 1 {
		t.Fatalf("%d", len(f.reqs))
	}
	// One in flight: a second message waits while the first is unanswered.
	f.mail("carol@example.com", "hi", "there")
	f.advance(10 * time.Second)
	if len(f.reqs) != 1 {
		t.Fatalf("second sent while the first was in flight: %d", len(f.reqs))
	}
	f.reply(0, 503, nil, nil) // retry in 30 s
	f.advance(10 * time.Second)
	if len(f.reqs) != 2 || !strings.Contains(string(f.reqs[1].Body), "carol") {
		t.Fatalf("carol did not go next: %d", len(f.reqs))
	}
	f.reply(1, 200, nil, nil)
	f.advance(15 * time.Second)
	if len(f.reqs) != 2 {
		t.Fatalf("retried before the backoff: %d", len(f.reqs))
	}
	f.advance(10 * time.Second)
	if len(f.reqs) != 3 || !strings.Contains(string(f.reqs[2].Body), "bob") {
		t.Fatalf("bob not retried: %d", len(f.reqs))
	}
	f.reply(2, 429, map[string]string{"retry-after": "300"}, nil) // the server's wait beats ours
	f.advance(290 * time.Second)
	if len(f.reqs) != 3 {
		t.Fatalf("ignored retry-after: %d", len(f.reqs))
	}
	f.advance(20 * time.Second)
	if len(f.reqs) != 4 {
		t.Fatalf("not retried after retry-after: %d", len(f.reqs))
	}
	f.reply(3, 0, nil, errors.New("failed: timeout")) // third failure: dropped
	f.advance(24 * time.Hour)
	if len(f.reqs) != 4 {
		t.Errorf("sent after giving up: %d", len(f.reqs))
	}
	if st := f.mailStatus(); st != "0/1/1" {
		t.Errorf("queued/sent/dropped %s", st)
	}
}

func TestMailNewMessageNotHeldByLongRetryWait(t *testing.T) {
	f := newMail(t, mailJSON+`tries = 3, backoff = 600, gap = 5,`)
	f.mail("bob@example.com", "hi", "there")
	f.advance(time.Second)
	f.reply(0, 503, nil, nil) // bob retries in 600 s
	f.advance(10 * time.Second)
	f.mail("carol@example.com", "hi", "there")
	f.advance(60 * time.Second)
	if len(f.reqs) != 2 || !strings.Contains(string(f.reqs[1].Body), "carol") {
		t.Fatalf("carol waited behind bob's retry: %d", len(f.reqs))
	}
}

func TestMailFatalAnswersAreNotRetried(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		err    error
	}{
		"400": {400, nil}, "401": {401, nil}, "404": {404, nil}, "302": {302, nil},
		"denied": {0, errors.New("denied: host not allowed")}, "bad": {0, errors.New("bad request: header")},
	} {
		f := newMail(t, mailJSON)
		f.mail("bob@example.com", "hi", "there")
		f.advance(time.Second)
		f.reply(0, c.status, nil, c.err)
		f.advance(24 * time.Hour)
		if len(f.reqs) != 1 || f.mailStatus() != "0/0/1" {
			t.Errorf("%s: %d requests, %s", name, len(f.reqs), f.mailStatus())
		}
	}
}

// mailStatus is "queued/sent/dropped".
func (f *fwdWorld) mailStatus() string {
	f.t.Helper()
	f.must(f.rt.Input(1, "status"))
	return strings.TrimSuffix(f.take(1), ";")
}

func TestMailRateLimitPerRecipient(t *testing.T) {
	f := newMail(t, `kind = "json", from = "noreply@example.org", per_recipient = 2, rate_window = 100, recipients_max = 3,`)
	for i, want := range []string{"true/nil", "true/nil", "nil/rate"} {
		if got := f.mail("Bob@example.com", "hi", "there"); got != want {
			t.Errorf("send %d: %s", i, got)
		}
	}
	if got := f.mail("bob@EXAMPLE.com", "hi", "there"); got != "nil/rate" { // the same recipient, any case
		t.Errorf("case variant: %s", got)
	}
	if got := f.mail("carol@example.com", "hi", "there"); got != "true/nil" {
		t.Errorf("another recipient: %s", got)
	}
	f.advance(101 * time.Second)
	if got := f.mail("bob@example.com", "hi", "there"); got != "true/nil" {
		t.Errorf("after the window: %s", got)
	}
	// The table of recipients is bounded: a fourth new one is refused until old ones expire.
	f.mail("d@example.com", "s", "b")
	f.mail("e@example.com", "s", "b")
	if got := f.mail("f@example.com", "s", "b"); got != "nil/rate" {
		t.Errorf("recipient table: %s", got)
	}
	f.advance(101 * time.Second)
	if got := f.mail("f@example.com", "s", "b"); got != "true/nil" {
		t.Errorf("recipient table after the window: %s", got)
	}
}

func TestMailQueueIsBounded(t *testing.T) {
	f := newMail(t, mailJSON+`queue_max = 3,`)
	for i := range 3 {
		if got := f.mail(fmt.Sprintf("u%d@example.com", i), "s", "b"); got != "true/nil" {
			t.Fatalf("%d: %s", i, got)
		}
	}
	if got := f.mail("u9@example.com", "s", "b"); got != "nil/full" {
		t.Errorf("past the cap: %s", got)
	}
	f.advance(time.Second)
	f.reply(0, 200, nil, nil)
	f.advance(10 * time.Second)
	if got := f.mail("u9@example.com", "s", "b"); got != "true/nil" {
		t.Errorf("after one left: %s", got)
	}
	if st := f.mailStatus(); st != "3/1/0" {
		t.Errorf("status %s", st)
	}
}

func TestMailHostWithoutHTTP(t *testing.T) {
	f := newMailHost(t, mailJSON, false)
	if got := f.mail("bob@example.com", "hi", "there"); got != "true/nil" {
		t.Fatal(got)
	}
	f.advance(time.Hour) // the pump finds http_request refused and stops; nothing loops
	if st := f.mailStatus(); st != "1/0/0" {
		t.Errorf("status %s", st)
	}
}

func TestMailConfigHoldsNoSecretValues(t *testing.T) {
	data, err := os.ReadFile("../../../../lib/lode/defaults/mail.lua")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		code, _, _ := strings.Cut(line, "--")
		if strings.Contains(code, "://") || strings.Contains(code, "@") {
			t.Errorf("a literal URL or address in the shipped config: %q", line)
		}
	}
}
