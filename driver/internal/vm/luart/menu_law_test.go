package luart

import (
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// MenuLaw drives two players through /pick and /nest menus with random answers, against a model of
// each player's stack of questions. While a question is open the next line is its answer and never
// a command; a stack always empties with enough cancels; one player's questions never reach the other.
type MenuLaw struct {
	t     *testing.T
	w     *world
	stack [2][]menuFrame // the model, one stack per player
	steps int
}

type menuFrame struct{ handler, title string }

var menuKeys = []string{"red", "green", "blue", "black"}

var menuAnswers = []string{
	"1", "2", "3", "4", "5", "0", "red", "GREEN", "r", "g", "b", "bl", "blu", "bla", "re", "q", "cancel",
	"?", "help", "h", "zzz", "", " 2 ", "/pick", "/nest", "say hi",
}

func (l *MenuLaw) Runs() int { return 25 }

func (l *MenuLaw) Given() error {
	l.w = modalWorld(l.t)
	return nil
}

func (l *MenuLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("drain", lexlegis.Inputs{lexlegis.In("who", gen.Int(0, 1))}, l.drain),
		lexlegis.Action("say", lexlegis.Inputs{
			lexlegis.In("who", gen.Int(0, 1)), lexlegis.In("line", gen.Choice(menuAnswers)),
		}, l.say),
		lexlegis.Action("open", lexlegis.Inputs{
			lexlegis.In("who", gen.Int(0, 1)), lexlegis.In("nest", gen.Bool()),
		}, func(who int, nest bool) {
			if nest {
				l.say(who, "/nest")
			} else {
				l.say(who, "/pick")
			}
		}),
	}
}

// match is the model of Menu:answer: a number, an exact key, or a unique key prefix.
func menuMatch(line string) (string, bool) {
	line = strings.ToLower(strings.TrimSpace(line))
	switch line {
	case "1", "2", "3", "4":
		return menuKeys[line[0]-'1'], true
	}
	var hit []string
	for _, k := range menuKeys {
		if k == line {
			return k, true
		}
		if line != "" && strings.HasPrefix(k, line) {
			hit = append(hit, k)
		}
	}
	if len(hit) == 1 {
		return hit[0], true
	}
	return "", false
}

func (l *MenuLaw) say(who int, line string) {
	l.steps++
	id, other := vm.ConnID(who+1), vm.ConnID(2-who)
	w := l.w
	w.take(1)
	w.take(2)
	w.line(id, line)
	got := w.take(id)
	if len(l.stack[who]) > 0 && strings.Contains(w.take(other), "Pick") {
		panic("a menu answer reached the other player: " + line)
	}
	st := &l.stack[who]
	expect := func(subs ...string) {
		for _, s := range subs {
			if !strings.Contains(got, s) {
				panic("after " + line + " want " + s + ", got " + got)
			}
		}
	}
	if len(*st) == 0 { // a normal command
		switch line {
		case "/pick":
			*st = append(*st, menuFrame{"picked", "Pick one"})
			expect("Pick one")
		case "/nest":
			*st = append(*st, menuFrame{"outer", "First"})
			expect("First")
		}
		return
	}
	top := (*st)[len(*st)-1]
	trim := strings.ToLower(strings.TrimSpace(line))
	switch trim {
	case "?", "h", "help", "":
		expect(top.title)
		return
	case "q", "cancel":
		*st = (*st)[:len(*st)-1]
		expect(top.handler + " nothing")
		return
	}
	key, ok := menuMatch(line)
	if !ok {
		expect("No such choice.")
		return
	}
	*st = (*st)[:len(*st)-1]
	expect(top.handler + " " + key)
	if top.handler == "outer" {
		*st = append(*st, menuFrame{"picked", "Second"})
		expect("Second")
	}
}

// drain cancels every question of a player. Enough cancels always free them, and then a menu opens.
func (l *MenuLaw) drain(who int) {
	for i := 0; i < 4 && len(l.stack[who]) > 0; i++ {
		l.say(who, "q")
	}
	if len(l.stack[who]) > 0 {
		panic("player is still asked after cancelling")
	}
	l.say(who, "/pick")
	l.say(who, "q")
}

func (l *MenuLaw) Check(c *lexlegis.C) {
	c.Verify(l.steps >= 0, "steps %d", l.steps) // the actions panic on any mismatch
}

func TestMenuLaw(t *testing.T) {
	lexlegis.Run(t, func() *MenuLaw { return &MenuLaw{t: t} })
}
