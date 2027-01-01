package luart

import (
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"runtime"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// textFile reports whether name is a text file read_text may read: a .txt or .md file with a name.
func textFile(name string) bool {
	base := name[strings.LastIndex(name, "/")+1:]
	return (strings.HasSuffix(base, ".txt") || strings.HasSuffix(base, ".md")) && base != ".txt" && base != ".md"
}

// readText reads a lib text file for read_text. why is "" on success.
func (r *Runtime) readText(name string) (text, why string) {
	// Check before Open: opening a FIFO blocks the whole VM until a writer shows up.
	if fi, err := r.root.Stat(name); err != nil || !fi.Mode().IsRegular() {
		return "", "not found"
	}
	f, err := r.root.Open(name) // also refuses symlinks that leave the lib
	if err != nil {
		return "", "not found"
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTextBytes+1))
	switch {
	case err != nil:
		return "", "not found"
	case len(b) > maxTextBytes:
		return "", "too big"
	}
	return string(b), ""
}

// Limits of the object model (doc/contracts/object-model.md).
const (
	maxTextBytes = 64 << 10 // read_text: largest file
	maxTextNames = 1000     // list_text: most names returned

	defaultMaxObjects  = 100000
	defaultMaxContents = 1024
	maxDepth           = 16  // containment depth
	maxNesting         = 16  // create/remove/prelude nested inside one apply
	maxCallOutsPerObj  = 256 // pending call_outs on one object
	maxCallOutsTotal   = 100000
)

// object returns the registered object for v, whether or not it is dead.
func (r *Runtime) object(v lua.LValue) (*lua.LTable, *objRec) {
	t, ok := v.(*lua.LTable)
	if !ok {
		return nil, nil
	}
	rec, ok := r.objs.get(t)
	if !ok {
		return nil, nil
	}
	return t, rec
}

// liveObject returns v's table and record if v is a registered object that is not dead.
func (r *Runtime) liveObject(v lua.LValue) (*lua.LTable, *objRec) {
	if t, rec := r.object(v); rec != nil && !rec.dead {
		return t, rec
	}
	return nil, nil
}

// isObject is the test toJSON uses to refuse handles.
func (r *Runtime) isObject(t *lua.LTable) bool { _, ok := r.objs.get(t); return ok }

// checkObject is the argument check of the efuns that need a live object.
func (r *Runtime) checkObject(ls *lua.LState, n int) (*lua.LTable, *objRec) {
	t, rec := r.liveObject(ls.Get(n))
	if rec == nil {
		ls.ArgError(n, "live object expected")
	}
	return t, rec
}

func (rec *objRec) name() string {
	if rec.blueprint {
		return rec.path
	}
	return fmt.Sprintf("%s#%d", rec.path, rec.serial)
}

// nested runs a call to lib code inside the current apply, under its deadline, at most
// maxNesting deep.
func (r *Runtime) nested(fn *lua.LFunction, nret int, args ...lua.LValue) error {
	if r.depth >= maxNesting {
		return fmt.Errorf("apply nesting too deep (%d)", maxNesting)
	}
	r.depth++
	defer func() { r.depth-- }()
	return r.L.CallByParam(lua.P{Fn: fn, NRet: nret, Protect: true}, args...)
}

// checkCap fails when making one more object would pass -max-objects. The count is soft:
// dropped clones leave it only after a cleanup, so at the cap it forces one collection
// (at most once a second) and counts again.
func (r *Runtime) checkCap() error {
	n, top := r.objs.count()
	if n >= r.maxObjects && time.Since(r.lastGC) >= time.Second {
		r.lastGC = time.Now()
		// A container's record goes in one cycle and what it held in the next: repeat while it helps.
		for range maxDepth + 1 {
			runtime.GC()
			time.Sleep(time.Millisecond) // cleanups run on their own goroutine
			before := n
			n, top = r.objs.count()
			if n >= before {
				break
			}
		}
	}
	if n >= r.maxObjects {
		r.objEvent("refused_objects", false)
		return fmt.Errorf("too many objects (%d); most are %s", r.maxObjects, top)
	}
	return nil
}

// make creates an object of program path: a clone, or the program's one blueprint.
func (r *Runtime) make(path string, blueprint bool) (*lua.LTable, error) {
	k := key(path)
	if r.master != nil && k == r.masterKey {
		return nil, fmt.Errorf("the master cannot be cloned")
	}
	if blueprint {
		if bp, ok := r.blueprints[k]; ok {
			if err := r.askClone(k); err != nil {
				return nil, err
			}
			return bp, nil
		}
		if r.bpLoading[k] {
			return nil, fmt.Errorf("blueprint cycle: %s -> %s", strings.Join(r.bpStack, " -> "), k)
		}
	}
	if err := r.askClone(k); err != nil {
		return nil, err
	}
	class, err := r.load(path)
	if err != nil {
		return nil, err
	}
	if err := r.checkCap(); err != nil {
		return nil, err
	}
	obj := r.L.NewTable()
	r.L.SetMetatable(obj, class)
	rec := r.objs.add(obj, k, callerFile(r.L)) // the file that called clone_object
	rec.blueprint = blueprint
	if blueprint {
		r.objEvent("blueprint", true)
	} else {
		r.objEvent("clone", true)
	}
	if r.master == nil && k == r.masterKey {
		r.master = obj // create() may save or list: the valid_* hooks need the master to exist
	}
	if blueprint {
		r.bpLoading[k] = true
		r.bpStack = append(r.bpStack, k)
		defer func() { delete(r.bpLoading, k); r.bpStack = r.bpStack[:len(r.bpStack)-1] }()
	}
	err = nil
	if create, ok := r.L.GetField(obj, "create").(*lua.LFunction); ok {
		err = r.nested(create, 0, obj)
	}
	if err == nil && rec.dead {
		err = fmt.Errorf("%s destructed itself in create()", rec.name())
	}
	if err != nil {
		if !rec.dead {
			r.teardown(obj, rec)
		}
		if r.master == obj {
			r.master = nil
		}
		return nil, err
	}
	if blueprint {
		r.blueprints[k] = obj
	}
	return obj, nil
}

// askClone asks the master's valid_clone(self, caller, path). No master yet, or no hook, means yes.
func (r *Runtime) askClone(path string) error {
	if r.master == nil {
		return nil
	}
	return r.checkAccess(r.L, "valid_clone", path, func(string) error { return nil })
}

// teardown unmakes an object in Go, calling no lib code, so it cannot fail half way:
// contents move to its environment (or to nowhere), it leaves its environment, its
// call_outs and connection are dropped, and it becomes a tombstone.
func (r *Runtime) teardown(obj *lua.LTable, rec *objRec) {
	env := rec.container()
	rec.detach(obj)
	for _, c := range rec.inv {
		c.r.setEnv(env)
		if env.t != nil {
			env.r.inv = append(env.r.inv, c) // not capped: the contents were already somewhere
		}
	}
	rec.inv = nil
	for h := range rec.calls {
		r.host.RemoveCallOut(h)
		delete(r.pending, h)
	}
	rec.calls = nil
	for id, o := range r.bound {
		if o == obj {
			delete(r.bound, id)
		}
	}
	if r.blueprints[rec.path] == obj {
		delete(r.blueprints, rec.path)
	}
	rec.dead, rec.dying = true, false
	var keys []lua.LValue
	obj.ForEach(func(k, _ lua.LValue) { keys = append(keys, k) })
	for _, k := range keys {
		obj.RawSet(k, lua.LNil)
	}
	r.L.SetMetatable(obj, r.tombstone())
	r.objs.uncount(rec)
	r.objEvent("destruct", true)
}

// tombstone is the metatable of a destructed object: any use fails loudly. Nothing
// depends on it for safety; the registry decides what is live.
func (r *Runtime) tombstone() *lua.LTable {
	if r.tomb != nil {
		return r.tomb
	}
	nameOf := func(ls *lua.LState) string {
		if _, rec := r.object(ls.Get(1)); rec != nil {
			return rec.name()
		}
		return "?"
	}
	deny := func(ls *lua.LState) int {
		ls.RaiseError("destructed object %s", nameOf(ls))
		return 0
	}
	mt := r.L.NewTable()
	mt.RawSetString("__index", r.L.NewFunction(deny))
	mt.RawSetString("__newindex", r.L.NewFunction(deny))
	mt.RawSetString("__tostring", r.L.NewFunction(func(ls *lua.LState) int {
		ls.Push(lua.LString("<destructed " + nameOf(ls) + ">"))
		return 1
	}))
	mt.RawSetString("__metatable", lua.LString("destructed")) // setmetatable refuses to change it
	r.tomb = mt
	return mt
}

// destruct is the destruct efun's work for a live, non-master object.
func (r *Runtime) destruct(ls *lua.LState, obj *lua.LTable, rec *objRec) {
	if err := r.checkAccess(ls, "valid_destruct", rec.name(), func(string) error { return nil }, obj); err != nil {
		ls.RaiseError("destruct: %s", err)
	}
	rec.dying = true
	if rm, ok := ls.GetField(obj, "remove").(*lua.LFunction); ok {
		if err := r.nested(rm, 0, obj); err != nil {
			slog.Error("lib error", "apply", "remove", "object", rec.name(), "err", err) // teardown goes on
		}
	}
	if !rec.dead {
		r.teardown(obj, rec)
	}
}

// height is the depth of obj's contents below it (0 for none).
func height(rec *objRec) int {
	h := 0
	for _, c := range rec.inv {
		h = max(h, 1+height(c.r))
	}
	return h
}

// depthOf is the number of containers above rec.
func depthOf(rec *objRec) int {
	n := 0
	for e := rec.container(); e.t != nil; e = e.r.container() {
		n++
	}
	return n
}

// move relinks obj into dest (nil for nowhere). It returns "" or the reason it cannot.
func (r *Runtime) move(obj *lua.LTable, rec *objRec, dest *lua.LTable, drec *objRec) string {
	if dest == rec.container().t {
		return ""
	}
	if dest != nil {
		for e := (member{dest, drec}); e.t != nil; e = e.r.container() {
			if e.t == obj {
				return "loop"
			}
		}
		switch {
		case drec.dying:
			return "dying"
		case len(drec.inv) >= r.maxContents:
			r.objEvent("refused_contents", false)
			return "full"
		case depthOf(drec)+1+height(rec) > maxDepth:
			return "deep"
		}
	}
	rec.detach(obj)
	if dest != nil {
		rec.setEnv(member{dest, drec})
		drec.inv = append(drec.inv, member{obj, rec})
	}
	return ""
}

// registerObjectEfuns adds the efuns of the object model.
func (r *Runtime) registerObjectEfuns(efuns map[string]lua.LGFunction) {
	// get_object(path): the program's one blueprint, made on first use.
	efuns["get_object"] = func(ls *lua.LState) int {
		obj, err := r.make(ls.CheckString(1), true)
		if err != nil {
			ls.RaiseError("%s", err)
		}
		ls.Push(obj)
		return 1
	}
	// clone_object(path): new object of a program; calls its create().
	efuns["clone_object"] = func(ls *lua.LState) int {
		obj, err := r.make(ls.CheckString(1), false)
		if err != nil {
			ls.RaiseError("%s", err)
		}
		ls.Push(obj)
		return 1
	}
	// find_object(path): the blueprint if it is loaded, else nil. Never loads.
	efuns["find_object"] = func(ls *lua.LState) int {
		if bp, ok := r.blueprints[key(ls.CheckString(1))]; ok {
			ls.Push(bp)
		} else {
			ls.Push(lua.LNil)
		}
		return 1
	}
	// objectp(x): true only for a registered object that is not destructed.
	efuns["objectp"] = func(ls *lua.LState) int {
		_, rec := r.liveObject(ls.Get(1))
		ls.Push(lua.LBool(rec != nil))
		return 1
	}
	// object_name(obj): "path" for a blueprint, "path#serial" for a clone.
	efuns["object_name"] = func(ls *lua.LState) int {
		_, rec := r.object(ls.Get(1))
		if rec == nil {
			ls.ArgError(1, "object expected")
		}
		ls.Push(lua.LString(rec.name()))
		return 1
	}
	r.registerFileEfuns(efuns)
	// destruct(obj): see doc/contracts/object-model.md.
	efuns["destruct"] = func(ls *lua.LState) int {
		obj, rec := r.object(ls.Get(1))
		switch {
		case rec == nil || rec.dead || rec.dying:
			ls.Push(lua.LFalse)
		case obj == r.master:
			ls.RaiseError("destruct: the master cannot be destructed")
		default:
			r.destruct(ls, obj, rec)
			ls.Push(lua.LTrue)
		}
		return 1
	}
	// environment(obj): the container, or nil.
	efuns["environment"] = func(ls *lua.LState) int {
		_, rec := r.checkObject(ls, 1)
		if e := rec.container(); e.t == nil {
			ls.Push(lua.LNil)
		} else {
			ls.Push(e.t)
		}
		return 1
	}
	// all_inventory(obj): a new array of the contents, in arrival order.
	efuns["all_inventory"] = func(ls *lua.LState) int {
		_, rec := r.checkObject(ls, 1)
		n := min(len(rec.inv), r.maxContents)
		out := ls.CreateTable(n, 0)
		for _, m := range rec.inv[:n] {
			out.Append(m.t)
		}
		ls.Push(out)
		return 1
	}
	// move_object(obj, dest): relink only, no applies run. Misuse raises; a state
	// that forbids the move returns false and a reason.
	efuns["move_object"] = func(ls *lua.LState) int {
		if r.inHook {
			ls.RaiseError("move_object: not allowed inside a valid_* hook")
		}
		obj, rec := r.checkObject(ls, 1)
		if obj == r.master {
			ls.ArgError(1, "the master cannot be moved")
		}
		var dest *lua.LTable
		var drec *objRec
		if ls.Get(2) != lua.LNil {
			dest, drec = r.checkObject(ls, 2)
		}
		if reason := r.move(obj, rec, dest, drec); reason != "" {
			ls.Push(lua.LFalse)
			ls.Push(lua.LString(reason))
			return 2
		}
		ls.Push(lua.LTrue)
		return 1
	}
}

// registerFileEfuns adds the efuns that look at the lib's own files.
func (r *Runtime) registerFileEfuns(efuns map[string]lua.LGFunction) {
	// has_program(path): whether the lib has a file for the program.
	efuns["has_program"] = func(ls *lua.LState) int {
		name := key(ls.CheckString(1)) + ".lua"
		fi, err := r.root.Stat(name)
		ls.Push(lua.LBool(fs.ValidPath(name) && err == nil && fi.Mode().IsRegular()))
		return 1
	}
	// read_text(path) and list_text(dir): read-only text files inside the lib (doc/contracts/efuns.md).
	efuns["read_text"] = func(ls *lua.LState) int {
		name := strings.TrimPrefix(ls.CheckString(1), "/")
		if !textFile(name) || !fs.ValidPath(name) {
			ls.RaiseError("read_text: bad path %q", name)
		}
		text, why := r.readText(name)
		if why != "" {
			ls.Push(lua.LNil)
			ls.Push(lua.LString(why))
			return 2
		}
		ls.Push(lua.LString(text))
		return 1
	}
	efuns["list_text"] = func(ls *lua.LState) int {
		dir := strings.TrimPrefix(ls.CheckString(1), "/")
		if !fs.ValidPath(dir) {
			ls.RaiseError("list_text: bad path %q", dir)
		}
		out := ls.NewTable()
		ents, _ := fs.ReadDir(r.root.FS(), dir) // a missing directory is an empty list
		for _, e := range ents {
			n := e.Name()
			if e.Type().IsRegular() && textFile(n) && out.Len() < maxTextNames {
				out.Append(lua.LString(n))
			}
		}
		ls.Push(out)
		return 1
	}
	// list_programs(dir): the .lua files directly in dir, without the extension.
	efuns["list_programs"] = func(ls *lua.LState) int {
		dir := strings.TrimPrefix(ls.CheckString(1), "/")
		if !fs.ValidPath(dir) {
			ls.RaiseError("list_programs: bad path %q", dir)
		}
		out := ls.NewTable()
		ents, _ := fs.ReadDir(r.root.FS(), dir) // a missing directory is an empty list
		for _, e := range ents {
			if n, ok := strings.CutSuffix(e.Name(), ".lua"); ok && n != "" && e.Type().IsRegular() && out.Len() < maxTextNames {
				out.Append(lua.LString(n))
			}
		}
		ls.Push(out)
		return 1
	}
	// list_dirs(dir): the directories directly in dir.
	efuns["list_dirs"] = func(ls *lua.LState) int {
		dir := strings.TrimPrefix(ls.CheckString(1), "/")
		if !fs.ValidPath(dir) {
			ls.RaiseError("list_dirs: bad path %q", dir)
		}
		out := ls.NewTable()
		ents, _ := fs.ReadDir(r.root.FS(), dir) // a missing directory is an empty list
		for _, e := range ents {
			if e.IsDir() && out.Len() < maxTextNames {
				out.Append(lua.LString(e.Name()))
			}
		}
		ls.Push(out)
		return 1
	}
}
