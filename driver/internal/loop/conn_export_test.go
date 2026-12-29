package loop

import (
	"reflect"
	"unsafe"

	"github.com/Whealinghold/whealinghold-go/driver/internal/server"
)

// connClosed says whether c.Close was called. Conn keeps its done channel private,
// so read it through reflection (test only).
func connClosed(c *server.Conn) bool {
	f := reflect.ValueOf(c).Elem().FieldByName("done")
	ch := reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	x, ok := ch.TryRecv()
	return x.IsValid() && !ok // a receive that completes with ok=false means closed
}
