package main

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"crypto/tls"

	"github.com/Whealinghold/whealinghold-go/driver/internal/config"
)

// listen must not leak the first listener when the TLS port is taken.
func TestListenClosesFirstWhenTLSFails(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer taken.Close()
	if _, err := listen(context.Background(), config.Config{Addr: "127.0.0.1:0", TLSAddr: taken.Addr().String()}, tlsCert(t)); err == nil {
		t.Fatal("listen accepted a TLS address that is in use")
	}
}

func TestNewLogger(t *testing.T) {
	if newLogger("json") == nil || newLogger("") == nil {
		t.Fatal("no logger")
	}
}

func tlsCert(*testing.T) tls.Certificate { return tls.Certificate{} }

// operate runs `wheal -db ... operator ARGS` in this process and returns the exit code,
// what it printed to standard output, and what it wrote to standard error.
func operate(t *testing.T, db string, args ...string) (code int, out, errOut string) {
	t.Helper()
	cfg, err := config.Load(append([]string{"-db", "sqlite:" + db, "-lib-dir", "../../../lib", "-operator-timeout", "20s", "operator"}, args...), func(string) string { return "" }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = wo, we
	code = run(cfg)
	os.Stdout, os.Stderr = oldOut, oldErr
	wo.Close()
	we.Close()
	ob, _ := io.ReadAll(ro)
	eb, _ := io.ReadAll(re)
	return code, string(ob), string(eb)
}

func TestOperatorCommand(t *testing.T) {
	db := filepath.Join(t.TempDir(), "w.db")
	code, out, errOut := operate(t, db, "grant", "owner", "boss", "admin")
	m := regexp.MustCompile(`shown once\): (\S+)`).FindStringSubmatch(out)
	if code != 0 || m == nil {
		t.Fatalf("grant: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if strings.Contains(errOut, m[1]) {
		t.Fatal("the temporary password reached the log")
	}
	// A second run sees what the first one saved.
	code, out, _ = operate(t, db, "list-admins")
	if code != 0 || !strings.Contains(out, "owner  boss (admin)") {
		t.Fatalf("list-admins: exit %d, %q", code, out)
	}
	code, out, errOut = operate(t, db, "reset", "owner")
	m2 := regexp.MustCompile(`shown once\): (\S+)`).FindStringSubmatch(out)
	if code != 0 || m2 == nil || m2[1] == m[1] || strings.Contains(errOut, m2[1]) {
		t.Fatalf("reset: exit %d, %q", code, out)
	}
	// Refusals and unknown commands give exit 1.
	for _, args := range [][]string{{"nonsense"}, {"reset", "nobody"}, {"grant", "x"}} {
		if code, _, _ := operate(t, db, args...); code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
	}
}

func TestOperatorTimeoutExitsOne(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "local M = {}\nfunction M:connect() end\nfunction M:input() end\nfunction M:disconnect() end\nfunction M:heartbeat() end\nfunction M:operator(a) end\nreturn M"
	if err := os.WriteFile(filepath.Join(lib, "master.lua"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load([]string{"-db", "sqlite:" + filepath.Join(dir, "w.db"), "-lib-dir", lib, "-operator-timeout", "1s", "operator", "x"}, func(string) string { return "" }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if code := run(cfg); code != 1 || time.Since(start) > 10*time.Second {
		t.Fatalf("exit %d after %v", code, time.Since(start))
	}
}
