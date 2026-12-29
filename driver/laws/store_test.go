package laws_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
)

// storeBase: through the Worker, any mix of saves and loads behaves like a map.
// A load always sees the saves queued before it, a key never saved is not
// found, and one key never disturbs another. The same law runs on each backend.
type storeBase struct {
	mk    func() (store.Store, error)
	st    store.Store
	w     *store.Worker
	model map[string]string
	bad   string
}

func (l *storeBase) Given() error {
	st, err := l.mk()
	if err != nil {
		return err
	}
	l.st, l.w, l.model, l.bad = st, store.NewWorker(st, 64, time.Second), map[string]string{}, ""
	return nil
}

func (l *storeBase) AfterRun() error {
	l.w.Close()
	return l.st.Close()
}

var storeKeys = []string{"player/ann", "player/bob", "board/news/1", "x"}

func (l *storeBase) Actions() []lexlegis.ActionDef {
	key := lexlegis.In("key", gen.Choice(storeKeys))
	return []lexlegis.ActionDef{
		lexlegis.Action("save", lexlegis.Inputs{key, lexlegis.In("n", gen.Int(0, 1000))}, func(k string, n int) error {
			v := `{"n":` + strconv.Itoa(n) + `}`
			l.model[k] = v
			return l.w.Save(k, []byte(v))
		}),
		lexlegis.Action("list", lexlegis.Inputs{lexlegis.In("prefix", gen.Choice([]string{"", "p", "player/", "board/", "x", "zz"}))}, func(prefix string) {
			got := make(chan []string, 1)
			if err := l.w.List(prefix, func(keys []string, err error) { got <- keys }); err != nil {
				l.bad = "list refused: " + err.Error()
				return
			}
			var want []string
			for k := range l.model {
				if strings.HasPrefix(k, prefix) {
					want = append(want, k)
				}
			}
			slices.Sort(want)
			if keys := <-got; !slices.Equal(keys, want) && !(len(keys) == 0 && len(want) == 0) {
				l.bad = fmt.Sprintf("List(%q) = %v, want %v", prefix, keys, want)
			}
		}),
		lexlegis.Action("load", lexlegis.Inputs{key}, func(k string) {
			type result struct {
				data []byte
				err  error
			}
			got := make(chan result, 1)
			if err := l.w.Load(k, func(d []byte, err error) { got <- result{d, err} }); err != nil {
				l.bad = "load refused: " + err.Error()
				return
			}
			r := <-got
			want, ok := l.model[k]
			switch {
			case !ok && !errors.Is(r.err, store.ErrNotFound):
				l.bad = k + ": expected not found, got " + string(r.data) + " " + fmt.Sprint(r.err)
			case ok && (r.err != nil || string(r.data) != want):
				l.bad = k + ": want " + want + ", got " + string(r.data) + " " + fmt.Sprint(r.err)
			}
		}),
	}
}

func (l *storeBase) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

type StoreMemoryLaw struct{ storeBase }
type StoreSQLiteLaw struct{ storeBase }
type StorePostgresLaw struct{ storeBase }

func TestStoreMemoryLaw(t *testing.T) {
	lexlegis.Run(t, func() *StoreMemoryLaw {
		return &StoreMemoryLaw{storeBase{mk: func() (store.Store, error) { return store.NewMemory(), nil }}}
	})
}

func TestStoreSQLiteLaw(t *testing.T) {
	dir := t.TempDir()
	n := 0
	lexlegis.Run(t, func() *StoreSQLiteLaw {
		return &StoreSQLiteLaw{storeBase{mk: func() (store.Store, error) {
			n++
			return store.OpenSQLite(context.Background(), filepath.Join(dir, "law"+strconv.Itoa(n)+".db"))
		}}}
	})
}

func (*StoreSQLiteLaw) Runs() int { return 25 } // every run makes a database file

// The same law on Postgres, one schema per run. It runs when TEST_POSTGRES_URL is set.
func TestStorePostgresLaw(t *testing.T) {
	base := os.Getenv("TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("TEST_POSTGRES_URL is not set")
	}
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var schemas []string
	t.Cleanup(func() {
		for _, s := range schemas {
			admin.Exec("DROP SCHEMA " + s + " CASCADE")
		}
	})
	n := 0
	lexlegis.Run(t, func() *StorePostgresLaw {
		return &StorePostgresLaw{storeBase{mk: func() (store.Store, error) {
			n++
			schema := fmt.Sprintf("law_%d_%d_%d", os.Getpid(), time.Now().UnixNano(), n)
			if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
				return nil, err
			}
			schemas = append(schemas, schema)
			u, err := url.Parse(base)
			if err != nil {
				return nil, err
			}
			q := u.Query()
			q.Set("search_path", schema)
			u.RawQuery = q.Encode()
			return store.OpenPostgres(context.Background(), u.String())
		}}}
	})
}

func (*StorePostgresLaw) Runs() int { return 15 } // every run makes a schema and migrates it
