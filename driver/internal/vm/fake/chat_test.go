package fake

import (
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

type recorder struct{ sent map[vm.ConnID]string }

func (r *recorder) Send(id vm.ConnID, text string)                                { r.sent[id] += text }
func (r *recorder) Option(vm.ConnID, string) (string, error)                      { return "", nil }
func (r *recorder) SetOption(vm.ConnID, string, string) error                     { return nil }
func (r *recorder) CallOut(vm.ConnID, time.Duration, func() error) (int64, error) { return 0, nil }
func (r *recorder) RemoveCallOut(int64) bool                                      { return false }
func (r *recorder) Save(string, []byte) error                                     { return nil }
func (r *recorder) Load(string, func([]byte, bool, error) error) error            { return nil }
func (r *recorder) List(string, func([]string, error) error) error                { return nil }
func (r *recorder) GMCP(vm.ConnID, string, string) (bool, error)                  { return false, nil }

func TestChat(t *testing.T) {
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, _ := New(h)

	rt.Connect(1)
	rt.Connect(2)
	rt.Input(1, "hi")
	rt.Disconnect(1)

	if !strings.Contains(h.sent[2], "user1: hi\n") || !strings.Contains(h.sent[2], "* user1 left\n") {
		t.Fatalf("user2 got %q", h.sent[2])
	}
	if strings.Contains(h.sent[1], "left") {
		t.Fatalf("a departed user must not hear about their own leaving: %q", h.sent[1])
	}
}

func (r *recorder) ReadSecret(vm.ConnID, string, func(string) error) (bool, error) { return false, nil }
func (r *recorder) Kick(vm.ConnID, string)                                         {}
func (r *recorder) PeerAddress(vm.ConnID) string                                   { return "" }
func (r *recorder) Shutdown(time.Duration) error                                   { return nil }
func (r *recorder) SetIdleTimeout(vm.ConnID, time.Duration) error                  { return nil }
func (r *recorder) Work(func() any, func(any) error) error                         { return nil }
