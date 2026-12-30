package luart

import (
	"runtime"
	"slices"
	"sync"
	"weak"

	lua "github.com/yuin/gopher-lua"
)

// member is an object held in a container: its table and its record.
type member struct {
	t *lua.LTable
	r *objRec
}

// envLink is the link from an object up to its container. It is weak on purpose: contents
// are held strongly by their container (objRec.inv), so a strong link back up would make
// every container and every thing in it unreachable-but-alive forever. The cost: a container
// that no Lua code, blueprint, call_out or connection holds can be collected, and then its
// contents see no environment.
type envLink struct {
	t weak.Pointer[lua.LTable]
	r weak.Pointer[objRec]
}

// objRec is what the driver knows about one object. Lib code cannot change it.
// Only the game loop goroutine touches the fields; counted is guarded by objSet.mu.
type objRec struct {
	serial    int64
	path      string // program path
	maker     string // lib file whose code made it
	blueprint bool
	env       envLink  // the container, held weakly (see envLink)
	inv       []member // contents, in arrival order
	dying     bool     // destruct is running remove()
	dead      bool
	calls     map[int64]struct{} // pending call_out handles
	counted   bool               // still counted in objSet.live
}

// container is the live container, or the zero member when there is none (or it was collected).
func (rec *objRec) container() member {
	t, r := rec.env.t.Value(), rec.env.r.Value()
	if t == nil || r == nil {
		return member{}
	}
	return member{t, r}
}

func (rec *objRec) setEnv(m member) {
	if m.t == nil {
		rec.env = envLink{}
		return
	}
	rec.env = envLink{weak.Make(m.t), weak.Make(m.r)}
}

// objSet is the registry itself. The cleanup functions close over it and not over
// the Runtime: a cleanup that reached the Runtime would keep every object, and so
// the whole Lua state, alive after Close.
type objSet struct {
	mu     sync.Mutex
	m      map[weak.Pointer[lua.LTable]]*objRec
	live   int            // objects that are not dead and not collected
	byPath map[string]int // live, by program path
}

// objects is the object registry: which program each object came from, which lib
// file made it, and where it sits (doc/contracts/object-model.md). The map is weak, so a
// dropped clone with no pending call_out is garbage collected, and its
// entry and its share of the live count go with it. Containment edges (inv) are
// strong downwards only (a container holds its contents; see envLink), so an unreferenced
// container is collected together with what it holds.
type objects struct {
	once   sync.Once
	s      *objSet
	serial int64
}

func (o *objects) init() *objSet {
	o.once.Do(func() {
		o.s = &objSet{m: map[weak.Pointer[lua.LTable]]*objRec{}, byPath: map[string]int{}}
	})
	return o.s
}

// add registers t as a new object of program path.
func (o *objects) add(t *lua.LTable, path, maker string) *objRec {
	s := o.init()
	o.serial++
	rec := &objRec{serial: o.serial, path: path, maker: maker, counted: true}
	s.mu.Lock()
	defer s.mu.Unlock()
	wp := weak.Make(t)
	s.m[wp] = rec
	s.live++
	s.byPath[path]++
	runtime.AddCleanup(t, func(wp weak.Pointer[lua.LTable]) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if rec, ok := s.m[wp]; ok {
			s.uncount(rec)
			delete(s.m, wp)
		}
	}, wp)
	return rec
}

// uncount takes rec out of the live count, once. The caller holds s.mu.
func (s *objSet) uncount(rec *objRec) {
	if !rec.counted {
		return
	}
	rec.counted = false
	s.live--
	s.byPath[rec.path]--
	if s.byPath[rec.path] <= 0 {
		delete(s.byPath, rec.path)
	}
}

func (o *objects) get(t *lua.LTable) (*objRec, bool) {
	s := o.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.m[weak.Make(t)]
	return rec, ok
}

// clear drops every record. Close calls it: a record links its container and contents
// strongly, and the cleanup functions keep the registry alive, so without this a closed
// runtime that held a room with something in it would never be collected.
func (o *objects) clear() {
	s := o.init()
	s.mu.Lock()
	clear(s.m)
	s.mu.Unlock()
}

func (o *objects) uncount(rec *objRec) {
	s := o.init()
	s.mu.Lock()
	s.uncount(rec)
	s.mu.Unlock()
}

// liveCount is the live object count alone, cheap enough for a gauge.
func (o *objects) liveCount() int {
	s := o.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live
}

// count is the live object count and the program path with the most live objects.
func (o *objects) count() (n int, top string) {
	s := o.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	most := 0
	for p, c := range s.byPath {
		if c > most || (c == most && p < top) {
			most, top = c, p
		}
	}
	return s.live, top
}

// detach removes t from rec.env's inventory and clears the link.
func (rec *objRec) detach(t *lua.LTable) {
	if e := rec.container(); e.t != nil {
		e.r.inv = slices.DeleteFunc(e.r.inv, func(m member) bool { return m.t == t })
	}
	rec.env = envLink{}
}
