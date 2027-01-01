package laws_test

import (
	"os"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
)

// AccountsOneLaw is AccountsLaw on a MUD with multiplay = "one": while one
// character of an account plays, another character of it is refused (and the
// connection closed), but logging in again as the same character is a takeover.
type AccountsOneLaw struct{ AccountsLaw }

func (*AccountsOneLaw) Runs() int       { return 40 }
func (*AccountsOneLaw) MaxActions() int { return 24 }

func TestAccountsOneLaw(t *testing.T) {
	b, err := os.ReadFile("../../lib/lode/defaults/accounts.lua")
	if err != nil {
		t.Fatal(err)
	}
	const from = `multiplay = "characters"`
	if strings.Count(string(b), from) != 1 {
		t.Fatalf("lib/lode/defaults/accounts.lua no longer has %s", from)
	}
	cfg := accDefaultCfg
	cfg.multiplay = "one"
	cfg.configSrc = strings.Replace(string(b), from, `multiplay = "one"`, 1)
	dir := accLib(t, cfg)
	accRefusalScenario(t, dir, cfg)
	// Deltas, so the scripted refusal and earlier tests cannot satisfy the guard.
	refusals, takeovers := accTally.refusals.Load(), accTally.takeovers.Load()
	reach(t, func() {
		lexlegis.Run(t, func() *AccountsOneLaw { return &AccountsOneLaw{AccountsLaw{dir: dir, cfg: cfg}} })
	}, func() bool {
		return accTally.refusals.Load() > refusals && accTally.takeovers.Load() > takeovers
	})
	accSeen(t, map[string]int64{"random refusals": accTally.refusals.Load() - refusals,
		"random takeovers": accTally.takeovers.Load() - takeovers})
}

// accRefusalScenario replays one refusal by hand (alice plays, then a second
// connection makes a new character of her account), so the refusal guard below
// holds on every seed and not only when the random search happens to reach it.
func accRefusalScenario(t *testing.T, dir string, cfg accCfg) {
	t.Helper()
	l := &AccountsOneLaw{AccountsLaw{dir: dir, cfg: cfg}}
	if err := l.Given(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := l.AfterRun(); err != nil {
			t.Error(err)
		}
	}()
	before := accTally.refusals.Load()
	if err := l.doRegister(1, "alice", "good1", true, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := l.doLogin(2, "alice", "right", 1, 1, false, "bobby"); err != nil {
		t.Fatal(err)
	}
	if accTally.refusals.Load() != before+1 {
		t.Fatal("the scripted second character was not refused")
	}
}
