package store

import (
	"context"
	"slices"
	"strings"
	"sync"
)

// Memory is a Store that keeps everything in a map. For tests, and as the
// reference the contract tests compare the real backends against.
type Memory struct {
	mu sync.Mutex
	m  map[string][]byte
}

func NewMemory() *Memory { return &Memory{m: map[string][]byte{}} }

func (s *Memory) Save(_ context.Context, key string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = slices.Clone(data)
	return nil
}

func (s *Memory) Load(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.m[key]
	if !ok {
		return nil, ErrNotFound
	}
	return slices.Clone(d), nil
}

func (s *Memory) List(_ context.Context, prefix string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := []string{}
	for k := range s.m {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	if len(keys) > MaxList {
		return nil, ErrTooMany
	}
	slices.Sort(keys)
	return keys, nil
}

func (s *Memory) Close() error { return nil }
