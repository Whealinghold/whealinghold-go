package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCheckKey(t *testing.T) {
	good := []string{"a", "player/ann", "board/news/12", "a_b-c", strings.Repeat("a", MaxKey)}
	bad := []string{"", "/", "a/", "/a", "a//b", "Player/ann", "a b", "a.b", "a\x00b", "é", "a/../b", strings.Repeat("a", MaxKey+1)}
	for _, k := range good {
		if err := CheckKey(k); err != nil {
			t.Errorf("%q should be fine: %v", k, err)
		}
	}
	for _, k := range bad {
		if CheckKey(k) == nil {
			t.Errorf("%q should be refused", k)
		}
	}
}

func TestCheckPrefix(t *testing.T) {
	for _, p := range []string{"", "a", "play", "player/", "a_b-c/", "//"} {
		if err := CheckPrefix(p); err != nil {
			t.Errorf("%q should be fine: %v", p, err)
		}
	}
	for _, p := range []string{"A", "a b", "a%", "a\\", "a.", "é", strings.Repeat("a", MaxKey+1)} {
		if CheckPrefix(p) == nil {
			t.Errorf("%q should be refused", p)
		}
	}
}

// contract is what every backend must do.
func contract(t *testing.T, s Store) {
	ctx := context.Background()
	if _, err := s.Load(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
	for _, d := range [][]byte{[]byte(`{"a":1}`), []byte(`{"a":2}`), []byte(`"ünïcode ⚔"`), {}} {
		if err := s.Save(ctx, "k", d); err != nil { // the second save replaces the first
			t.Fatal(err)
		}
		got, err := s.Load(ctx, "k")
		if err != nil || !bytes.Equal(got, d) {
			t.Fatalf("saved %q, loaded %q, %v", d, got, err)
		}
	}
	if err := s.Save(ctx, "other", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load(ctx, "k"); len(got) != 0 {
		t.Fatalf("saving another key changed k: %q", got)
	}

	// List: sorted, only keys that start with the prefix; "_" is not a wildcard.
	for _, k := range []string{"player/bob", "player/ann", "players", "a_b/x", "axb/x", "a-b/x"} {
		s.Save(ctx, k, []byte("1"))
	}
	for prefix, want := range map[string]string{
		"player/":    "player/ann player/bob",
		"player":     "player/ann player/bob players",
		"a_":         "a_b/x",
		"a":          "a-b/x a_b/x axb/x",
		"zzz":        "",
		"player/ann": "player/ann",
	} {
		got, err := s.List(ctx, prefix)
		if err != nil || strings.Join(got, " ") != want || got == nil {
			t.Errorf("List(%q) = %q, %v; want %q", prefix, got, err, want)
		}
	}
	if all, err := s.List(ctx, ""); err != nil || len(all) != 8 { // k, other and the six above
		t.Errorf("List(\"\") = %v, %v", all, err)
	}
}

func newSQLite(t *testing.T) *SQL {
	t.Helper()
	s, err := OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// newPostgres opens a store in a schema of its own, so tests do not see each other's
// rows. It skips unless TEST_POSTGRES_URL points at a Postgres to use (just test-postgres).
func newPostgres(t *testing.T) *SQL {
	t.Helper()
	base := os.Getenv("TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	schema := fmt.Sprintf("t_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE") })

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	s, err := OpenPostgres(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPostgres(t *testing.T) { contract(t, newPostgres(t)) }

// A database whose locale sorts "_" before "-" must still list keys in byte order.
func TestPostgresByteOrder(t *testing.T) {
	base := os.Getenv("TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	name := fmt.Sprintf("t_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name+" TEMPLATE template0 LOCALE_PROVIDER icu ICU_LOCALE 'en-US'"); err != nil {
		t.Skipf("this Postgres has no ICU locales: %v", err)
	}
	t.Cleanup(func() { admin.ExecContext(ctx, "DROP DATABASE "+name+" WITH (FORCE)") })

	u, _ := url.Parse(base)
	u.Path = "/" + name
	s, err := OpenPostgres(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, k := range []string{"a_b/x", "a-b/x", "axb/x"} {
		if err := s.Save(ctx, k, []byte("1")); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.List(ctx, "a")
	if want := "a-b/x a_b/x axb/x"; err != nil || strings.Join(got, " ") != want {
		t.Fatalf("List = %q, %v; want %q", got, err, want)
	}
}

// Opening waits while another driver holds the migration lock.
func TestPostgresMigrationLock(t *testing.T) {
	s := newPostgres(t)
	var schema string
	if err := s.db.QueryRow(`SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(os.Getenv("TEST_POSTGRES_URL"))
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrationLock); err != nil {
		t.Fatal(err)
	}
	opened := make(chan error, 1)
	go func() {
		o, err := OpenPostgres(ctx, u.String())
		if err == nil {
			o.Close()
		}
		opened <- err
	}()
	select {
	case err := <-opened:
		t.Fatalf("opened while the lock was held: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, migrationLock); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-opened:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after the lock was released")
	}
}

func TestMemory(t *testing.T) { contract(t, NewMemory()) }
func TestSQLite(t *testing.T) { contract(t, newSQLite(t)) }

func TestSQLiteSurvivesReopen(t *testing.T) {
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "t.db")
	s, err := OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, "player/ann", []byte(`{"xp":5}`)); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = OpenSQLite(ctx, path) // migrations run again and must change nothing
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Load(ctx, "player/ann")
	if err != nil || string(got) != `{"xp":5}` {
		t.Fatalf("after reopen: %q, %v", got, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM driver_migrations WHERE track = 'lib'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("lib migrations recorded %d times (want once), %v", n, err)
	}
}

func TestOpenURL(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "u.db"))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	for _, u := range []string{"", "mysql://x", "postgres://127.0.0.1:1/x", "sqlite"} {
		if _, err := Open(ctx, u); err == nil {
			t.Errorf("Open(%q) should fail", u)
		}
	}
}

func TestWorkerOrder(t *testing.T) {
	w := NewWorker(NewMemory(), 16, time.Second)
	defer w.Close()
	got := make(chan string, 1)
	// A load queued after a save sees it, however the goroutines are scheduled.
	for i := 0; i < 50; i++ {
		v := []byte{byte('a' + i%26)}
		if err := w.Save("k", v); err != nil {
			t.Fatal(err)
		}
		w.Load("k", func(d []byte, err error) { got <- string(d) })
		if s := <-got; s != string(v) {
			t.Fatalf("round %d: saved %q, loaded %q", i, v, s)
		}
	}
}

// slow blocks every Save until released, so the queue can be filled.
type slow struct {
	Store
	release chan struct{}
	mu      sync.Mutex
	saved   []string
}

func (s *slow) Save(ctx context.Context, key string, d []byte) error {
	<-s.release
	s.mu.Lock()
	s.saved = append(s.saved, key)
	s.mu.Unlock()
	return nil
}

func TestWorkerBusyAndDrain(t *testing.T) {
	s := &slow{Store: NewMemory(), release: make(chan struct{})}
	w := NewWorker(s, 2, time.Minute)

	// One job is taken by the goroutine (blocked in Save), two fill the queue.
	var queued int
	var err error
	for i := 0; i < 10 && err == nil; i++ {
		err = w.Save("k"+string(rune('a'+i)), []byte("x"))
		if err == nil {
			queued++
		}
	}
	if !errors.Is(err, ErrBusy) || queued < 2 || queued > 3 {
		t.Fatalf("queued %d, then %v; want 2-3 then ErrBusy", queued, err)
	}

	close(s.release)
	w.Close() // must finish every queued save
	if len(s.saved) != queued {
		t.Fatalf("drained %d of %d queued saves", len(s.saved), queued)
	}
	if err := w.Save("k", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("save after close: %v", err)
	}
	w.Close() // closing twice is fine
}

func TestWorkerList(t *testing.T) {
	w := NewWorker(NewMemory(), 16, time.Second)
	defer w.Close()
	for _, k := range []string{"a/2", "a/1", "b/1"} {
		w.Save(k, []byte("x"))
	}
	got := make(chan []string, 1)
	w.List("a/", func(keys []string, err error) { got <- keys }) // sees the saves before it
	if keys := <-got; strings.Join(keys, " ") != "a/1 a/2" {
		t.Fatalf("got %v", keys)
	}
	if err := w.List("A", func([]string, error) {}); err == nil {
		t.Error("bad prefix accepted")
	}
}

func TestWorkerRefuses(t *testing.T) {
	w := NewWorker(NewMemory(), 4, time.Second)
	defer w.Close()
	if err := w.Save("Bad Key", nil); err == nil {
		t.Error("bad key accepted")
	}
	if err := w.Save("k", make([]byte, MaxData+1)); !errors.Is(err, ErrTooBig) {
		t.Errorf("big value: %v", err)
	}
	if err := w.Load("a//b", func([]byte, error) {}); err == nil {
		t.Error("bad key accepted by Load")
	}
}

type failingStore struct{ Store }

func (failingStore) Save(context.Context, string, []byte) error { return errors.New("disk on fire") }

func TestWorkerSaveFailed(t *testing.T) {
	w := NewWorker(failingStore{NewMemory()}, 4, time.Second)
	got := make(chan string, 2)
	w.OnSaveFail(func(key string, err error) { got <- key + ": " + err.Error() })
	if err := w.Save("a/b", []byte("1")); err != nil {
		t.Fatal(err)
	}
	if v := <-got; v != "a/b: disk on fire" {
		t.Fatalf("got %q", v)
	}
	w.OnSaveFail(nil) // removed: a later failure is only logged
	w.Save("a/c", []byte("1"))
	w.Close()
	select {
	case v := <-got:
		t.Fatalf("handler ran after it was removed: %q", v)
	default:
	}
}
