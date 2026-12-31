package luart

import (
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// HelpLaw asks for random topics as each shipped role. Builder and driver topics are for roles that
// can build and nobody else; player topics are for everyone; whatever is typed, the reply never
// fails and never echoes a markup tag unescaped.
type HelpLaw struct {
	t  *testing.T
	rt *Runtime
	p  *lua.LTable
	n  int
}

var helpRoles = map[string]bool{ // role -> can build
	"player": false, "moderator": false, "wizard": true, "arch_wizard": true, "admin": true, "site_owner": true,
}
var helpRoleNames = []string{"player", "moderator", "wizard", "arch_wizard", "admin", "site_owner"}

var helpTopics = map[string]string{ // topic -> who may read it
	"commands": "player", "bugs": "player", "roles": "player", "brief": "player", "/Commands": "player",
	"box": "builder", "promote": "builder", "role-config": "builder", "menu": "builder", "staff": "builder",
	"markup": "builder", "efuns": "builder", "limits": "builder", "/BOX": "builder",
	"nonesuch": "none", "../../etc/passwd": "none", "{red}": "none", "{{": "none", "a/b": "none",
	"x x x": "none", strings.Repeat("z", 400): "none",
}
var helpTopicNames = func() []string {
	var k []string
	for s := range helpTopics {
		k = append(k, s)
	}
	return k
}()

func (l *HelpLaw) Runs() int { return 20 }

func (l *HelpLaw) Given() error {
	l.rt, l.p, _ = textRT(l.t, map[string]string{})
	return nil
}

func (l *HelpLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("help", lexlegis.Inputs{
			lexlegis.In("role", gen.Choice(helpRoleNames)), lexlegis.In("topic", gen.Choice(helpTopicNames)),
		}, func(role, topic string) {
			l.n++
			got := ask(l.t, l.rt, l.p, "help", role, topic)
			missing := strings.Contains(got, "There is no help on '")
			want := helpTopics[topic]
			if visible := want == "player" || want == "builder" && helpRoles[role]; visible == missing {
				panic(role + " asking " + topic + ": missing=" + boolStr(missing) + ", visible should be " + boolStr(visible))
			}
			for _, tag := range []string{"{red}", "{#"} {
				if strings.Contains(topic, tag) && missing && !strings.Contains(got, "{"+tag) {
					panic("unescaped tag echoed for " + topic + ": " + got)
				}
			}
		}),
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (l *HelpLaw) Check(c *lexlegis.C) { c.Verify(l.n >= 0, "asked %d", l.n) }

func TestHelpLaw(t *testing.T) {
	lexlegis.Run(t, func() *HelpLaw { return &HelpLaw{t: t} })
}
