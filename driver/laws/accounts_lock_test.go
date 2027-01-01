package laws_test

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// AccountsLockLaw: staff_lockout ("normal", "off", "address", one per run) and the
// admin /lock and /unlock. A staff account "root" (the first account, an admin who
// stays logged in on conn 9 and does the locking), a player "pat" and a name that
// does not exist ("ghost") are attacked and logged in to from three addresses. The
// model below is the documented rule; invariants are also checked on their own:
//   - an account locked by an admin never logs in until unlocked;
//   - "address": the owner from an address with no failures always logs in;
//   - "off": a staff name is never refused because of failures of its name;
//   - "normal": everything follows the ordinary per-name lockout;
//   - no typed password is in any output or any stored document.
type AccountsLockLaw struct {
	dirs  map[string]string
	mode  string
	h     *accHost
	names map[string]*accEnt
	pairs map[string]*accEnt
	peers map[string]*accEnt
	// locked by an admin
	locked map[string]bool
	inputs int
}

var accLockModes = []string{"normal", "off", "address"}
var accLockRun atomic.Int64
var accLockTally struct{ shadow, owner, adminRefused, lockedOut atomic.Int64 }

const accLockCfg = `return {
  roles = { player = {}, wizard = { "build" }, admin = { "build", "account.reset", "account.lock", "role.set" } },
  role_order = { "player", "wizard", "admin" },
  max_failures = 3, lockout_seconds = 60, reset_limit = 1000,
  staff_lockout = "%s",
}`

func (l *AccountsLockLaw) clock() int64 { return l.h.now.Unix() }

func (l *AccountsLockLaw) left(m map[string]*accEnt, key string) int64 {
	e := m[key]
	if e == nil || (l.clock()-e.last > 60 && l.clock() >= e.locked) {
		return 0
	}
	return max(e.locked-l.clock(), 0)
}

func (l *AccountsLockLaw) bump(m map[string]*accEnt, key string, limit int) {
	e := m[key]
	if e == nil || (l.clock()-e.last > 60 && l.clock() >= e.locked) {
		e = &accEnt{}
		m[key] = e
	}
	e.count++
	e.last = l.clock()
	if e.count >= limit {
		e.locked, e.count = l.clock()+60, 0
	}
}

func (l *AccountsLockLaw) Given() error {
	n := accLockRun.Add(1)
	l.mode = accLockModes[n%int64(len(accLockModes))]
	l.h = &accHost{
		now: time.Unix(1_700_000_000, 0), docs: map[string]string{}, buf: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]func(string) error{}, prompts: map[vm.ConnID]string{},
		open: map[vm.ConnID]bool{}, used: map[vm.ConnID]bool{}, disc: map[vm.ConnID]int{},
	}
	l.names, l.pairs, l.peers, l.locked = map[string]*accEnt{}, map[string]*accEnt{}, map[string]*accEnt{}, map[string]bool{}
	rt, err := luart.New(luart.Config{LibDir: l.dirs[l.mode], Master: "game/master", Argon2: secret.Params{Memory: 64, Time: 1, Threads: 1},
		Now: func() time.Time { return l.h.now }}, l.h)
	l.h.rt = rt
	if err != nil {
		return err
	}
	if err := l.h.pump(); err != nil {
		return err
	}
	// root stays logged in on conn 9; pat registers on conn 11 and leaves.
	for _, r := range []struct {
		id          vm.ConnID
		login, char string
		stay        bool
	}{{9, "root", "rooter", true}, {11, "pat", "patch", false}} {
		f := &flow{id: r.id}
		f.do(l.h.connect(r.id))
		for _, s := range []string{"new", r.login} {
			f.do(l.h.line(r.id, s))
		}
		f.do(l.h.pass(r.id, accGood1))
		f.do(l.h.pass(r.id, accGood1))
		f.do(l.h.line(r.id, r.char))
		if f.err == nil && !strings.Contains(l.h.take(r.id), "you are "+r.char) {
			f.fail("did not start playing")
		}
		if !r.stay {
			f.do(l.h.drop(r.id))
		}
		if f.err != nil {
			return f.err
		}
	}
	return nil
}

func (l *AccountsLockLaw) AfterRun() error {
	if l.h != nil && l.h.rt != nil {
		return l.h.rt.Close()
	}
	return nil
}

var accLockAddrConn = []vm.ConnID{1, 3, 5}

// attempt: one connection from address number a types who's name and a password.
func (l *AccountsLockLaw) attempt(a int, who string, correct bool) error {
	l.inputs++
	id := accLockAddrConn[a]
	addr := accAddr(id)
	staff := who == "root"
	pairKey := who + "|" + addr
	var nameLeft, shadow int64
	switch {
	case !staff || l.mode == "normal":
		nameLeft = l.left(l.names, who)
	case l.mode == "off":
		shadow = l.left(l.names, who)
	default:
		nameLeft = l.left(l.pairs, pairKey)
	}
	peerLeft := l.left(l.peers, addr)
	wait := max(nameLeft, peerLeft)
	typed := accWrong
	if correct {
		typed = accGood1
	}
	res := "bad"
	switch {
	case wait > 0:
		res = "locked"
	case shadow > 0 && (!correct || who == "ghost"):
		res, wait = "locked", shadow
	case correct && who != "ghost" && l.locked[who]:
		res = "refused"
	case correct && who != "ghost":
		res = "ok"
	}

	f := &flow{id: id}
	f.do(l.h.connect(id))
	f.do(l.h.line(id, who))
	f.do(l.h.pass(id, typed))
	switch res {
	case "ok":
		delete(l.names, who)
		delete(l.pairs, pairKey)
		if f.err == nil && !strings.Contains(l.h.buf[id], "Your characters") {
			f.fail("%s from %s: right password refused: %q (mode %s)", who, addr, l.h.buf[id], l.mode)
		}
		if l.mode == "off" && shadow > 0 {
			accLockTally.shadow.Add(1)
		}
		if l.mode == "address" && staff {
			for k, e := range l.pairs {
				if k != pairKey && e.locked > l.clock() {
					accLockTally.owner.Add(1)
					break
				}
			}
		}
	case "refused":
		accLockTally.adminRefused.Add(1)
		got := l.h.take(id)
		if f.err == nil && (!strings.Contains(got, "This account is locked. Ask an administrator.") || strings.Contains(got, "Your characters")) {
			f.fail("admin-locked %s: %q", who, got)
		}
	default:
		text := "Login failed."
		if res == "locked" {
			text = fmt.Sprintf("Too many failed attempts. Try again in %d minutes.", (wait+59)/60)
			accLockTally.lockedOut.Add(1)
		} else {
			if staff && l.mode == "address" {
				l.bump(l.pairs, pairKey, 3)
			} else {
				l.bump(l.names, who, 3)
			}
			l.bump(l.peers, addr, 12)
		}
		if f.err == nil && strings.Contains(l.h.buf[id], "Your characters") {
			f.fail("%s got in but the model says %s", who, res)
		}
		f.do(l.h.advance(10 * time.Second))
		got := l.h.take(id)
		if f.err == nil && !strings.Contains(got, text) {
			f.fail("%s from %s (mode %s): want %q in %q", who, addr, l.mode, text, got)
		}
		if f.err == nil && res == "bad" && strings.Contains(got, "locked") {
			f.fail("a failed login revealed a lock: %q", got)
		}
	}
	f.do(l.h.drop(id))
	return f.err
}

func (l *AccountsLockLaw) admin(line, want string) error {
	l.inputs++
	l.h.take(9)
	if err := l.h.line(9, line); err != nil {
		return err
	}
	if got := l.h.take(9); !strings.Contains(got, want) {
		return fmt.Errorf("%q: want %q in %q", line, want, got)
	}
	return nil
}

func (l *AccountsLockLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("attempt", lexlegis.Inputs{
			lexlegis.In("addr", gen.Int(0, 2)),
			lexlegis.In("who", gen.Choice([]string{"root", "root", "pat", "ghost"})),
			lexlegis.In("correct", gen.Bool()),
		}, l.attempt),
		// A burst of wrong passwords from one address, to reach the lockouts.
		lexlegis.Action("storm", lexlegis.Inputs{
			lexlegis.In("addr", gen.Int(0, 2)),
			lexlegis.In("who", gen.Choice([]string{"root", "root", "pat", "ghost"})),
			lexlegis.In("n", gen.Int(2, 5)),
		}, func(a int, who string, n int) error {
			for range n {
				if err := l.attempt(a, who, false); err != nil {
					return err
				}
			}
			return nil
		}),
		// A stranger locks the staff name from one address, then the owner logs in from another.
		// A fixed action so the case is reached on every run, not only on a lucky seed.
		lexlegis.Action("owner", lexlegis.Inputs{lexlegis.In("addr", gen.Int(0, 2))}, func(a int) error {
			for range 3 {
				if err := l.attempt(a, "root", false); err != nil {
					return err
				}
			}
			return l.attempt((a+1)%3, "root", true)
		}),
		// An admin-locked account is refused with the right password: wait out every throttle first,
		// so the refusal is reached on every run and not hidden behind a lockout.
		lexlegis.Action("refused", lexlegis.Inputs{lexlegis.In("addr", gen.Int(0, 2))}, func(a int) error {
			if err := l.h.advance(10 * time.Minute); err != nil {
				return err
			}
			if err := l.admin("/lock pat spam {red}", "Locked account 'pat'"); err != nil {
				return err
			}
			l.locked["pat"] = true
			return l.attempt(a, "pat", true)
		}),
		lexlegis.Action("lock", lexlegis.Inputs{}, func() error {
			if err := l.admin("/lock pat spam {red}", "Locked account 'pat'"); err != nil {
				return err
			}
			l.locked["pat"] = true
			return nil
		}),
		lexlegis.Action("unlock", lexlegis.Inputs{}, func() error {
			want := "not locked"
			if l.locked["pat"] {
				want = "Unlocked account 'pat'"
			}
			delete(l.locked, "pat")
			return l.admin("/unlock pat", want)
		}),
		lexlegis.Action("lockself", lexlegis.Inputs{}, func() error {
			return l.admin("/lock root", "cannot lock your own account")
		}),
		lexlegis.Action("wait", lexlegis.Inputs{lexlegis.In("secs", gen.Int(1, 130))}, func(secs int) error {
			return l.h.advance(time.Duration(secs) * time.Second)
		}),
	}
}

func (l *AccountsLockLaw) Check(c *lexlegis.C) {
	all := l.h.all.String()
	var stored strings.Builder
	for k, v := range l.h.docs {
		stored.WriteString(v)
		if strings.HasPrefix(k, "account/") && strings.Contains(v, `"login":"pat"`) {
			c.Verify(strings.Contains(v, `"locked":true`) == l.locked["pat"], "pat's stored lock flag differs from the model: %s", v)
		}
		if strings.HasPrefix(k, "account/") && strings.Contains(v, `"login":"root"`) {
			c.Verify(!strings.Contains(v, `"locked"`), "root was locked: %s", v)
		}
	}
	for _, pw := range []string{accGood1, accWrong} {
		c.Verify(!strings.Contains(all, pw), "a password was sent to a client")
		c.Verify(!strings.Contains(stored.String(), pw), "a password was stored in plain text")
	}
}

func (*AccountsLockLaw) Runs() int       { return 60 }
func (*AccountsLockLaw) MaxActions() int { return 24 }

func TestAccountsLockLaw(t *testing.T) {
	dirs := map[string]string{}
	for _, m := range accLockModes {
		dirs[m] = accLib(t, accCfg{configSrc: fmt.Sprintf(accLockCfg, m)})
	}
	reach(t, func() { lexlegis.Run(t, func() *AccountsLockLaw { return &AccountsLockLaw{dirs: dirs} }) }, func() bool {
		return accLockTally.shadow.Load() > 0 && accLockTally.owner.Load() > 0 && accLockTally.adminRefused.Load() > 0 && accLockTally.lockedOut.Load() > 0
	})
	accSeen(t, map[string]int64{"shadow logins (off)": accLockTally.shadow.Load(),
		"owner through (address)": accLockTally.owner.Load(), "admin refusals": accLockTally.adminRefused.Load(),
		"lockout replies": accLockTally.lockedOut.Load()})
}
