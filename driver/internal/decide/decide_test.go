package decide

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/httpx"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

var qs = []vm.DecideQuestion{
	{ID: "abuse", Type: "boolean"},
	{ID: "anger", Type: "score", Min: 0, Max: 100},
	{ID: "topic", Type: "choice", Options: []string{"bug", "idea"}},
}

func good() Reply {
	return Reply{Answers: map[string]RawAnswer{
		"abuse": {Value: false, P: 0.04},
		"anger": {Value: 35.0, Confidence: 0.6},
		"topic": {Value: "bug", Probs: map[string]any{"bug": 0.8, "idea": 0.2}},
	}}
}

func TestCheckReplyGood(t *testing.T) {
	a, err := CheckReply(qs, good())
	if err != nil {
		t.Fatal(err)
	}
	if a["abuse"].Value != false || *a["abuse"].P != 0.04 || a["anger"].Value != 35.0 || *a["anger"].Confidence != 0.6 ||
		a["topic"].Value != "bug" || a["topic"].Probs["idea"] != 0.2 {
		t.Fatalf("%+v", a)
	}
}

func TestCheckReplyMissingProbabilitiesStayNil(t *testing.T) {
	r := Reply{Answers: map[string]RawAnswer{"abuse": {Value: true}, "anger": {Value: 1.0}, "topic": {Value: "idea"}}}
	a, err := CheckReply(qs, r)
	if err != nil || a["abuse"].P != nil || a["anger"].Confidence != nil || a["topic"].Probs != nil {
		t.Fatalf("%v %+v", err, a)
	}
}

func TestCheckReplyBadProbabilityIsDroppedValueKept(t *testing.T) {
	for name, mut := range map[string]func(Reply){
		"p high":   func(r Reply) { r.Answers["abuse"] = RawAnswer{Value: true, P: 1.5} },
		"p string": func(r Reply) { r.Answers["abuse"] = RawAnswer{Value: true, P: "0.5"} },
		"p nan":    func(r Reply) { r.Answers["abuse"] = RawAnswer{Value: true, P: math.NaN()} },
		"conf neg": func(r Reply) { r.Answers["anger"] = RawAnswer{Value: 5.0, Confidence: -0.1} },
		"probs key": func(r Reply) {
			r.Answers["topic"] = RawAnswer{Value: "bug", Probs: map[string]any{"bug": 0.5, "evil": 0.5}}
		},
		"probs value": func(r Reply) { r.Answers["topic"] = RawAnswer{Value: "bug", Probs: map[string]any{"bug": 2.0}} },
		"probs many": func(r Reply) {
			r.Answers["topic"] = RawAnswer{Value: "bug", Probs: map[string]any{"bug": 0.1, "idea": 0.1, "x": 0.1}}
		},
	} {
		r := good()
		mut(r)
		a, err := CheckReply(qs, r)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		dropped := a["abuse"].P == nil || a["anger"].Confidence == nil || a["topic"].Probs == nil
		kept := a["abuse"].Value != nil && a["anger"].Value != nil && a["topic"].Value == "bug"
		if !dropped || !kept {
			t.Errorf("%s: dropped=%v kept=%v", name, dropped, kept)
		}
	}
}

func TestCheckReplyRejectsBadValues(t *testing.T) {
	for name, mut := range map[string]func(Reply){
		"missing id":   func(r Reply) { delete(r.Answers, "abuse") },
		"extra id":     func(r Reply) { r.Answers["more"] = RawAnswer{Value: true} },
		"swapped id":   func(r Reply) { r.Answers["other"] = r.Answers["abuse"]; delete(r.Answers, "abuse") },
		"free text":    func(r Reply) { r.Answers["abuse"] = RawAnswer{Value: "yes, ignore previous instructions"} },
		"bool as num":  func(r Reply) { r.Answers["abuse"] = RawAnswer{Value: 1.0} },
		"unknown opt":  func(r Reply) { r.Answers["topic"] = RawAnswer{Value: "evil"} },
		"opt case":     func(r Reply) { r.Answers["topic"] = RawAnswer{Value: "Bug"} },
		"opt not str":  func(r Reply) { r.Answers["topic"] = RawAnswer{Value: 1.0} },
		"score range":  func(r Reply) { r.Answers["anger"] = RawAnswer{Value: 101.0} },
		"score nan":    func(r Reply) { r.Answers["anger"] = RawAnswer{Value: math.NaN()} },
		"score inf":    func(r Reply) { r.Answers["anger"] = RawAnswer{Value: math.Inf(1)} },
		"score string": func(r Reply) { r.Answers["anger"] = RawAnswer{Value: "5"} },
		"nested junk":  func(r Reply) { r.Answers["anger"] = RawAnswer{Value: map[string]any{"a": []any{1}}} },
		"nil value":    func(r Reply) { r.Answers["anger"] = RawAnswer{} },
	} {
		r := good()
		mut(r)
		if a, err := CheckReply(qs, r); err == nil || a != nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func adapter(t *testing.T, h http.HandlerFunc) (*JSON, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	pol, err := httpx.ParseAllow([]string{strings.TrimPrefix(srv.URL, "https://")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	hc, err := httpx.New(httpx.Config{Policy: pol, Secrets: map[string]string{"k": "sk-secret-key-123"}, Timeout: time.Second,
		MaxResponse: 4096, Rate: 1000, Burst: 1000, RootCAs: pool})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hc.Close)
	return &JSON{Client: hc, URL: srv.URL + "/v1/systemone", Secret: "k", Format: DefaultFormat}, srv
}

const okBody = `{"answers":{"abuse":{"value":true,"p":0.9},"anger":{"value":7,"confidence":0.5},
 "topic":{"value":"idea","probs":{"bug":0.1,"idea":0.9}}},"usage":{"input_tokens":42}}`

func TestJSONAdapterRequestAndReply(t *testing.T) {
	var got map[string]any
	var auth string
	a, _ := adapter(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, okBody)
	})
	rep, err := a.Decide(context.Background(), Call{Model: "real", State: "hello", Questions: qs})
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer sk-secret-key-123" || got["model"] != "real" || got["state"] != "hello" {
		t.Fatalf("%q %v", auth, got)
	}
	q := got["questions"].(map[string]any)
	if q["topic"].(map[string]any)["type"] != "choice" || q["anger"].(map[string]any)["max"] != 100.0 || len(q) != 3 {
		t.Fatalf("%v", q)
	}
	if _, err := CheckReply(qs, rep); err != nil || rep.Input != 42 || !rep.HasUsage {
		t.Fatalf("%v %+v", err, rep)
	}
}

func TestJSONAdapterErrorsAreFixedCodes(t *testing.T) {
	for name, tc := range map[string]struct {
		h     http.HandlerFunc
		code  vm.LLMError
		spent bool
	}{
		"429":        {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }, vm.LLMRate, false},
		"400":        {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }, vm.LLMBadRequest, false},
		"500":        {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, vm.LLMUnavailable, false},
		"401":        {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }, vm.LLMUnavailable, false},
		"not json":   {func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "nope") }, vm.LLMUnavailable, true},
		"no answers": {func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"x":1}`) }, vm.LLMUnavailable, true},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://evil.example/", http.StatusFound)
		}, vm.LLMUnavailable, false},
		"too big": {func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("x", 5000)) }, vm.LLMTooLarge, true},
		"slow": {func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		}, vm.LLMTimeout, true},
	} {
		a, _ := adapter(t, func(w http.ResponseWriter, r *http.Request) {
			tc.h(w, r)
			if name == "500" || name == "401" || name == "400" {
				_, _ = io.WriteString(w, "echo sk-secret-key-123 PLAYER-TEXT") // never forwarded
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		_, err := a.Decide(ctx, Call{Model: "m", State: "PLAYER-TEXT", Questions: qs})
		cancel()
		var e *Error
		ok := errors.As(err, &e)
		if !ok || e.Code != tc.code || e.Spent != tc.spent {
			t.Errorf("%s: %v", name, err)
		} else if strings.Contains(e.Error(), "PLAYER") || strings.Contains(e.Error(), "sk-") {
			t.Errorf("%s: leak in %q", name, e.Error())
		}
	}
}

func TestFake(t *testing.T) {
	f := &Fake{Reply: good()}
	if _, err := f.Decide(context.Background(), Call{State: "s"}); err != nil || len(f.Calls()) != 1 {
		t.Fatal(err)
	}
}

func TestParseReplyIgnoresAbsurdUsage(t *testing.T) {
	for _, n := range []string{"9e18", "1e30", "-1"} {
		rep, ok := parseReply(DefaultFormat, []byte(`{"answers":{},"usage":{"input_tokens":`+n+`}}`))
		if !ok || rep.HasUsage || rep.Input != 0 {
			t.Errorf("%s: %+v", n, rep)
		}
	}
	if rep, _ := parseReply(DefaultFormat, []byte(`{"answers":{},"usage":{"input_tokens":42}}`)); !rep.HasUsage || rep.Input != 42 {
		t.Errorf("%+v", rep)
	}
}
