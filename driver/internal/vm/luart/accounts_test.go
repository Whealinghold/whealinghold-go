package luart

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	lua "github.com/yuin/gopher-lua"
)

var cheap = secret.Params{Memory: 64, Time: 1, Threads: 1}

var fixedNow = time.Unix(1_700_000_000, 0)

// newAcct builds a runtime whose master source is body, with cheap hashing and a fixed clock.
func newAcct(t *testing.T, body string) (*Runtime, *recorder) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "master.lua", "local M = {}\n"+body+"\nreturn M")
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Argon2: cheap, Now: func() time.Time { return fixedNow }}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt, h
}

// base gives the master the applies it needs; out(...) records to h.sent[0].
const base = `
local function out(...) local t = {} for i = 1, select("#", ...) do t[#t+1] = tostring((select(i, ...))) end send(0, table.concat(t, ",") .. ";") end
M.out = out
function M:connect(id) end
function M:input(id, line) out("master-input", id, line) end
function M:disconnect(id) out("master-disc", id) end
function M:heartbeat() end
`

func TestSimpleEfuns(t *testing.T) {
	rt, h := newAcct(t, base+`
function M:connect(id)
  out(time(), digest("abc"), #random_secret(16), peer_address(id), peer_address(9))
  kick(id, "bye")
end`)
	h.peers = map[vm.ConnID]string{1: "203.0.113.5"}
	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
	want := "1700000000,ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad,32,203.0.113.5,nil;"
	if h.sent[0] != want {
		t.Errorf("got %q want %q", h.sent[0], want)
	}
	if len(h.kicked) != 1 || h.kicked[0] != "1:bye" {
		t.Errorf("kicked=%v", h.kicked)
	}
}

func TestSimpleEfunErrors(t *testing.T) {
	for _, src := range []string{`random_secret(7)`, `random_secret(65)`, `random_secret("x")`, `digest({})`, `bind_connection(1, "x")`, `bind_connection(1, 5)`} {
		rt, _ := newAcct(t, base+"function M:connect(id) "+src+" end")
		if err := rt.Connect(1); err == nil {
			t.Errorf("%s: no error", src)
		}
	}
}

func TestReadSecret(t *testing.T) {
	rt, h := newAcct(t, base+`
function M:connect(id) out("hidden", read_secret(id, "Password: ", self, "got")) end
function M:got(id, line) out("line", id, line) end`)
	if err := rt.Connect(4); err != nil {
		t.Fatal(err)
	}
	if h.prompts[0] != "Password: " || h.sent[0] != "hidden,true;" {
		t.Fatalf("prompts=%q sent=%q", h.prompts, h.sent[0])
	}
	if err := h.secretFn("s3cret"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(h.sent[0], "line,4,s3cret;") {
		t.Errorf("sent=%q", h.sent[0])
	}

	h.noHide = true
	h.sent[0] = ""
	rt.Connect(4)
	if h.sent[0] != "hidden,false;" {
		t.Errorf("noHide: %q", h.sent[0])
	}

	h.secretErr = errors.New("connection gone")
	if err := rt.Connect(4); err == nil || !strings.Contains(err.Error(), "connection gone") {
		t.Errorf("host error not raised: %v", err)
	}
}

func TestReadSecretBadArgs(t *testing.T) {
	for _, src := range []string{`read_secret(1, "p", self, "nope")`, `read_secret(1, "p", nil, "got")`} {
		rt, _ := newAcct(t, base+"function M:got() end function M:connect(id) "+src+" end")
		if err := rt.Connect(1); err == nil {
			t.Errorf("%s: no error", src)
		}
	}
}

func TestSecretMethodLookedUpLate(t *testing.T) {
	rt, h := newAcct(t, base+`
function M:connect(id) read_secret(id, "p", self, "got"); self.got = 1 end -- method gone before the line arrives
function M:got(id, line) end`)
	rt.Connect(1)
	if err := h.secretFn("x"); err == nil || !strings.Contains(err.Error(), "no longer has method") {
		t.Errorf("err=%v", err)
	}
}

func TestHashAndCheck(t *testing.T) {
	rt, h := newAcct(t, base+`
function M:connect(id) hash_password("hunter2", self, "hashed") end
function M:hashed(hash, err)
  out("hash", hash:match("^%$argon2id%$v=19%$m=64,t=1,p=1%$") ~= nil, err)
  self.hash = hash
  check_password("hunter2", hash, self, "checked")
  check_password("wrong", hash, self, "checked")
end
function M:checked(ok, rehash, err) out("check", ok, rehash, err) end`)
	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
	if h.sent[0] != "" {
		t.Fatalf("result delivered before flush: %q", h.sent[0])
	}
	for range 2 { // hashed, then its two checks
		if err := h.flush(); err != nil {
			t.Fatal(err)
		}
	}
	if want := "hash,true,nil;check,true,false,nil;check,false,false,nil;"; h.sent[0] != want {
		t.Errorf("got %q want %q", h.sent[0], want)
	}
}

func TestCheckRehash(t *testing.T) {
	hash, _ := secret.Hash("pw", secret.Params{Memory: 32, Time: 1, Threads: 1})
	rt, h := newAcct(t, base+`
function M:connect(id) check_password("pw", "`+hash+`", self, "checked") end
function M:checked(ok, rehash, err) out(ok, rehash, err) end`)
	rt.Connect(1)
	h.flush()
	if h.sent[0] != "true,true,nil;" {
		t.Errorf("got %q", h.sent[0])
	}
}

func TestCheckBadHash(t *testing.T) {
	rt, h := newAcct(t, base+`
function M:connect(id)
  check_password("pw", "not a hash", self, "checked")
  check_password("pw", "$argon2id$v=19$m=99999999,t=1,p=1$AAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAA", self, "checked")
end
function M:checked(ok, rehash, err) out(ok, rehash, err) end`)
	rt.Connect(1)
	h.flush()
	if want := "false,false,bad hash;false,false,bad hash;"; h.sent[0] != want {
		t.Errorf("got %q", h.sent[0])
	}
}

func TestPasswordArgErrors(t *testing.T) {
	long := strings.Repeat("a", 1025)
	for name, src := range map[string]string{
		"hash empty":      `hash_password("", self, "cb")`,
		"hash long":       `hash_password("` + long + `", self, "cb")`,
		"hash no method":  `hash_password("x", self, "nope")`,
		"hash not string": `hash_password(5, {}, "cb")`,
		"check empty":     `check_password("", "h", self, "cb")`,
		"check long":      `check_password("` + long + `", "h", self, "cb")`,
		"check long hash": `check_password("x", "` + long + `", self, "cb")`,
		"check no method": `check_password("x", "h", self, "nope")`,
	} {
		rt, h := newAcct(t, base+"function M:cb() end function M:connect(id) "+src+" end")
		err := rt.Connect(1)
		if err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), long) {
			t.Errorf("%s: error contains the secret", name)
		}
		if len(h.works) != 0 {
			t.Errorf("%s: work was queued", name)
		}
	}
}

func TestBusy(t *testing.T) {
	for _, src := range []string{`hash_password("pw", self, "cb")`, `check_password("pw", "h", self, "cb")`} {
		rt, h := newAcct(t, base+"function M:cb() end function M:connect(id) "+src+" end")
		h.workErr = errors.New("busy")
		err := rt.Connect(1)
		if err == nil || !strings.Contains(err.Error(), "busy") {
			t.Errorf("%s: err=%v", src, err)
		}
	}
}

func TestNoSecretInErrors(t *testing.T) {
	const pw = "sup3r-s3cret-pw"
	rt, h := newAcct(t, base+`
function M:connect(id)
  hash_password("`+pw+`", self, "hashed")
  check_password("`+pw+`", "garbage-hash", self, "checked")
end
function M:hashed(hash, err) error("boom " .. tostring(err)) end
function M:checked(ok, rehash, err) out(err) end`)
	rt.Connect(1)
	err := h.flush()
	if err == nil {
		t.Fatal("expected the hashed callback's error")
	}
	if strings.Contains(err.Error(), pw) || strings.Contains(h.sent[0], pw) {
		t.Errorf("secret leaked: %v %q", err, h.sent[0])
	}
}

// A hook that tries to start background work is refused, as for save and restore.
func TestHookRestriction(t *testing.T) {
	for _, call := range []string{
		`hash_password("pw", self, "cb")`,
		`check_password("pw", "h", self, "cb")`,
		`read_secret(1, "p", self, "cb")`,
	} {
		rt, h := newAcct(t, base+`
function M:cb() end
function M:valid_save(caller, key) `+call+` return true end
function M:connect(id) save_object("a/b", {}) end`)
		err := rt.Connect(1)
		if err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("%s: err=%v", call, err)
		}
		if len(h.works) != 0 || h.secretFn != nil {
			t.Errorf("%s: work started inside the hook", call)
		}
	}
}

// Efuns that do not start background work still work in a hook.
func TestHookAllowsTime(t *testing.T) {
	rt, _ := newAcct(t, base+`
function M:valid_save(caller, key) return time() == 1700000000 end
function M:connect(id) save_object("a/b", {}) end`)
	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
}

func TestLoginObject(t *testing.T) {
	rt, h := newAcct(t, base+`
function M:create() self.login = { input = function(s, line) out("login-input", line) end,
                                   disconnect = function(s) out("login-disc") end } end
function M:connect(id) if id == 1 then return self.login end end`)
	rt.Connect(1)
	rt.Connect(2) // master returns nothing: unbound
	rt.Input(1, "hi")
	rt.Input(2, "yo")
	rt.Disconnect(1)
	rt.Input(1, "again") // binding gone: master gets it
	rt.Disconnect(2)
	want := "login-input,hi;master-input,2,yo;login-disc;master-input,1,again;master-disc,2;"
	if h.sent[0] != want {
		t.Errorf("got  %q\nwant %q", h.sent[0], want)
	}
}

func TestBindConnection(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", "local M = {}\n"+base+`
function M:create() self.a, self.b = clone_object("a"), clone_object("b"); self.a.peer = self.b end
function M:connect(id) return self.a end`+"\nreturn M")
	write(t, dir, "a.lua", `local C = {}
function C:input(line) M_out("a", line); if line == "go" then bind_connection(1, self.peer) end end
return C`)
	write(t, dir, "b.lua", `local C = {}
function C:input(line) M_out("b", line); if line == "back" then bind_connection(1, nil) end end
function C:disconnect() M_out("b-disc") end
return C`)
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Argon2: cheap, Now: func() time.Time { return fixedNow }}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	rt.L.SetGlobal("M_out", rt.L.NewFunction(func(ls *lua.LState) int {
		var parts []string
		for i := 1; i <= ls.GetTop(); i++ {
			parts = append(parts, ls.ToStringMeta(ls.Get(i)).String())
		}
		h.sent[0] += strings.Join(parts, ",") + ";"
		return 0
	}))
	rt.Connect(1)
	for _, l := range []string{"x", "go", "y", "back", "z"} {
		rt.Input(1, l)
	}
	rt.Disconnect(1)
	want := "a,x;a,go;b,y;b,back;master-input,1,z;master-disc,1;"
	if h.sent[0] != want {
		t.Errorf("got  %q\nwant %q", h.sent[0], want)
	}
}

func TestLoginObjectErrors(t *testing.T) {
	rt, h := newAcct(t, base+`
function M:create() self.login = { input = function() error("bad input") end, disconnect = function() error("bad disc") end } end
function M:connect(id) return self.login end`)
	rt.Connect(1)
	if err := rt.Input(1, "x"); err == nil || !strings.Contains(err.Error(), "bad input") {
		t.Errorf("input: %v", err)
	}
	// The binding survives an input error, but not a failed disconnect.
	if err := rt.Disconnect(1); err == nil || !strings.Contains(err.Error(), "bad disc") {
		t.Errorf("disconnect: %v", err)
	}
	rt.Input(1, "after")
	if h.sent[0] != "master-input,1,after;" {
		t.Errorf("binding not removed after failed disconnect: %q", h.sent[0])
	}
}

func TestLoginObjectMissingMethod(t *testing.T) {
	rt, _ := newAcct(t, base+`function M:connect(id) return {} end`)
	rt.Connect(1)
	if err := rt.Input(1, "x"); err == nil {
		t.Error("no error for a login object without input()")
	}
	if err := rt.Disconnect(1); err == nil {
		t.Error("no error for a login object without disconnect()")
	}
}

// A master whose connect returns a non-table keeps the old behaviour.
func TestConnectNonTableReturn(t *testing.T) {
	rt, h := newAcct(t, base+`function M:connect(id) return "x" end`)
	rt.Connect(1)
	rt.Input(1, "a")
	if h.sent[0] != "master-input,1,a;" {
		t.Errorf("got %q", h.sent[0])
	}
}

func TestConnectErrors(t *testing.T) {
	rt, _ := newAcct(t, base+`function M:connect(id) error("no") end
function M:input() self.connect = 1 end`)
	if err := rt.Connect(1); err == nil {
		t.Error("connect error swallowed")
	}
	rt.Input(1, "x") // shadows connect with a non-function
	if err := rt.Connect(1); err == nil {
		t.Error("missing connect not reported")
	}
}

func TestTimeDefaultsToWallClock(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", "local M = {}\n"+base+"function M:connect(id) out(time()) end return M")
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir}, h)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	rt.Connect(1)
	if h.sent[0] == "0;" || h.sent[0] == "" {
		t.Errorf("time() = %q", h.sent[0])
	}
}
