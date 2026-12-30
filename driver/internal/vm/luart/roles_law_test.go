package luart

import (
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// RolesLaw drives /promote at random against a model. The cast is fixed: root registers first,
// so is the site owner; the rest are players. Whatever is typed, only an admin or a site owner changes a
// role, nobody changes their own, and every accepted change is audited once.
type RolesLaw struct {
	t     *testing.T
	w     *world
	roles map[string]string // the model: character -> role
	conn  map[string]int    // character -> connection id
	moves int               // accepted changes
	steps int
}

var rolesCast = []string{"root", "ann", "bob", "cyd"}

// spellings maps what a person may type to the role it means ("" is no role).
var rolesTyped = map[string]string{
	"player": "player", "moderator": "moderator", "wizard": "wizard", "arch wizard": "arch_wizard",
	"Arch-Wizard": "arch_wizard", "arch_wizard": "arch_wizard", "admin": "admin",
	"site owner": "site_owner", "SITE_OWNER": "site_owner", "site-owner": "site_owner",
	"": "", "bogus": "", "god": "", "site": "", "wizard wizard": "",
}

var rolesTypedKeys = func() []string {
	var k []string
	for s := range rolesTyped {
		k = append(k, s)
	}
	return k
}()

func (l *RolesLaw) Runs() int { return 25 }

func (l *RolesLaw) Given() error {
	l.w = newWorld(l.t, "reset_limit = 100000,", nil)
	for i, n := range rolesCast {
		l.w.register(vm.ConnID(i+1), n, n)
		l.w.take(vm.ConnID(i + 1))
	}
	l.roles = map[string]string{"root": "site_owner", "ann": "player", "bob": "player", "cyd": "player"}
	l.conn = map[string]int{"root": 1, "ann": 2, "bob": 3, "cyd": 4}
	return nil
}

func (l *RolesLaw) Actions() []lexlegis.ActionDef {
	names := append(append([]string{}, rolesCast...), "ghost")
	return []lexlegis.ActionDef{
		lexlegis.Action("promote", lexlegis.Inputs{
			lexlegis.In("actor", gen.Choice(rolesCast)), lexlegis.In("target", gen.Choice(names)),
			lexlegis.In("role", gen.Choice(rolesTypedKeys)),
		}, l.promote),
	}
}

func (l *RolesLaw) online(name string) bool { return l.w.open[vm.ConnID(l.conn[name])] }

func (l *RolesLaw) promote(actor, target, typed string) {
	w := l.w
	l.steps++
	if !l.online(actor) {
		w.enter(vm.ConnID(l.conn[actor]), actor, actor)
	}
	w.take(vm.ConnID(l.conn[actor]))
	w.line(vm.ConnID(l.conn[actor]), "/promote "+target+" "+typed)
	w.take(vm.ConnID(l.conn[actor]))

	want, known := rolesTyped[typed], l.roles[target] != ""
	if (l.roles[actor] == "site_owner" || l.roles[actor] == "admin") && known && want != "" && target != actor {
		if l.roles[target] != want { // setting the role someone has is a no-op, and not audited
			l.moves++
		}
		l.roles[target] = want
	}
	// Accepted changes against an online target must have kicked it (role changes need a new login).
	for _, n := range rolesCast {
		if got := w.role(n, n); got != l.roles[n] {
			panic("after /promote " + target + " " + typed + " by " + actor + ": " + n + " is " + got +
				", model says " + l.roles[n])
		}
	}
}

func (l *RolesLaw) Check(c *lexlegis.C) {
	n := 0
	for k, v := range l.w.docs {
		if strings.HasPrefix(k, "audit/") && strings.Contains(v, `"kind":"role"`) {
			n++
		}
	}
	c.Verify(n == l.moves, "%d role audits, %d accepted changes", n, l.moves)
	for _, name := range rolesCast {
		c.Verify(l.w.role(name, name) == l.roles[name], "%s is %q, model %q", name, l.w.role(name, name), l.roles[name])
	}
}

func TestRolesLaw(t *testing.T) {
	lexlegis.Run(t, func() *RolesLaw { return &RolesLaw{t: t} })
}
