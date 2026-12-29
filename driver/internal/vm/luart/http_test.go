package luart

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// httpRec is the one test host with the optional HTTP side. It keeps the request and
// delivers a canned answer when flush runs, as the loop would.
type httpRec struct {
	*recorder
	reqs    []vm.HTTPRequest
	dones   []func(vm.HTTPResponse, error) error
	httpErr error
}

func (h *httpRec) HTTPRequest(r vm.HTTPRequest, done func(vm.HTTPResponse, error) error) error {
	if h.httpErr != nil {
		return h.httpErr
	}
	h.reqs, h.dones = append(h.reqs, r), append(h.dones, done)
	return nil
}

func newHTTPRT(t *testing.T, src string) (*Runtime, *httpRec) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "master.lua", masterWith(`
function M:cb(res)
  local keys = {}
  for k in pairs(res.headers) do keys[#keys+1] = k .. "=" .. res.headers[k] end
  table.sort(keys)
  self:say(res.status, res.body, tostring(res.err), table.concat(keys, ","))
end
`+src))
	h := &httpRec{recorder: &recorder{sent: map[vm.ConnID]string{}}}
	rt, err := New(Config{LibDir: dir, Timeout: time.Second}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt, h
}

func TestHTTPRequestEfun(t *testing.T) {
	rt, h := newHTTPRT(t, `function M:go() http_request({
  url = "https://api.example.com/x", method = "POST", body = "{}",
  headers = {["Content-Type"] = "application/json", Authorization = {secret = "tok", prefix = "Bearer "}},
}, self, "cb") end
function M:hook() http_request({url = {secret = "hook"}}, self, "cb") end`)
	if err := rt.Input(1, "go"); err != nil {
		t.Fatal(err)
	}
	if len(h.reqs) != 1 {
		t.Fatal("no request queued")
	}
	r := h.reqs[0]
	want := []vm.HTTPHeader{{Name: "Authorization", Secret: "tok", Prefix: "Bearer "}, {Name: "Content-Type", Value: "application/json"}}
	if r.Method != http.MethodPost || r.URL != "https://api.example.com/x" || string(r.Body) != "{}" || r.Caller != "master.lua" ||
		len(r.Headers) != 2 || r.Headers[0] != want[0] || r.Headers[1] != want[1] {
		t.Fatalf("%+v", r)
	}
	if h.sent[1] != "" {
		t.Fatal("callback ran before the response")
	}
	h.dones[0](vm.HTTPResponse{Status: 201, Headers: map[string]string{"content-type": "text/plain"}, Body: []byte("made")}, nil)
	if h.sent[1] != "201|made|nil|content-type=text/plain;" {
		t.Fatalf("got %q", h.sent[1])
	}

	h.sent[1] = ""
	if err := rt.Input(1, "hook"); err != nil || h.reqs[1].URLSecret != "hook" || h.reqs[1].URL != "" || h.reqs[1].Method != http.MethodGet {
		t.Fatalf("%v %+v", err, h.reqs[1])
	}
	h.dones[1](vm.HTTPResponse{}, errors.New("denied: host not allowed"))
	if h.sent[1] != "0||denied: host not allowed;" && !strings.HasPrefix(h.sent[1], "0||denied: host not allowed|") {
		t.Fatalf("got %q", h.sent[1])
	}
}

func TestHTTPRequestErrors(t *testing.T) {
	for name, body := range map[string]string{
		"not a table":    `http_request("https://x.test", self, "cb")`,
		"no method":      `http_request({url = "https://x.test"}, self, "nope")`,
		"unknown field":  `http_request({url = "https://x.test", header = {}}, self, "cb")`,
		"bad url type":   `http_request({url = 5}, self, "cb")`,
		"bad secret key": `http_request({url = {secret = "a", extra = 1}}, self, "cb")`,
		"empty secret":   `http_request({url = {secret = ""}}, self, "cb")`,
		"bare table":     `http_request({url = {}}, self, "cb")`,
		"header number":  `http_request({url = "https://x.test", headers = {A = 5}}, self, "cb")`,
		"body number":    `http_request({url = "https://x.test", body = 5}, self, "cb")`,
		"prefix on url":  `http_request({url = {secret = "a", prefix = "x"}}, self, "cb")`,
	} {
		rt, h := newHTTPRT(t, "function M:go() "+body+" end")
		if err := rt.Input(1, "go"); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if len(h.reqs) != 0 {
			t.Errorf("%s: queued", name)
		}
	}
	// the host refuses: busy, not configured
	rt, h := newHTTPRT(t, `function M:go() self:say(pcall(http_request, {url = "https://x.test"}, self, "cb")) end`)
	h.httpErr = errors.New("busy")
	if err := rt.Input(1, "go"); err != nil || !strings.Contains(h.sent[1], "busy") || strings.HasPrefix(h.sent[1], "true") {
		t.Fatalf("%v %q", err, h.sent[1])
	}
}

func TestHTTPRequestNotConfigured(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`function M:cb() end
function M:go() self:say(pcall(http_request, {url = "https://x.test"}, self, "cb")) end`)}, time.Second)
	if err := rt.Input(1, "go"); err != nil || !strings.Contains(h.sent[1], "outbound http is not configured") {
		t.Fatalf("%v %q", err, h.sent[1])
	}
}

func TestHTTPRequestRefusedInHook(t *testing.T) {
	rt, h := newHTTPRT(t, `function M:valid_save(caller, key) http_request({url = "https://x.test"}, self, "cb") return true end
function M:go() save_object("a/b", {}) end`)
	err := rt.Input(1, "go")
	if err == nil || !strings.Contains(err.Error(), "denied") || len(h.reqs) != 0 {
		t.Fatalf("%v %d", err, len(h.reqs))
	}
}
