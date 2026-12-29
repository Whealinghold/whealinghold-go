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
	b, err := os.ReadFile("../../lib/config/accounts.lua")
	if err != nil {
		t.Fatal(err)
	}
	const from = `multiplay = "characters"`
	if strings.Count(string(b), from) != 1 {
		t.Fatalf("lib/config/accounts.lua no longer has %s", from)
	}
	cfg := accDefaultCfg
	cfg.multiplay = "one"
	cfg.configSrc = strings.Replace(string(b), from, `multiplay = "one"`, 1)
	dir := accLib(t, cfg)
	lexlegis.Run(t, func() *AccountsOneLaw { return &AccountsOneLaw{AccountsLaw{dir: dir, cfg: cfg}} })
	accSeen(t, map[string]int64{"refusals": accTally.refusals.Load(), "takeovers": accTally.takeovers.Load()})
}
