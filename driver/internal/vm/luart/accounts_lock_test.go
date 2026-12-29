package luart

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Tests for staff_lockout, staff_roles and /lock, /unlock. They use the world of
// accounts_lib_test.go. The test world's address of a connection is its id
// modulo 10, so ids 21, 31, 41 share one address and 52 is another.

const lockRoles = `
  roles = { player = {}, wizard = { "build", "account.lock" }, admin = { "build", "account.reset", "account.lock", "role.set" } },
  role_order = { "player", "wizard", "admin" },
  max_failures = 3,
`

// lockWorld has admin "root" (conn 1), wizard "wizz" (conn 2, has account.lock)
// and player "vic" (conn 3), all playing.
func lockWorld(t *testing.T, cfg string) *world {
	t.Helper()
	w := newWorld(t, lockRoles+cfg, nil)
	w.register(1, "root", "root")
	w.register(2, "wizz", "wizz")
	w.register(3, "vic", "vic")
	w.setRole("wizz", "wizz", "wizard")
	w.drop(2)
	w.enter(2, "wizz", "wizz")
	w.take(1)
	w.take(3)
	return w
}

func mode(m string) string { return `staff_lockout = "` + m + `",` }

// probe is a fresh connection typing name and pass. It returns how many seconds
// the reply took and what it said, so two probes can be compared.
func probe(w *world, id vm.ConnID, name, pass string) string {
	w.t.Helper()
	w.connect(id)
	w.take(id)
	w.line(id, name)
	w.pass(id, pass)
	secs := 0
	for ; secs < 12 && w.sent[id] == ""; secs++ {
		w.advance(time.Second)
	}
	out := w.take(id)
	w.drop(id)
	return fmt.Sprintf("%ds %q", secs, out)
}

func in(out string) bool     { return strings.Contains(out, "Your characters") }
func shut(out string) bool   { return strings.Contains(out, "Too many failed attempts") }
func failed(out string) bool { return strings.Contains(out, "Login failed") }

// strike fails n logins against name from the address of ids like 21, 31, 41.
func strike(w *world, name string, n int) {
	for i := range n {
		probe(w, vm.ConnID(21+10*i), name, "wrong password")
	}
}

func TestLockoutNormalLocksStaff(t *testing.T) {
	w := lockWorld(t, mode("normal"))
	strike(w, "wizz", 3)
	if out := probe(w, 52, "wizz", pw); !shut(out) {
		t.Errorf("staff not locked in normal mode: %s", out)
	}
}

func TestLockoutOffNeverLocksStaffName(t *testing.T) {
	w := lockWorld(t, mode("off"))
	strike(w, "wizz", 6)
	// a wrong password still gets the lockout reply (like any name) and is delayed
	out := probe(w, 53, "wizz", "wrong password")
	if !shut(out) || strings.HasPrefix(out, "0s") {
		t.Errorf("wrong password on a staff name in off mode: %s", out)
	}
	if out := probe(w, 52, "wizz", pw); !in(out) {
		t.Errorf("staff locked out in off mode: %s", out)
	}
	// the address limit still applies: 12 failures lock the address, for staff too
	for i := range 12 {
		probe(w, vm.ConnID(61+10*i), fmt.Sprintf("ghost%d", i), "wrong password")
	}
	if out := probe(w, 181, "wizz", pw); !shut(out) {
		t.Errorf("a locked address got a staff login: %s", out)
	}
}

func TestLockoutAddressLocksOnlyThatAddress(t *testing.T) {
	w := lockWorld(t, mode("address"))
	strike(w, "wizz", 3)
	if out := probe(w, 91, "wizz", pw); !shut(out) {
		t.Errorf("the attacking address is not locked: %s", out)
	}
	if out := probe(w, 52, "wizz", pw); !in(out) {
		t.Errorf("the owner from another address is locked out: %s", out)
	}
	// a typed name cannot forge the key of another address
	strike(w, "wizz\x00198.51.100.3", 4)
	if out := probe(w, 53, "wizz", pw); !in(out) {
		t.Errorf("a forged name locked the owner's address: %s", out)
	}
}

func TestLockoutNonStaffUnaffectedInEveryMode(t *testing.T) {
	for _, m := range []string{"normal", "off", "address"} {
		w := lockWorld(t, mode(m))
		strike(w, "vic", 3)
		if out := probe(w, 52, "vic", pw); !shut(out) {
			t.Errorf("%s: a player is not locked: %s", m, out)
		}
	}
}

func TestLockoutUnknownModeIsNormal(t *testing.T) {
	w := lockWorld(t, mode("bogus"))
	strike(w, "wizz", 3)
	if out := probe(w, 52, "wizz", pw); !shut(out) {
		t.Errorf("unknown mode did not fall back to normal: %s", out)
	}
}

func TestStaffRolesOverride(t *testing.T) {
	w := lockWorld(t, mode("off")+`staff_roles = { "player" },`)
	strike(w, "vic", 4)
	if out := probe(w, 52, "vic", pw); !in(out) {
		t.Errorf("a listed role is not staff: %s", out)
	}
	strike(w, "wizz", 3) // wizard is not listed now
	if out := probe(w, 53, "wizz", pw); !shut(out) {
		t.Errorf("an unlisted role is staff: %s", out)
	}
}

// A stranger sees the same thing for an unknown name, a staff name and a player.
func TestLockoutNoEnumeration(t *testing.T) {
	for _, m := range []string{"normal", "off", "address"} {
		w := lockWorld(t, mode(m))
		seq := func(name string, digit int) string {
			var all []string
			for i := range 6 {
				all = append(all, probe(w, vm.ConnID(10*(i+2)+digit), name, "wrong password"))
			}
			return strings.Join(all, "\n")
		}
		ghost, staff, player := seq("ghost", 5), seq("wizz", 6), seq("vic", 7)
		if ghost != staff || ghost != player {
			t.Errorf("%s: replies differ\nunknown:\n%s\nstaff:\n%s\nplayer:\n%s", m, ghost, staff, player)
		}
		if !strings.Contains(ghost, "Too many failed") {
			t.Errorf("%s: never locked: %s", m, ghost)
		}
	}
}

// ---------------------------------------------------------------------------
// /lock and /unlock

func auditOf(w *world, kind string) []map[string]any {
	var out []map[string]any
	for k, v := range w.docs {
		if strings.HasPrefix(k, "audit/") {
			var m map[string]any
			if err := json.Unmarshal([]byte(v), &m); err != nil {
				w.t.Fatal(err)
			}
			if m["kind"] == kind {
				out = append(out, m)
			}
		}
	}
	return out
}

func record(w *world, login string) map[string]any {
	k, _ := w.account(login)
	var m map[string]any
	if err := json.Unmarshal([]byte(w.docs[k]), &m); err != nil {
		w.t.Fatal(err)
	}
	return m
}

func TestLockCommandsAuthority(t *testing.T) {
	w := lockWorld(t, "")
	w.line(3, "/lock root")
	w.line(3, "/unlock root")
	w.expect(3, "You may not do that")
	w.line(2, "/lock root")
	w.expect(2, "does not outrank")
	w.line(2, "/lock wizz")
	w.expect(2, "cannot lock your own account")
	w.line(1, "/lock root")
	w.expect(1, "cannot lock your own account")
	w.line(1, "/lock")
	w.expect(1, "Usage")
	w.line(1, "/lock nobody")
	w.expect(1, "No such account")
	w.line(1, "/unlock vic")
	w.expect(1, "not locked")
	for _, a := range []string{"root", "wizz", "vic"} {
		if record(w, a)["locked"] != nil {
			t.Errorf("%s was locked by a refused command", a)
		}
	}
	if len(auditOf(w, "lock"))+len(auditOf(w, "unlock")) != 0 {
		t.Error("a refused command was audited")
	}
	// a wizard with account.lock may lock a player, by character name
	w.line(2, "/lock vic")
	w.expect(2, "Locked account 'vic'")
}

func TestLockAndUnlock(t *testing.T) {
	w := lockWorld(t, "")
	long := "{red}" + strings.Repeat("x", 300)
	w.line(1, "/lock vic "+long)
	out := w.take(1)
	if !strings.Contains(out, "Locked account 'vic'") || strings.Contains(out, " ({red}") || !strings.Contains(out, "({{red}") {
		t.Errorf("reply: %q", out)
	}
	if len(out) > 200 {
		t.Errorf("reason not capped: %d bytes", len(out))
	}
	rec := record(w, "vic")
	if rec["locked"] != true || rec["locked_by"] != "root" || rec["locked_at"] == nil || len(rec["locked_reason"].(string)) != 100 {
		t.Errorf("record: %v", rec)
	}
	if len(w.kicked[3]) != 1 || !strings.Contains(w.kicked[3][0], "locked this account") {
		t.Errorf("session not kicked: %q", w.kicked[3])
	}
	if a := auditOf(w, "lock"); len(a) != 1 || a[0]["by"] != "root" || a[0]["login"] != "vic" {
		t.Errorf("audit: %v", a)
	}
	// The right password is refused with the lock message; a wrong one, and an
	// unknown name, only say "Login failed".
	if o := probe(w, 52, "vic", pw); in(o) || !strings.Contains(o, "This account is locked. Ask an administrator.") {
		t.Errorf("right password: %s", o)
	}
	if o := probe(w, 53, "vic", "wrong password"); !failed(o) || strings.Contains(o, "locked") {
		t.Errorf("wrong password: %s", o)
	}
	if o := probe(w, 54, "ghost", pw); !failed(o) || strings.Contains(o, "locked") {
		t.Errorf("unknown name: %s", o)
	}
	// a lock survives a restart of the server
	w2 := newWorldIn(t, w.dir)
	w2.docs = w.docs
	w2.now = w.now
	if o := probe(w2, 55, "vic", pw); in(o) || !strings.Contains(o, "is locked") {
		t.Errorf("after restart: %s", o)
	}
	w.line(1, "/unlock vic")
	w.expect(1, "Unlocked account 'vic'")
	if rec := record(w, "vic"); rec["locked"] != nil || rec["locked_by"] != nil || rec["locked_reason"] != nil {
		t.Errorf("unlock left fields: %v", rec)
	}
	if a := auditOf(w, "unlock"); len(a) != 1 || a[0]["by"] != "root" {
		t.Errorf("audit: %v", a)
	}
	if o := probe(w, 56, "vic", pw); !in(o) {
		t.Errorf("after unlock: %s", o)
	}
}

func TestLockStaffAccountAndElevated(t *testing.T) {
	w := lockWorld(t, "")
	w.line(1, "/lock wizz")
	w.expect(1, "Locked account 'wizz'")
	if len(w.kicked[2]) != 1 {
		t.Errorf("wizard not kicked: %q", w.kicked[2])
	}
	if o := probe(w, 52, "wizz", pw); in(o) || !strings.Contains(o, "is locked") {
		t.Errorf("locked staff account: %s", o)
	}
}

func TestLockSharesTheResetLimit(t *testing.T) {
	w := lockWorld(t, "reset_limit = 2, reset_window = 600,")
	w.line(1, "/lock vic")
	w.line(1, "/unlock vic")
	w.take(1)
	w.line(1, "/lock vic")
	w.expect(1, "too many")
	w.line(1, "/reset vic")
	w.expect(1, "too many")
	if record(w, "vic")["locked"] != nil {
		t.Error("a rate-limited lock was applied")
	}
	w.advance(11 * time.Minute)
	w.line(1, "/lock vic")
	w.expect(1, "Locked account")
}

// A lock that lands while a login is already past its read of the account.
func TestLockLandsDuringLoginWithStaleRead(t *testing.T) {
	w := lockWorld(t, "")
	key, _ := w.account("vic")
	old := w.docs[key]
	w.connect(5)
	w.line(5, "vic")
	w.passNoPump(5, pw) // the lookup of the account is queued
	held := w.jobs
	w.jobs = nil
	w.take(5)

	w.line(1, "/lock vic")
	w.expect(1, "Locked account")
	fresh := w.docs[key]
	w.docs[key] = old // the lookup read the account before the lock was written
	w.jobs = held
	w.pump()
	w.docs[key] = fresh
	w.advance(11 * time.Second)
	got := w.take(5)
	if strings.Contains(got, "Your characters") || !strings.Contains(got, "is locked") {
		t.Errorf("a login got through a lock: %q", got)
	}
	if l := w.leaks(); len(l) != 0 && w.size(w.accounts(), "sessions") > 2 {
		t.Errorf("sessions: %v", l)
	}
}
