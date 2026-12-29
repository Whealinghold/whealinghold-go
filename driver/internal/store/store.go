// Package store saves lib data that must survive a restart. See
// doc/driver/persistence.md and doc/adr/0002-persistence-backend.md.
//
// The lib never sees SQL. It sees keys and JSON documents. Store is the narrow
// interface the backends implement; Worker is how the game loop uses one
// without ever waiting for the database.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrNotFound = errors.New("store: key not found")
	ErrBusy     = errors.New("store: queue full, try again later")
	ErrClosed   = errors.New("store: closed")
	ErrTooBig   = errors.New("store: value too large")
	ErrTooMany  = errors.New("store: too many keys under that prefix, use a longer prefix")
)

// Limits on what the lib may store.
const (
	MaxKey  = 128     // bytes in a key
	MaxData = 1 << 20 // bytes in one saved document
	MaxList = 10000   // keys one List may return
)

// Store keeps documents by key. Every call takes a context with a timeout.
// Save replaces any earlier value (an upsert). Load returns ErrNotFound for a
// key that was never saved. Callers check keys with CheckKey first.
type Store interface {
	Save(ctx context.Context, key string, data []byte) error
	Load(ctx context.Context, key string) ([]byte, error)
	// List returns every key that starts with prefix, sorted, or ErrTooMany if
	// there are more than MaxList. An empty prefix lists all keys. Callers check
	// the prefix with CheckPrefix first.
	List(ctx context.Context, prefix string) ([]string, error)
	Close() error
}

// CheckKey reports whether key is acceptable: lower-case words made of a-z, 0-9,
// "_" and "-", joined by single "/" ("player/ann", "board/news/12"). Upper case
// is refused so "Player/Ann" and "player/ann" can never be two different keys
// that a policy treats as one. This is also why a policy can match on a prefix
// such as "player/" and trust it.
func CheckKey(key string) error {
	if key == "" || len(key) > MaxKey {
		return fmt.Errorf("key must be 1 to %d bytes", MaxKey)
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" {
			return fmt.Errorf("key %q has an empty part", key)
		}
		for _, r := range seg {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
				return fmt.Errorf("key %q: only a-z, 0-9, _ and - are allowed in a part", key)
			}
		}
	}
	return nil
}

// CheckPrefix reports whether prefix can start a key: it is empty, or made of
// the characters keys are made of, including "/". It may end in the middle of a
// word ("play") or after a "/" ("player/").
func CheckPrefix(prefix string) error {
	if len(prefix) > MaxKey {
		return fmt.Errorf("prefix must be at most %d bytes", MaxKey)
	}
	for _, r := range prefix {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '/') {
			return fmt.Errorf("prefix %q: only a-z, 0-9, _, - and / are allowed", prefix)
		}
	}
	return nil
}
