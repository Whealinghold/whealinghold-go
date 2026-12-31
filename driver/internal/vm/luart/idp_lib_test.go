package luart

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// idpHost is the world with fake identity providers and operator mode: the real lib
// (lode/daemons/login.lua, lode/daemons/accounts.lua) runs against it.
type idpHost struct {
	*world
	provs   []vm.IdPProvider
	subject string // who the provider says signed in
	name    string
	beginE  vm.IdPError
	claimE  vm.IdPError
	users   map[string]string // LDAP user -> password
	begun   []string          // "provider:caller"
	pwCalls int
	opText  string
	opOK    bool
	opDone  bool
	ticket  string
	by      string
}

func (h *idpHost) IdPProviders() []vm.IdPProvider { return h.provs }

func (h *idpHost) IdPBegin(provider string, conn vm.ConnID, caller string, done func(vm.IdPInfo, vm.IdPError) error) error {
	h.begun = append(h.begun, provider+":"+caller)
	h.ticket, h.by = "ticket-1", caller
	h.jobs = append(h.jobs, func() error {
		if h.beginE != "" {
			return done(vm.IdPInfo{}, h.beginE)
		}
		return done(vm.IdPInfo{URL: "https://id.example/activate", Code: "ABCD-EFGH", Ticket: h.ticket, ExpiresIn: 600}, "")
	})
	return nil
}

func (h *idpHost) IdPWait(ticket, caller string, done func(vm.IdPClaims, vm.IdPError) error) error {
	if ticket != h.ticket || caller != h.by {
		return errors.New("bad ticket")
	}
	h.ticket = "" // one shot
	h.jobs = append(h.jobs, func() error {
		if h.claimE != "" {
			return done(vm.IdPClaims{}, h.claimE)
		}
		return done(vm.IdPClaims{Issuer: "https://id.example", Subject: h.subject, Name: h.name}, "")
	})
	return nil
}

func (h *idpHost) IdPPassword(_ string, _ vm.ConnID, user, pass, _ string, done func(vm.IdPClaims, vm.IdPError) error) error {
	h.pwCalls++
	h.jobs = append(h.jobs, func() error {
		if want, ok := h.users[user]; ok && want == pass {
			return done(vm.IdPClaims{Issuer: "ldap:dir", Subject: "uuid-" + user, Name: user}, "")
		}
		return done(vm.IdPClaims{}, vm.IdPDenied)
	})
	return nil
}

func (h *idpHost) OperatorResult(text string, ok bool) error {
	if h.opDone {
		return errors.New("already")
	}
	h.opText, h.opOK, h.opDone = text, ok, true
	return nil
}

func newIdPWorld(t *testing.T, cfg string, h *idpHost) *world {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "lode/defaults/accounts.lua", "return {"+cfg+"}")
	w := &world{
		t: t, dir: dir, now: fixedNow, docs: map[string]string{}, sent: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]*secretWait{}, prompts: map[vm.ConnID][]string{},
		kicked: map[vm.ConnID][]string{}, open: map[vm.ConnID]bool{},
	}
	h.world = w
	rt, err := New(Config{LibDir: dir, Master: "game/master", Argon2: cheap, Now: func() time.Time { return w.now }}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	w.rt = rt
	w.pump()
	return w
}

func corpHost() *idpHost {
	return &idpHost{provs: []vm.IdPProvider{{Name: "corp", Kind: "oidc"}, {Name: "dir", Kind: "ldap"}},
		subject: "sub-1", name: "Ann", users: map[string]string{"ann": "annpw"}}
}

const idpCfg = `providers = { "local", "corp", "dir", "ghost" }`

func TestIdPSignInCreatesAndFindsAccount(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg, h)
	w.connect(1)
	w.expect(1, "'@corp' to sign in with") // the box wraps the rest
	w.line(1, "@corp")
	got := w.take(1)
	if !strings.Contains(got, "https://id.example/activate") || !strings.Contains(got, "ABCD-EFGH") || !strings.Contains(got, "Account created") {
		t.Fatalf("screen: %q", got)
	}
	if len(h.begun) != 1 || h.begun[0] != "corp:lode/daemons/login.lua" {
		t.Fatalf("calls %v", h.begun)
	}
	w.line(1, "annie")
	w.expect(1, "you are annie")
	if r := w.role("corp-"+shortDigest("sub-1"), "annie"); r != "player" {
		t.Fatalf("an account made by a provider must not be the first admin: role %q", r)
	}
	w.drop(1)

	w.connect(2) // the second time the identity is found
	w.line(2, "@corp")
	got = w.take(2)
	if strings.Contains(got, "Account created") || !strings.Contains(got, "annie (player)") {
		t.Fatalf("screen: %q", got)
	}
	w.line(2, "annie")
	w.expect(2, "you are annie")
	accounts := 0
	for k := range w.docs {
		if strings.HasPrefix(k, "account/") {
			accounts++
		}
	}
	if accounts != 1 {
		t.Fatalf("%d accounts", accounts)
	}
	w.drop(2)
	if l := w.leaks(); len(l) != 0 {
		t.Fatalf("leaks: %v", l)
	}
}

func shortDigest(subject string) string {
	return secret.Digest(subject)[:12]
}

func TestIdPFailuresLookLikeWrongPassword(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg, h)
	w.connect(1)
	w.line(1, "nobodyhere")
	w.pass(1, "wrong password")
	w.advance(11 * time.Second)
	want := w.take(1)
	h.claimE = vm.IdPDenied
	w.line(1, "@corp")
	w.advance(11 * time.Second)
	got := w.take(1)
	if !strings.Contains(want, "Login failed.") || !strings.Contains(got, "Login failed.") {
		t.Fatalf("local %q, provider %q", want, got)
	}
	h.claimE = vm.IdPUnavailable
	w.line(1, "@corp")
	w.expect(1, "not available right now")
	h.claimE, h.beginE = vm.IdPExpired, ""
	w.line(1, "@corp")
	w.expect(1, "took too long")
	w.line(1, "@ghost") // named in the config, not set up in the driver
	w.expect(1, "No such sign-in method")
	w.line(1, "@nope")
	w.expect(1, "No such sign-in method")
}

func TestIdPSignupCanBeOff(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg+`, external_signup = false`, h)
	w.connect(1)
	w.line(1, "@corp")
	w.expect(1, "No account is linked")
}

func TestIdPLinkAndOneAccountPerIdentity(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg, h)
	w.register(1, "alice", "alice")
	w.drop(1)
	w.register(2, "bobby", "bobby")
	w.drop(2)
	for _, who := range []string{"alice", "bobby"} {
		w.connect(3)
		w.line(3, who)
		w.pass(3, pw)
		w.take(3)
		w.line(3, "link @corp")
		got := w.take(3)
		if who == "alice" && !strings.Contains(got, "Linked.") {
			t.Fatalf("alice: %q", got)
		}
		if who == "bobby" && !strings.Contains(got, "belongs to another account") {
			t.Fatalf("bobby: %q", got)
		}
		w.drop(3)
	}
	// Signing in with the linked identity reaches alice's account.
	w.connect(4)
	w.line(4, "@corp")
	w.expect(4, "alice (site_owner)")
}

func TestIdPLDAP(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg, h)
	w.connect(1)
	w.line(1, "@dir")
	w.expect(1, "User name")
	w.line(1, "ann")
	w.pass(1, "") // an empty password never leaves the lib
	if h.pwCalls != 0 {
		t.Fatal("an empty password was sent to the directory")
	}
	w.advance(11 * time.Second)
	w.expect(1, "Login failed.")
	w.drop(1)
	// Wrong passwords are throttled per directory and name, like local ones: the empty
	// password above was the first failure, so the fifth locks the name.
	for i := range 4 {
		id := vm.ConnID(10 + i)
		w.connect(id)
		w.line(id, "@dir")
		w.line(id, "ann")
		w.pass(id, "wrong")
		w.advance(11 * time.Second)
		w.expect(id, "Login failed.")
		w.drop(id)
	}
	calls := h.pwCalls
	w.connect(2)
	w.line(2, "@dir")
	w.line(2, "ann")
	w.pass(2, "annpw")
	w.advance(11 * time.Second)
	if got := w.take(2); !strings.Contains(got, "Too many failed attempts") || h.pwCalls != calls {
		t.Fatalf("a locked name still reached the directory: %q", got)
	}
	// Another name signs in, and the first sign-in makes its account.
	h.users["bob"] = "bobpw"
	w.connect(3)
	w.line(3, "@dir")
	w.line(3, "bob")
	w.pass(3, "bobpw")
	w.expect(3, "Account created")
}

func TestIdPBuilderCodeIsRefused(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg, h)
	write(t, w.dir, "world/probe.lua", `local P = {}
function P:go() idp_begin("corp", 1, self, "x") end
function P:x() end
return P`)
	err := w.rt.guard(func() error {
		return w.rt.L.DoString(`load_object("world/probe"):go()`)
	})
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("a builder file started a sign-in: %v", err)
	}
	if len(h.begun) != 0 {
		t.Fatal("the host was called")
	}
}

func operate(t *testing.T, w *world, h *idpHost, args ...string) string {
	t.Helper()
	h.opDone = false
	text, ready, err := w.rt.Operator(args)
	if err != nil {
		t.Fatal(err)
	}
	w.pump()
	if ready {
		return text
	}
	if !h.opDone {
		t.Fatalf("operator %v gave no result", args)
	}
	if !h.opOK {
		return "FAILED: " + h.opText
	}
	return h.opText
}

var opTempRE = regexp.MustCompile(`shown once\): (\S+)`)

func TestOperatorGrantMakesFirstAdminAndRecovers(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg, h)
	out := operate(t, w, h, "grant", "owner", "boss", "admin")
	m := opTempRE.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no temporary password: %q", out)
	}
	if w.role("owner", "boss") != "admin" {
		t.Fatal("the character is not an admin")
	}
	for k, v := range w.docs {
		if strings.Contains(v, m[1]) {
			t.Fatalf("the temporary password is stored in %s", k)
		}
	}
	if w.auditKinds() != 1 || !strings.Contains(w.docs[firstKey(w, "audit/")], `"by":"operator"`) {
		t.Fatalf("audit: %v", w.docs)
	}
	// A normal login works, after choosing a new password.
	w.connect(1)
	w.line(1, "owner")
	w.pass(1, m[1])
	w.expect(1, "reset your password")
	w.pass(1, pw)
	w.pass(1, pw)
	w.line(1, "boss")
	w.expect(1, "you are boss") // no second password: elevated_roles is empty by default
	w.drop(1)

	// Locked out: lock, then the operator unlocks and resets.
	k, _ := w.account("owner")
	w.docs[k] = strings.Replace(w.docs[k], `{`, `{"locked":true,"locked_by":"x",`, 1)
	if got := operate(t, w, h, "unlock", "owner"); !strings.Contains(got, "Unlocked") {
		t.Fatal(got)
	}
	if got := operate(t, w, h, "unlock", "owner"); !strings.HasPrefix(got, "FAILED") {
		t.Fatalf("unlocking twice: %q", got)
	}
	out = operate(t, w, h, "reset", "owner")
	if m = opTempRE.FindStringSubmatch(out); m == nil {
		t.Fatal(out)
	}
	w.connect(2)
	w.line(2, "owner")
	w.pass(2, m[1])
	w.expect(2, "reset your password")

	if got := operate(t, w, h, "list-admins"); !strings.Contains(got, "owner  boss (admin)") {
		t.Fatalf("list-admins: %q", got)
	}
	// A second character, then bad input.
	if got := operate(t, w, h, "grant", "owner", "second", "wizard"); !strings.Contains(got, "Granted") || w.role("owner", "second") != "wizard" {
		t.Fatalf("%q", got)
	}
	for _, args := range [][]string{{"grant", "owner", "boss2", "emperor"}, {"grant", "x", "y", "admin"}, {"grant", "newlogin", "second", "admin"}, {"reset", "nobody"}, {"nonsense"}, {}} {
		if got := operate(t, w, h, args...); strings.Contains(got, "Granted") || strings.Contains(got, "Temporary password") {
			t.Errorf("%v: %q", args, got)
		}
	}
}

func firstKey(w *world, prefix string) string {
	for k := range w.docs {
		if strings.HasPrefix(k, prefix) {
			return k
		}
	}
	return ""
}

func TestOperatorUnlinkLeavesTombstone(t *testing.T) {
	h := corpHost()
	w := newIdPWorld(t, idpCfg, h)
	// An account that only has the provider cannot lose it.
	w.connect(1)
	w.line(1, "@corp")
	w.line(1, "ext")
	w.drop(1)
	if got := operate(t, w, h, "unlink", "corp:sub-1", "corp"); !strings.Contains(got, "only way in") {
		t.Fatalf("%q", got)
	}
	// A password account that linked it can.
	w.register(2, "alice", "alice")
	w.drop(2)
	h.subject = "sub-2"
	w.connect(3)
	w.line(3, "alice")
	w.pass(3, pw)
	w.take(3)
	w.line(3, "link @corp")
	w.expect(3, "Linked.")
	w.drop(3)
	if got := operate(t, w, h, "unlink", "alice", "corp"); !strings.Contains(got, "Unlinked") {
		t.Fatalf("%q", got)
	}
	w.connect(4) // the identity is free again: signing in makes a new account
	w.line(4, "@corp")
	w.expect(4, "Account created")
}

func TestOperatorResultOutsideOperatorMode(t *testing.T) {
	w := newWorld(t, "", nil)
	err := w.rt.guard(func() error { return w.rt.L.DoString(`operator_result("x")`) })
	if err == nil || !strings.Contains(err.Error(), "not in operator mode") {
		t.Fatalf("%v", err)
	}
	err = w.rt.guard(func() error { return w.rt.L.DoString(`idp_begin("corp", 1, {}, "x")`) })
	if err == nil {
		t.Fatal("idp_begin worked with no providers")
	}
}
