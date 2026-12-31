package luart

import (
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// settle lets the forwarder run and answers every request with 204 until it is quiet.
func (f *fwdWorld) settle() {
	f.t.Helper()
	for range 20 {
		before := len(f.reqs)
		f.advance(40 * time.Second)
		for j := before; j < len(f.reqs); j++ {
			f.reply(j, 204, nil, nil)
		}
		if len(f.reqs) == before {
			return
		}
	}
}

func TestBugEndToEnd(t *testing.T) {
	f := newFwd(t, disc, nil)
	var seen strings.Builder // everything any player or wizard was sent
	say := func(id vm.ConnID, line string, wants ...string) {
		t.Helper()
		seen.WriteString(f.want(id, line, wants...))
	}

	// 1. A player files; help is plain; the wizard works the report; the online reporter is told.
	say(2, "/bugs help", "Report a problem with /bug")
	say(3, "/bugs help", "Wizards: /bugs lists open reports")
	say(2, "/bug The bridge is missing.", "Report 1 filed")
	say(3, "/bugs", "Showing open reports 1 to 1 of 1.", "Report 1. Bug. Open.")
	say(3, "/bugs claim 1", "claimed")
	say(3, "/bugs comment 1 Looking now.")
	say(3, "/bugs show 1", "Filed by: bobby.", "Comment 1 by carol")
	f.drain()
	f.line(3, "/bugs close 1 fixed Rebuilt it.")
	if got := f.take(2); got != "Your report 1 was closed. Resolution: fixed.\nNote: Rebuilt it.\n" {
		t.Errorf("reporter told: %q", got)
	}
	say(2, "/bugs", "You may not do that.")

	// 2. An offline reporter is told at the next login, once.
	say(1, "/typo the sing", "Report 2 filed")
	f.drop(1)
	f.line(3, "/bugs close 2 done")
	got := f.login(1, "alice", "alice")
	if strings.Count(got, "Your report 2 was closed.") != 1 {
		t.Errorf("login: %q", got)
	}
	f.drop(1)
	if got := f.login(1, "alice", "alice"); strings.Contains(got, "was closed") {
		t.Errorf("told twice: %q", got)
	}

	// 3. A lib error files itself and is forwarded; the secret is never visible.
	f.libError(2, "lode/std/room.lua:12: boom with password hunter2 at 198.51.100.7")
	f.settle()
	if len(f.reqs) != 2 {
		t.Fatalf("%d requests, want the bug and the error", len(f.reqs))
	}
	for _, r := range f.reqs {
		if r.URL != "" || r.URLSecret != "bug_webhook" {
			t.Errorf("request names a URL or the wrong secret: %+v", r)
		}
		if strings.Contains(string(r.Body), "198.51.100.7") || strings.Contains(string(r.Body), "bobby") {
			t.Errorf("address or name in the body: %s", r.Body)
		}
	}
	say(3, "/bugs show 3", "Kind: Error.", "Forwarding: sent")
	if f.forwardOf(1)["state"] != "sent" || f.forwardOf(3)["state"] != "sent" {
		t.Error("not marked sent")
	}
	for k, v := range f.docs {
		if strings.Contains(v, "the server said") || strings.Contains(v, "https://") {
			t.Errorf("%s holds a response body or a URL: %s", k, v)
		}
	}
	if strings.Contains(seen.String(), "https://") || strings.Contains(seen.String(), "hunter2 at 198") {
		t.Errorf("secret or address shown to a player")
	}

	// 4. A restart keeps everything, including a queued notice, and sends nothing twice.
	say(2, "/idea a boat", "Report 4 filed")
	f.settle()
	f.drop(2)
	f.line(3, "/bugs close 4 wontfix")
	g := newFwd(t, "", f)
	g.advance(time.Hour)
	if len(g.reqs) != 0 {
		t.Errorf("%d requests after restart", len(g.reqs))
	}
	g.enter(3, "carol", "carol")
	g.want(3, "/bugs show 1", "Status: Closed, fixed.", "Comment 1 by carol", "Resolution note: Rebuilt it.")
	g.want(3, "/bugs show 3", "Forwarding: sent")
	if got := g.login(2, "bobby", "bobby"); !strings.Contains(got, "Your report 4 was closed. Resolution: wontfix.") ||
		strings.Contains(got, "report 1 ") {
		t.Errorf("queued notice after restart: %q", got)
	}
}
