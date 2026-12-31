package luart

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// fwdWorld is a world whose host also has outbound HTTP (a recorder, as http_test.go has).
type fwdWorld struct {
	*world
	reqs  []vm.HTTPRequest
	dones []func(vm.HTTPResponse, error) error
}

func (f *fwdWorld) HTTPRequest(r vm.HTTPRequest, done func(vm.HTTPResponse, error) error) error {
	f.reqs, f.dones = append(f.reqs, r), append(f.dones, done)
	return nil
}

// reply answers request i as the driver would, then lets the lib run on.
func (f *fwdWorld) reply(i int, status int, headers map[string]string, err error) {
	f.t.Helper()
	f.must(f.dones[i](vm.HTTPResponse{Status: status, Headers: headers, Body: []byte("the server said: bug_webhook")}, err))
	f.pump()
}

// newFwd is bugWorld with an HTTP host. cfg is the inside of lode/defaults/bugs.lua; old, if set, is a database to restart on.
func newFwd(t *testing.T, cfg string, old *fwdWorld) *fwdWorld {
	t.Helper()
	w := &world{
		t: t, now: fixedNow, docs: map[string]string{}, sent: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]*secretWait{}, prompts: map[vm.ConnID][]string{},
		kicked: map[vm.ConnID][]string{}, open: map[vm.ConnID]bool{},
	}
	if old != nil {
		w.dir, w.now = old.dir, old.now
		for k, v := range old.docs {
			w.docs[k] = v
		}
	} else {
		w.dir = t.TempDir()
		if err := os.CopyFS(w.dir, os.DirFS("../../../../lib")); err != nil {
			t.Fatal(err)
		}
		write(t, w.dir, "lode/defaults/accounts.lua", "return {}")
		write(t, w.dir, "lode/defaults/bugs.lua", "return {"+cfg+"}")
	}
	f := &fwdWorld{world: w}
	rt, err := New(Config{LibDir: w.dir, Master: "game/master", Argon2: cheap, Now: func() time.Time { return w.now }}, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	w.rt = rt
	w.pump()
	if old == nil {
		w.register(1, "alice", "alice")
		w.register(2, "bobby", "bobby")
		w.staff(3, "carol", "carol", "wizard")
		w.drain()
	}
	return f
}

func (f *fwdWorld) libError(conn vm.ConnID, msg string) {
	f.t.Helper()
	f.must(f.rt.LibError(conn, errors.New(msg)))
	f.pump()
}

func errorsOf(r map[string]any) []map[string]any {
	var out []map[string]any
	list, _ := r["errors"].([]any) // an empty Lua table is stored as {}
	for _, e := range list {
		out = append(out, e.(map[string]any))
	}
	return out
}

func (f *fwdWorld) forwardOf(id int) map[string]any {
	fw, _ := f.report(id)["forward"].(map[string]any)
	return fw
}

const disc = `forward = { kind = "discord" },`

func TestBugErrorRingAttachesAndDedups(t *testing.T) {
	f := newFwd(t, `auto_report = false,`, nil)
	f.libError(2, "lode/std/room.lua:12: boom 17 'x'")
	f.libError(2, "lode/std/room.lua:12: boom 99 'y'") // same fingerprint: digits and quotes are normalised
	f.libError(2, "lode/std/room.lua:40: other")
	f.want(2, "/bug the room is broken", filed)
	errs := errorsOf(f.report(1))
	if len(errs) != 2 {
		t.Fatalf("errors: %v", errs)
	}
	var boom map[string]any
	for _, e := range errs {
		if e["line"] == float64(12) {
			boom = e
		}
	}
	if boom == nil || boom["count"] != float64(2) || boom["file"] != "lode/std/room.lua" || len(boom["fp"].(string)) != 16 {
		t.Errorf("deduplicated entry: %v", errs)
	}
	if _, bad := boom["char"]; bad {
		t.Error("the character name is copied into the report")
	}
	f.want(3, "/bugs show 1", "Errors in that place: 2.", "lode/std/room.lua line 12, seen 2 times")
	// Another character has no errors of its own; an old error is not attached.
	f.want(3, "north", "Old Lane") // carol is in another room now; the errors belong to the square
	f.want(3, "/bug mine is fine", "Report 2 filed")
	if n := len(errorsOf(f.report(2))); n != 0 {
		t.Errorf("carol got bobby's errors: %d", n)
	}
	f.advance(16 * time.Minute)
	f.want(2, "/bug later", "Report 3 filed")
	if n := len(errorsOf(f.report(3))); n != 0 {
		t.Errorf("an old error is attached: %d", n)
	}
	if n := len(f.docs); n == 0 || len(f.reqs) != 0 {
		t.Error("nothing should be forwarded here")
	}
}

func TestBugErrorCapAndRing(t *testing.T) {
	f := newFwd(t, `auto_report = false, errors_per_report = 2, error_ring = 3,`, nil)
	for i := 1; i <= 5; i++ {
		f.advance(time.Second)
		f.libError(2, fmt.Sprintf("std/a.lua:%d: boom", i))
	}
	f.want(2, "/bug x", filed)
	errs := errorsOf(f.report(1))
	if len(errs) != 2 || errs[0]["line"] != float64(5) || errs[1]["line"] != float64(4) {
		t.Errorf("newest first, capped: %v", errs)
	}
	if n := f.ringLen(); n != 3 {
		t.Errorf("ring size %d", n)
	}
}

func (f *fwdWorld) ringLen() int { return f.bugs().RawGetString("ring").(*lua.LTable).Len() }

func TestBugAutoReport(t *testing.T) {
	f := newFwd(t, `auto_rate = 2, auto_max_open = 10, auto_reopen_after = 3600,`, nil)
	f.libError(2, "lode/std/room.lua:12: boom 1")
	r := f.report(1)
	if r["kind"] != "error" || r["auto"] != true || r["reporter"].(map[string]any)["name"] != "system" ||
		r["text"] != "Error in lode/std/room.lua line 12." || r["notified"] != true {
		t.Fatalf("auto report: %v", r)
	}
	// A repeat adds to the count of the open report; it files nothing new.
	f.libError(2, "lode/std/room.lua:12: boom 2")
	if f.docs["bug/r/00000002"] != "" {
		t.Error("a repeat filed a second report")
	}
	f.advance(61 * time.Second)
	f.libError(2, "lode/std/room.lua:12: boom 3")
	if c := f.report(1)["count"]; c != float64(3) {
		t.Errorf("count %v", c)
	}
	// Rate limit: 2 per window for the whole process.
	f.libError(0, "std/b.lua:1: one")
	f.libError(0, "std/c.lua:1: two")
	if f.docs["bug/r/00000002"] == "" || f.docs["bug/r/00000003"] != "" {
		t.Errorf("auto_rate not applied: %v", f.docs["bug/r/00000003"])
	}
	// Closing it: a repeat files again only after auto_reopen_after.
	f.want(3, "/bugs close 1 fixed", "Report 1 closed.")
	f.libError(2, "lode/std/room.lua:12: boom 4")
	f.advance(11 * time.Minute) // the window is over
	f.libError(2, "lode/std/room.lua:12: boom 5")
	if f.docs["bug/r/00000003"] != "" {
		t.Error("filed again too soon")
	}
	f.advance(2 * time.Hour)
	f.libError(2, "lode/std/room.lua:12: boom 6")
	if f.report(3)["auto"] != true {
		t.Error("not filed again after auto_reopen_after")
	}
	if len(f.sent[2]) != 0 {
		t.Errorf("a reporter was told about an automatic report: %q", f.sent[2])
	}
	f.want(3, "/bugs show 3", "Kind: Error.", "Filed by: system.")
}

func TestBugAutoReportLimits(t *testing.T) {
	f := newFwd(t, `auto_max_open = 2, auto_rate = 50, auto_min_count = 2,`, nil)
	f.libError(2, "std/a.lua:1: x")
	if f.docs["bug/r/00000001"] != "" {
		t.Error("auto_min_count not applied")
	}
	for i := 1; i <= 4; i++ {
		f.libError(2, fmt.Sprintf("std/m%d.lua:1: x", i))
		f.libError(2, fmt.Sprintf("std/m%d.lua:1: x", i))
	}
	n := 0
	for k := range f.docs {
		if strings.HasPrefix(k, "bug/r/") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("auto_max_open: %d reports", n)
	}
	off := newFwd(t, `auto_report = false,`, nil)
	off.libError(2, "std/a.lua:1: x")
	if off.docs["bug/meta"] != "" {
		t.Error("auto_report = false still filed")
	}
}

func TestBugErrorWithheldAndScrubbed(t *testing.T) {
	f := newFwd(t, `forward = { kind = "json", kinds = { "bug", "error" } },`, nil)
	// A hidden-input failure: the driver gives file "" and a fixed text. Keep nothing.
	f.libError(2, "error while handling a hidden line (message withheld)")
	if f.docs["bug/meta"] != "" {
		t.Error("a withheld error filed an automatic report")
	}
	f.want(2, "/bug a bug", filed)
	e := errorsOf(f.report(1))
	if len(e) != 1 || e[0]["fp"] != "withheld" || e[0]["message"] != nil || e[0]["file"] != nil {
		t.Fatalf("withheld entry: %v", e)
	}
	f.want(3, "/bugs show 1", "Error 1: details withheld.")

	secrets := []string{"203.0.113.77", "hunter2hunter2", "https://discord.com/api/webhooks/1/abc", "me@example.org",
		"AAAABBBBCCCCDDDDEEEEFFFFGGGG", "2001:db8::1"}
	f.libError(2, "std/x.lua:7: failed for 203.0.113.77 password=hunter2hunter2 at https://discord.com/api/webhooks/1/abc by me@example.org token AAAABBBBCCCCDDDDEEEEFFFFGGGG from 2001:db8::1")
	all := f.report(2)
	blob, _ := json.Marshal(all)
	f.want(3, "/bugs show 2", "Error 1: std/x.lua line 7")
	shown := f.say(3, "/bugs show 2")
	f.advance(time.Minute)
	for _, s := range secrets {
		if strings.Contains(string(blob), s) || strings.Contains(shown, s) {
			t.Errorf("%q survived the scrub: %s", s, blob)
		}
		for _, r := range f.reqs {
			if strings.Contains(string(r.Body), s) {
				t.Errorf("%q was forwarded", s)
			}
		}
	}
	if len(f.reqs) == 0 {
		t.Error("the automatic report was not forwarded")
	}
	// A long message is cut, and a hostile file name is escaped on output.
	f.libError(2, "std/y.lua:1: "+strings.Repeat("word ", 200))
	if m := errorsOf(f.report(3))[0]["message"].(string); len(m) > 256 {
		t.Errorf("message not cut: %d", len(m))
	}
	f.libError(2, "{red}evil{/}.lua:1: x")
	if got := f.say(3, "/bugs show 4"); !strings.Contains(got, "{{red}evil{{/}.lua") {
		t.Errorf("a file name is not escaped on output: %q", got)
	}
}

func TestBugForwardDiscordPayload(t *testing.T) {
	f := newFwd(t, disc, nil)
	f.want(2, "/bug @everyone <@123> **bold** [x](y)", filed, "It may also be sent to an outside tracker.")
	f.want(2, "/typo not forwarded", "Report 2 filed")
	if len(f.reqs) != 0 {
		t.Fatal("sent before the pump")
	}
	f.advance(2 * time.Second)
	if len(f.reqs) != 1 {
		t.Fatalf("%d requests", len(f.reqs))
	}
	r := f.reqs[0]
	want := "{\"allowed_mentions\":{\"parse\":[]},\"content\":\"\\\\[bug \\\\#1 in Town Square\\\\] @\u200beveryone ‹@\u200b123› \\\\*\\\\*bold\\\\*\\\\* \\\\[x\\\\]\\\\(y\\\\)\"}"
	if string(r.Body) != want {
		t.Errorf("body\n got %s\nwant %s", r.Body, want)
	}
	if r.Method != http.MethodPost || r.URL != "" || r.URLSecret != "bug_webhook" || len(r.Headers) != 1 ||
		r.Headers[0] != (vm.HTTPHeader{Name: "Content-Type", Value: "application/json"}) {
		t.Errorf("request: %+v", r)
	}
	var back struct {
		Content string `json:"content"`
		Allowed struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(r.Body, &back); err != nil || back.Allowed.Parse == nil || len(back.Allowed.Parse) != 0 {
		t.Errorf("parse: %v %+v", err, back)
	}
	if strings.Contains(back.Content, "@everyone") || strings.Contains(string(r.Body), "bobby") || strings.Contains(string(r.Body), "198.51.100") {
		t.Errorf("mention, name or address in the body: %s", r.Body)
	}
	f.reply(0, 204, nil, nil)
	if fw := f.forwardOf(1); fw["state"] != "sent" {
		t.Errorf("forward: %v", fw)
	}
	if count(f.meta()["fwd"]) != 0 {
		t.Errorf("meta: %v", f.meta())
	}
	f.want(3, "/bugs show 1", "Forwarding: sent, 0 attempts.")
	if strings.Contains(f.sent[3], "bug_webhook") || strings.Contains(f.sent[2], "bug_webhook") {
		t.Error("the response body reached a client")
	}
	f.advance(time.Hour)
	if len(f.reqs) != 1 {
		t.Errorf("sent again: %d", len(f.reqs))
	}
}

func TestBugForwardDiscordLimits(t *testing.T) {
	f := newFwd(t, `forward = { kind = "discord", max = 40, names = true },`, nil)
	f.want(2, "/bug "+strings.Repeat("*", 30)+"end", filed)
	f.advance(2 * time.Second)
	var back struct{ Content string }
	if err := json.Unmarshal(f.reqs[0].Body, &back); err != nil {
		t.Fatalf("not json: %v %s", err, f.reqs[0].Body)
	}
	if len(back.Content) > 40 || strings.HasSuffix(strings.ReplaceAll(back.Content, `\\`, ""), `\`) {
		t.Errorf("cut badly (%d bytes): %q", len(back.Content), back.Content)
	}
	g := newFwd(t, `forward = { kind = "discord", names = true },`, nil)
	g.want(2, "/bug hello", filed)
	g.advance(2 * time.Second)
	if !strings.Contains(string(g.reqs[0].Body), `From: bobby`) {
		t.Errorf("names = true: %s", g.reqs[0].Body)
	}
}

func TestBugForwardJSONPayload(t *testing.T) {
	f := newFwd(t, `forward = { kind = "json", url_secret = "tracker", auth_secret = "tracker_token", kinds = { "bug", "idea" } },`, nil)
	f.want(2, "/idea add \"doors\"", filed)
	f.advance(2 * time.Second)
	r := f.reqs[0]
	want := fmt.Sprintf(`{"auto":false,"created":%d,"errors":[],"id":1,"kind":"idea","location":"Town Square","reporter":"a player","status":"open","text":"add \"doors\""}`, fixedNow.Unix())
	if string(r.Body) != want {
		t.Errorf("body\n got %s\nwant %s", r.Body, want)
	}
	if r.URLSecret != "tracker" || r.URL != "" || len(r.Headers) != 2 ||
		r.Headers[0] != (vm.HTTPHeader{Name: "Authorization", Secret: "tracker_token", Prefix: "Bearer "}) {
		t.Errorf("request: %+v", r)
	}
	f.reply(0, 201, nil, nil)
	if f.forwardOf(1)["state"] != "sent" {
		t.Error("not sent")
	}
}

func TestBugForwardRetryBackoffAndGiveUp(t *testing.T) {
	f := newFwd(t, `forward = { kind = "discord", tries = 3, gap = 15 },`, nil)
	f.want(2, "/bug one", filed)
	f.want(2, "/bug two", "Report 2 filed")
	f.advance(2 * time.Second)
	f.advance(time.Minute)
	if len(f.reqs) != 1 {
		t.Fatalf("one request at a time, got %d", len(f.reqs))
	}
	f.reply(0, 503, nil, nil) // first failure: wait 30 s
	if fw := f.forwardOf(1); fw["state"] != "pending" || fw["tries"] != float64(1) || fw["problem"] != "http 503" {
		t.Fatalf("forward: %v", fw)
	}
	f.advance(16 * time.Second) // report 2 goes first
	if len(f.reqs) != 2 || !strings.Contains(string(f.reqs[1].Body), "two") {
		t.Fatalf("second report waits its turn: %d", len(f.reqs))
	}
	f.reply(1, 200, nil, nil)
	f.advance(10 * time.Second) // 28 s since the failure: too early
	if len(f.reqs) != 2 {
		t.Fatalf("retried too early: %d", len(f.reqs))
	}
	f.advance(10 * time.Second)
	if len(f.reqs) != 3 {
		t.Fatalf("not retried: %d", len(f.reqs))
	}
	f.reply(2, 429, map[string]string{"retry-after": "300"}, nil) // retry-after beats the backoff
	f.advance(2 * time.Minute)
	if len(f.reqs) != 3 {
		t.Fatalf("retry-after ignored: %d", len(f.reqs))
	}
	f.advance(4 * time.Minute)
	if len(f.reqs) != 4 {
		t.Fatalf("not retried after retry-after: %d", len(f.reqs))
	}
	f.reply(3, 0, nil, errors.New("failed: timeout")) // third failure: give up
	fw := f.forwardOf(1)
	if fw["state"] != "failed" || fw["problem"] != "failed: timeout" {
		t.Fatalf("forward: %v", fw)
	}
	if count(f.meta()["fwd"]) != 0 {
		t.Errorf("failed report still queued: %v", f.meta())
	}
	f.advance(time.Hour)
	if len(f.reqs) != 4 {
		t.Error("a failed report is sent again")
	}
	f.want(3, "/bugs show 1", "Forwarding: failed, 3 attempts. Last problem: failed: timeout.")
	// The report itself is fine and the game goes on.
	f.want(3, "/bugs claim 1", "claimed")

	// A wizard may not retry; an admin may.
	f.want(3, "/bugs forward retry 1", deny)
	f.want(1, "/bugs forward retry 1", "Report 1 queued again.")
	f.advance(2 * time.Second)
	if len(f.reqs) != 5 || f.auditsOf("bug.forward_retry") != 1 {
		t.Fatalf("retry: %d requests, %d audits", len(f.reqs), f.auditsOf("bug.forward_retry"))
	}
	f.reply(4, 200, nil, nil)
	f.want(1, "/bugs forward retry 1", "was already sent")
	f.want(1, "/bugs forward retry 99", "There is no report 99.")
	f.want(1, "/bugs forward retry x", "Usage: /bugs forward")
}

func TestBugForwardFailsAtOnce(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		err    string
		want   string
	}{
		"4xx":      {404, "", "http 404"},
		"3xx":      {302, "", "http 302"},
		"denied":   {0, "denied: host not allowed", "denied: host not allowed"},
		"bad":      {0, "bad request: unknown secret", "bad request: unknown secret"},
		"conflict": {409, "", "http 409"},
	} {
		f := newFwd(t, disc, nil)
		f.want(2, "/bug x", filed)
		f.advance(2 * time.Second)
		var err error
		if c.err != "" {
			err = errors.New(c.err)
		}
		f.reply(0, c.status, nil, err)
		if fw := f.forwardOf(1); fw["state"] != "failed" || fw["problem"] != c.want || fw["tries"] != float64(1) {
			t.Errorf("%s: %v", name, fw)
		}
		f.advance(time.Hour)
		if len(f.reqs) != 1 {
			t.Errorf("%s: retried", name)
		}
	}
}

func TestBugForwardSurvivesRestart(t *testing.T) {
	f := newFwd(t, disc, nil)
	f.want(2, "/bug before the crash", filed)
	f.advance(2 * time.Second)
	if len(f.reqs) != 1 {
		t.Fatal("not sent")
	}
	// The process dies with the request in flight: at least once, so it is sent again.
	g := newFwd(t, "", f)
	g.advance(10 * time.Second)
	if len(g.reqs) != 1 || string(g.reqs[0].Body) != string(f.reqs[0].Body) {
		t.Fatalf("after restart: %d requests", len(g.reqs))
	}
	g.reply(0, 200, nil, nil)
	if g.forwardOf(1)["state"] != "sent" {
		t.Error("not sent after restart")
	}
	h := newFwd(t, "", g)
	h.advance(time.Hour)
	if len(h.reqs) != 0 {
		t.Error("a sent report was sent again after a second restart")
	}
}

func TestBugForwardUnconfigured(t *testing.T) {
	w := bugWorld(t, disc, nil) // a host with no HTTP at all
	w.want(2, "/bug x", filed)
	w.advance(time.Minute)
	if st := w.forwardState(1); st != "pending" {
		t.Errorf("state %q", st)
	}
	got := w.say(1, "/bugs forward")
	for _, s := range []string{"Forwarding goes to discord.", "Status: outbound http is not configured.", "Waiting to send: 1."} {
		if !strings.Contains(got, s) {
			t.Errorf("want %q in %q", s, got)
		}
	}
	w.want(2, "/bug y", "Report 2 filed")
	w.advance(time.Hour)
	if w.forwardState(2) != "pending" || w.forwardState(1) != "pending" {
		t.Error("a report was marked failed")
	}
	w.want(3, "/bugs forward", deny)
	off := bugWorld(t, "", nil)
	off.want(1, "/bugs forward", "Forwarding is off.")
}

func (w *world) forwardState(id int) string {
	fw, _ := w.report(id)["forward"].(map[string]any)
	s, _ := fw["state"].(string)
	return s
}

func TestBugForwardStormAndPurge(t *testing.T) {
	f := newFwd(t, `auto_rate = 3, forward = { kind = "json", gap = 15 },`, nil)
	for i := range 30 {
		f.libError(2, fmt.Sprintf("std/f%d.lua:1: storm", i))
	}
	f.advance(10 * time.Minute)
	if len(f.reqs) != 1 {
		t.Fatalf("one request in flight, got %d", len(f.reqs))
	}
	if q := count(f.meta()["fwd"]); q != 3 {
		t.Errorf("queue %d, want 3 (auto_rate)", q)
	}
	// A purged report is dropped from the queue, and a late reply for it is ignored.
	f.want(1, "/bugs purge 1", "Report 1 purged.")
	f.reply(0, 200, nil, nil)
	if st := f.forwardState(1); st != "" {
		t.Errorf("a purged report got state %q", st)
	}
	f.advance(time.Minute)
	if len(f.reqs) != 2 || !strings.Contains(string(f.reqs[1].Body), `"id":2`) {
		t.Errorf("next in line: %d", len(f.reqs))
	}
}

func TestBugForwardTokenNeverInConfig(t *testing.T) {
	f := newFwd(t, `forward = { kind = "discord", url = "https://discord.com/api/webhooks/1/x" },`, nil)
	f.want(2, "/bug x", filed)
	f.advance(time.Minute)
	if len(f.reqs) != 0 {
		t.Error("a literal URL in the config enabled forwarding")
	}
}

func luaBytes(b []byte) string {
	var sb strings.Builder
	sb.WriteString(`"`)
	for _, c := range b {
		fmt.Fprintf(&sb, `\%03d`, c)
	}
	return sb.String() + `"`
}

func TestJSONEncodeRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var cases []string
	for _, s := range []string{"", "plain", `quote " and \ slash`, "tab\tnl\ncr\r\x00\x01\x1f\x7f", "é€😀", "\u2028\u2029", "</script>"} {
		cases = append(cases, luaBytes([]byte(s)))
	}
	for range 200 {
		var rs []rune
		for j := rng.Intn(40); j > 0; j-- {
			rs = append(rs, rune(rng.Intn(0x2fff)+1))
		}
		cases = append(cases, luaBytes([]byte(string(rs))))
	}
	dir := t.TempDir()
	data, err := os.ReadFile("../../../../lib/lode/util/json.lua")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "lode/util/json.lua", string(data))
	write(t, dir, "master.lua", masterWith(`
function M:go()
  local j, bad = load_object("lode/util/json"), 0
  for _, s in ipairs({`+strings.Join(cases, ",")+`}) do
    local d = json_decode(j.encode({s = s, n = {1, 2.5, true}}))
    if d.s ~= s or d.n[2] ~= 2.5 then bad = bad + 1 end
  end
  local f = json_decode(j.encode("a\255b"))
  self:say(bad, f == "a\239\191\189b", j.encode({}), j.encode({b = 1, a = {}}), pcall(j.encode, 0/0), pcall(j.encode, print), (pcall(j.encode, (function() local t = {} t.t = t return t end)())))
end`))
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Timeout: 5 * time.Second}, h)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	got := h.sent[1]
	if !strings.HasPrefix(got, "0|true|[]|{\"a\":[],\"b\":1}|false|") || !strings.HasSuffix(got, "|false;") || strings.Contains(got, "true|") && strings.Count(got, "true") != 1 {
		t.Errorf("got %q", got)
	}
}

func TestBugForwardOneInFlight(t *testing.T) {
	f := newFwd(t, disc, nil)
	f.want(2, "/bug first", filed)
	f.advance(2 * time.Second)
	f.want(2, "/bug second", "Report 2 filed") // wakes the pump while the first is unanswered
	f.advance(time.Minute)
	if len(f.reqs) != 1 {
		t.Fatalf("%d requests in flight", len(f.reqs))
	}
	f.reply(0, 200, nil, nil)
	f.advance(time.Minute)
	if len(f.reqs) != 2 {
		t.Fatalf("second not sent after the first was answered: %d", len(f.reqs))
	}
}

func TestBugAutoReopenCountsFromClose(t *testing.T) {
	f := newFwd(t, `auto_reopen_after = 3600, auto_window = 60,`, nil)
	f.libError(2, "std/a.lua:1: x")
	f.advance(50 * time.Minute)
	f.want(1, "/bugs close 1 fixed", "closed")
	f.advance(20 * time.Minute) // 70 minutes after filing, 20 after closing
	f.libError(2, "std/a.lua:1: x")
	if f.docs["bug/r/00000002"] != "" {
		t.Error("filed again 20 minutes after it was closed")
	}
}
