// Package fake is a stand-in lib written in Go: a chat room. It lets the driver
// run before the interpreter exists, and it only uses the vm interfaces, like a
// real lib would.
package fake

import (
	"fmt"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type chat struct {
	host  vm.Host
	users map[vm.ConnID]struct{} // the "lib" keeps its own list of players
	beats int
}

// New is a vm.Factory.
func New(host vm.Host) (vm.Runtime, error) {
	return &chat{host: host, users: map[vm.ConnID]struct{}{}}, nil
}

func name(id vm.ConnID) string { return fmt.Sprintf("user%d", id) }

func (c *chat) say(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	for id := range c.users {
		c.host.Send(id, msg)
	}
}

func (c *chat) Connect(id vm.ConnID) error {
	c.users[id] = struct{}{}
	c.host.Send(id, fmt.Sprintf("Welcome, you are %s.\n", name(id)))
	c.say("* %s joined\n", name(id))
	return nil
}

func (c *chat) Input(id vm.ConnID, line string) error {
	c.say("%s: %s\n", name(id), line)
	return nil
}

func (c *chat) Disconnect(id vm.ConnID) error {
	delete(c.users, id)
	c.say("* %s left\n", name(id))
	return nil
}

func (c *chat) Heartbeat() error {
	c.beats++
	c.say("* tick %d\n", c.beats)
	return nil
}
