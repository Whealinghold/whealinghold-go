package luart

import (
	"fmt"
	"sort"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// maxHTTPBody keeps one request table from filling the lib's memory budget twice; the
// operator's -http-max-request is the real limit, checked by the client.
const maxHTTPBody = 4 << 20

func (r *Runtime) registerHTTPEfuns(efuns map[string]lua.LGFunction) {
	efuns["http_request"] = r.efunHTTPRequest
}

// efunHTTPRequest is http_request(request, obj, "method"). request is a table with
// url (a string, or {secret = "name"}), method (default "GET"), headers (name -> a
// string, or {secret = "name", prefix = "Bearer "}) and body (a string). Later
// obj:method(response) runs, response = {status, headers, body, err}: err is nil on
// success; on failure status is 0 and err a fixed sentence.
func (r *Runtime) efunHTTPRequest(ls *lua.LState) int {
	tbl, obj := ls.CheckTable(1), ls.CheckTable(2)
	method := checkMethod(ls, obj, 3)
	r.asyncOK(ls, "http_request")
	h, ok := r.host.(vm.HTTPHost)
	if !ok {
		ls.RaiseError("http_request: outbound http is not configured")
	}
	req := parseHTTPRequest(ls, tbl)
	req.Caller = callerFile(ls)
	err := h.HTTPRequest(req, func(res vm.HTTPResponse, err error) error {
		out := r.L.NewTable()
		out.RawSetString("status", lua.LNumber(res.Status))
		hdrs := r.L.NewTable()
		for k, v := range res.Headers {
			hdrs.RawSetString(k, lua.LString(v))
		}
		out.RawSetString("headers", hdrs)
		out.RawSetString("body", lua.LString(res.Body))
		if err != nil {
			out.RawSetString("err", lua.LString(err.Error()))
		}
		return r.callMethod("http_request", obj, method, out)
	})
	if err != nil {
		ls.RaiseError("http_request: %s", err)
	}
	return 0
}

// secretRef reads {secret = "name", prefix = "..."} or returns ok=false for other values.
func secretRef(ls *lua.LState, v lua.LValue, what string, allowPrefix bool) (name, prefix string, ok bool) {
	t, isTable := v.(*lua.LTable)
	if !isTable {
		return "", "", false
	}
	t.ForEach(func(k, val lua.LValue) {
		switch k.String() {
		case "secret":
			s, isStr := val.(lua.LString)
			if !isStr || s == "" {
				ls.ArgError(1, what+": secret must be a name")
			}
			name = string(s)
		case "prefix":
			s, isStr := val.(lua.LString)
			if !isStr || !allowPrefix {
				ls.ArgError(1, what+": bad field prefix")
			}
			prefix = string(s)
		default:
			ls.ArgError(1, fmt.Sprintf("%s: unknown field %q", what, k.String()))
		}
	})
	if name == "" {
		ls.ArgError(1, what+": a table needs secret = \"name\"")
	}
	return name, prefix, true
}

func parseHTTPRequest(ls *lua.LState, t *lua.LTable) vm.HTTPRequest {
	req := vm.HTTPRequest{Method: "GET"}
	t.ForEach(func(k, v lua.LValue) {
		key, _ := k.(lua.LString)
		switch string(key) {
		case "url":
			if s, ok := v.(lua.LString); ok {
				req.URL = string(s)
			} else if name, _, ok := secretRef(ls, v, "url", false); ok {
				req.URLSecret = name
			} else {
				ls.ArgError(1, "url must be a string or {secret = name}")
			}
		case "method":
			s, ok := v.(lua.LString)
			if !ok {
				ls.ArgError(1, "method must be a string")
			}
			req.Method = string(s)
		case "body":
			s, ok := v.(lua.LString)
			if !ok || len(s) > maxHTTPBody {
				ls.ArgError(1, "body must be a string")
			}
			req.Body = []byte(s)
		case "headers":
			ht, ok := v.(*lua.LTable)
			if !ok {
				ls.ArgError(1, "headers must be a table")
			}
			ht.ForEach(func(hk, hv lua.LValue) {
				name, ok := hk.(lua.LString)
				if !ok {
					ls.ArgError(1, "header names must be strings")
				}
				h := vm.HTTPHeader{Name: string(name)}
				if s, ok := hv.(lua.LString); ok {
					h.Value = string(s)
				} else if sn, prefix, ok := secretRef(ls, hv, "header", true); ok {
					h.Secret, h.Prefix = sn, prefix
				} else {
					ls.ArgError(1, "a header value must be a string or {secret = name}")
				}
				req.Headers = append(req.Headers, h)
			})
			sort.Slice(req.Headers, func(i, j int) bool { return req.Headers[i].Name < req.Headers[j].Name })
		default:
			ls.ArgError(1, fmt.Sprintf("unknown field %q", k.String()))
		}
	})
	return req
}
