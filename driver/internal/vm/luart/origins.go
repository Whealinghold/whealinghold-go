package luart

import (
	"runtime"
	"sync"
	"weak"

	lua "github.com/yuin/gopher-lua"
)

type origin struct{ path, maker string }

// originSet is the table itself. The cleanup functions close over it and not over
// the Runtime: a cleanup that reached the Runtime would keep every object, and so
// the whole Lua state, alive after Close.
type originSet struct {
	mu sync.Mutex
	m  map[weak.Pointer[lua.LTable]]origin
}

// origins remembers which program each cloned object came from and which lib file
// cloned it. The lib cannot change it, and an entry goes away when its object is
// garbage collected.
type origins struct {
	once sync.Once
	s    *originSet
}

func (o *origins) init() *originSet {
	o.once.Do(func() { o.s = &originSet{m: map[weak.Pointer[lua.LTable]]origin{}} })
	return o.s
}

func (o *origins) set(t *lua.LTable, path, maker string) {
	s := o.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	wp := weak.Make(t)
	s.m[wp] = origin{path, maker}
	runtime.AddCleanup(t, func(wp weak.Pointer[lua.LTable]) {
		s.mu.Lock()
		delete(s.m, wp)
		s.mu.Unlock()
	}, wp)
}

func (o *origins) get(t *lua.LTable) (origin, bool) {
	s := o.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.m[weak.Make(t)]
	return p, ok
}
