// Package metrics holds the driver's counters and serves them over HTTP: Prometheus
// text at /metrics and a liveness check at /healthz. The loop only does atomic adds
// and stores; the HTTP server runs on its own goroutines and reads them, so it can
// never block the game loop.
package metrics

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/hist"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
)

// Set is the counters the game loop and server update. Fields are atomics, so any
// goroutine may read them. Beat is the time of the loop's last heartbeat tick, in
// Unix nanoseconds; NewSet starts it at now so a fresh driver is healthy.
type Set struct {
	Conns       atomic.Int64 // gauge: clients connected now
	ConnsTotal  atomic.Int64 // clients that reached the game loop, valid_connect refusals included
	Events      atomic.Int64 // network events the loop handled
	Applies     atomic.Int64
	ApplyErrors atomic.Int64
	CallOuts    atomic.Int64 // gauge: pending call_outs
	WorkBusy    atomic.Int64 // Work calls refused because the pool queue was full
	HTTPCalls   atomic.Int64 // http_request calls that ran
	HTTPDenied  atomic.Int64 // ... refused by the host or address policy
	HTTPFailed  atomic.Int64 // ... that ended in any error, denied ones included
	FloodDrops  atomic.Int64 // clients disconnected for flooding
	IdleKicks   atomic.Int64
	BanRefusals atomic.Int64 // clients valid_connect refused
	Beat        atomic.Int64

	PerIPRefusals atomic.Int64 // clients refused at accept by the per-address limit
	SlowDrops     atomic.Int64 // clients dropped because their output buffer was full

	// Applies the runtime killed, by reason; they are also counted in ApplyErrors.
	AbortTimeout, AbortMemory, AbortHeap, AbortPanic atomic.Int64

	MCCPStarts    atomic.Int64 // MCCP2 sessions started
	OutPlain      atomic.Int64 // bytes written to sockets outside a compressed stream
	OutZlib       atomic.Int64 // bytes written to sockets inside MCCP2 streams (after compression)
	OutZlibRaw    atomic.Int64 // the same text before compression, so raw/zlib is the ratio
	InBytes       atomic.Int64 // bytes read from sockets
	MSSPRequests  atomic.Int64
	GMCPInOK      atomic.Int64 // client GMCP messages passed to the lib
	GMCPInDropped atomic.Int64 // ... refused for a bad package name or body
	GMCPOutOK     atomic.Int64 // lib GMCP messages queued to a client
	GMCPOutDrop   atomic.Int64 // ... not sent: client did not ask for the package, or was dropped

	HTTPInFlight   atomic.Int64 // gauge: outbound requests being made now
	HTTPRejectRate atomic.Int64 // calls refused by the per-host rate limit
	HTTPRejectConc atomic.Int64 // ... by the concurrency cap
	HTTPRejectQ    atomic.Int64 // ... because the wait queue was full
	HTTPDur        *hist.H      // seconds per outbound call, denied and failed ones included

	EventsQueue atomic.Int64 // gauge: network events waiting for the loop
	EventsCap   atomic.Int64 // capacity of that queue
	LogWarn     atomic.Int64 // log records at WARN
	LogError    atomic.Int64 // log records at ERROR and above

	// Loop and apply latency.
	LoopIter      *hist.H // seconds the loop spent on one wake-up (not waiting)
	InputDur      *hist.H // seconds of one player-input apply
	ApplyKinds    *Vec    // applies by kind
	ApplyKindErrs *Vec    // failed applies by kind

	// Sessions.
	Disconnects  *Vec    // clients gone, by reason
	SessionDur   *hist.H // seconds a client stayed connected
	NoInputConns atomic.Int64
	Clients      *Vec // what clients negotiated: colour, utf8, reader, gmcp, eor
	Transports   *Vec // connections by transport: plain or tls
	NegTimeouts  atomic.Int64
	TLSFails     atomic.Int64

	// Backlogs and limits.
	WorkQueue, WorkCap, LoadedQueue, LoadedCap, HTTPQueue, HTTPQueueCap atomic.Int64 // gauges
	WorkDur                                                             *hist.H
	EventBlocks                                                         atomic.Int64 // events a reader had to wait to hand over
	Limits                                                              *Vec         // refusals by limit
	CallOutsRun                                                         atomic.Int64
	CallOutLate                                                         *hist.H // seconds a call_out ran after it was due
	OutMessages                                                         atomic.Int64
	OutQueueMax, OutQueueCap                                            atomic.Int64 // gauges, sampled each heartbeat

	// Object model.
	Objects    atomic.Int64 // gauge: live objects
	ObjectsCap atomic.Int64
	ObjEvents  *Vec
	HTTPByHost *Vec // outbound calls by host and outcome class

	// LLM access (llm_complete).
	LLMCalls                                                        *Vec         // by alias and outcome
	LLMTokens                                                       *Vec         // by alias and kind (prompt, completion)
	LLMPurpose                                                      *Vec         // by purpose and outcome
	LLMDur                                                          *hist.H      // seconds per call that reached the gateway
	LLMInFlight, LLMQueue, LLMQueueCap, LLMBudgetUsed, LLMBudgetCap atomic.Int64 // gauges
	LLMUpstream                                                     *Vec         // gateway or provider failures by api (llm, decide), alias and kind
	LLMFlushFails                                                   atomic.Int64 // failed writes of the daily usage totals
	// System One decisions (decide).
	DecideCalls, DecideInput                    *Vec         // by alias and outcome; by alias
	DecideDur                                   *hist.H      // seconds per call that reached the provider
	DecideInFlight, DecideQueue, DecideQueueCap atomic.Int64 // gauges

	// External identity (idp_*).
	IdPFlows    *Vec         // by provider and outcome (ok, denied, expired, timeout, unavailable)
	IdPLDAP     *Vec         // LDAP binds by outcome
	IdPRequests *Vec         // outbound provider requests by provider, step and class
	IdPRejected *Vec         // calls refused by our own limits, by reason (cap, ip_cap, rate)
	IdPActive   atomic.Int64 // gauge: flows and binds in progress

	LibLoadedAt atomic.Int64
	LibName     string
	Lib         *LibMetrics

	Start int64 // Unix seconds the driver started
	// StopAt is when a countdown ends, in Unix nanoseconds; 0 means no stop is under way.
	StopAt atomic.Int64
	// Loading is true while the lib loads. /healthz allows it for LoadGrace (a slow load is not a stall) and /readyz refuses it.
	Loading atomic.Bool
}

func NewSet() *Set {
	fast := []float64{0.0001, 0.0005, 0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1}
	s := &Set{Start: time.Now().Unix(), HTTPDur: hist.New(0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
		LoopIter: hist.New(fast...), InputDur: hist.New(fast...), WorkDur: hist.New(0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5),
		CallOutLate: hist.New(0.001, 0.01, 0.05, 0.1, 0.5, 1, 5, 30),
		SessionDur:  hist.New(1, 10, 60, 300, 900, 3600, 14400, 86400),
		ApplyKinds:  NewVec("apply"), ApplyKindErrs: NewVec("apply"), Disconnects: NewVec("reason"),
		Clients: NewVec("colour", "utf8", "reader", "gmcp", "eor"), Transports: NewVec("transport"),
		Limits: NewVec("limit"), ObjEvents: NewVec("event"), HTTPByHost: NewVec("host", "class"),
		LLMCalls: NewVec("alias", "outcome"), LLMTokens: NewVec("alias", "kind"), LLMPurpose: NewVec("purpose", "outcome"),
		LLMUpstream: NewVec("api", "alias", "kind"), LLMDur: hist.New(0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30, 60),
		DecideCalls: NewVec("alias", "outcome"), DecideInput: NewVec("alias"), DecideDur: hist.New(0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 5),
		IdPFlows: NewVec("provider", "outcome"), IdPLDAP: NewVec("outcome"), IdPRequests: NewVec("provider", "step", "class"), IdPRejected: NewVec("reason"), Lib: &LibMetrics{}}
	s.Beat.Store(time.Now().UnixNano())
	s.LibLoadedAt.Store(time.Now().Unix())
	return s
}

// Abort counts an apply the runtime killed. reason is "timeout", "memory", "heap" or "panic".
func (s *Set) Abort(reason string) {
	switch reason {
	case "timeout":
		s.AbortTimeout.Add(1)
	case "memory":
		s.AbortMemory.Add(1)
	case "heap":
		s.AbortHeap.Add(1)
	case "panic":
		s.AbortPanic.Add(1)
	}
}

// Sources are the other places figures come from. Any may be nil.
type Sources struct {
	Set     *Set
	Stats   *applystats.Stats
	Store   *store.Worker
	Tracker interface {
		Dropped() int64
		Failed() int64
	} // the error reporter's drop and send-failure counts
	// Heartbeat is the loop's tick; /healthz fails when Beat is older than 3 ticks.
	Heartbeat time.Duration
	Version   string // the driver version, for wheal_build_info
	HeapLimit int64  // bytes, for wheal_heap_limit_bytes; 0 omits it
}

// LoadGrace is how long /healthz tolerates a lib load; past it a hung load is unhealthy.
const LoadGrace = 2 * time.Minute

// Healthy reports whether the loop ticked recently, and how long ago. While the lib
// loads the loop is not ticking yet, so it is healthy for up to LoadGrace since the last beat.
func (s Sources) Healthy(now time.Time) (bool, time.Duration) {
	age := now.Sub(time.Unix(0, s.Set.Beat.Load()))
	return (s.Set.Loading.Load() && age <= LoadGrace) || age <= 3*s.Heartbeat, age
}

// Ready reports whether to route traffic here, and why not. Unlike Healthy it is
// false while the lib loads, while a shutdown countdown runs, and when the store queue is full.
func (s Sources) Ready() (ready bool, why string) {
	switch {
	case s.Set.Loading.Load():
		return false, "loading the lib"
	case s.Set.StopAt.Load() != 0:
		return false, "shutting down"
	case s.Store != nil && s.Store.Cap() > 0 && s.Store.Depth() >= s.Store.Cap():
		return false, "store queue full"
	}
	return true, ""
}

func esc(s string) string {
	// Prometheus label values must be valid UTF-8; one bad byte makes a scraper reject the whole scrape.
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(strings.ToValidUTF8(s, "\uFFFD"))
}

// Write renders the Prometheus text exposition. Every label has a fixed set of
// values (reason, op, level, direction, outcome, compressed, version, go_version)
// except apply, whose values applystats bounds to MaxKeys+1.
func (s Sources) Write(w io.Writer) {
	head := func(name, typ, help string) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
	}
	m := func(name, typ, help string, v any) {
		head(name, typ, help)
		fmt.Fprintf(w, "%s %v\n", name, v)
	}
	// lm writes one metric with a fixed label name and a list of (value, count) pairs.
	type lv struct {
		val string
		n   int64
	}
	lm := func(name, typ, help, label string, rows ...lv) {
		head(name, typ, help)
		for _, r := range rows {
			fmt.Fprintf(w, "%s{%s=\"%s\"} %d\n", name, label, r.val, r.n)
		}
	}
	c, g := "counter", "gauge"
	set := s.Set
	head("wheal_build_info", g, "Driver version and Go version; the value is always 1.")
	fmt.Fprintf(w, "wheal_build_info{version=\"%s\",go_version=\"%s\"} 1\n", esc(s.Version), esc(runtime.Version()))
	m("wheal_start_time_seconds", g, "Unix time the driver started.", set.Start)
	stopping, left := 0, 0.0
	if at := set.StopAt.Load(); at != 0 {
		stopping, left = 1, max(0, time.Until(time.Unix(0, at)).Seconds())
	}
	m("wheal_shutting_down", g, "1 while a shutdown countdown runs.", stopping)
	m("wheal_shutdown_remaining_seconds", g, "Seconds left in the shutdown countdown, 0 when none runs.", left)
	m("wheal_connections", g, "Clients connected now.", set.Conns.Load())
	m("wheal_connections_total", c, "Clients that reached the game loop, including those valid_connect refused. Per-address limit refusals never reach it; see wheal_refused_connections_total.", set.ConnsTotal.Load())
	m("wheal_events_total", c, "Network events handled by the game loop.", set.Events.Load())
	m("wheal_events_queue_depth", g, "Network events waiting for the game loop.", set.EventsQueue.Load())
	m("wheal_events_queue_capacity", g, "How many network events may wait for the game loop.", set.EventsCap.Load())
	m("wheal_applies_total", c, "Lib applies run.", set.Applies.Load())
	m("wheal_apply_errors_total", c, "Lib applies that failed, for any reason.", set.ApplyErrors.Load())
	lm("wheal_apply_aborts_total", c, "Lib applies the runtime stopped, by reason; they are also in wheal_apply_errors_total.", "reason",
		lv{"timeout", set.AbortTimeout.Load()}, lv{"memory", set.AbortMemory.Load()}, lv{"heap", set.AbortHeap.Load()}, lv{"panic", set.AbortPanic.Load()})
	if s.Stats != nil {
		m("wheal_slow_applies_total", c, "Lib applies slower than -slow-apply.", s.Stats.Slow())
		head("wheal_apply_duration_seconds", "histogram", "How long lib applies took, all applies together.")
		s.Stats.Durations().Write(w, "wheal_apply_duration_seconds", "")
		snap := s.Stats.Snapshot()
		sort.Slice(snap, func(i, j int) bool { return snap[i].Key < snap[j].Key }) // stable series order between scrapes
		head("wheal_apply_seconds_total", c, "Time spent in lib applies, by lib file and function.")
		for _, e := range snap {
			fmt.Fprintf(w, "wheal_apply_seconds_total{apply=\"%s\"} %g\n", esc(e.Key), e.Total.Seconds())
		}
		head("wheal_apply_calls_total", c, "Lib applies run, by lib file and function.")
		for _, e := range snap {
			fmt.Fprintf(w, "wheal_apply_calls_total{apply=\"%s\"} %d\n", esc(e.Key), e.Count)
		}
	}
	if s.Store != nil {
		m("wheal_save_queue_depth", g, "Store jobs waiting.", s.Store.Depth())
		m("wheal_save_failures_total", c, "Saves that failed in the database; the data was lost.", s.Store.Failed())
		m("wheal_load_failures_total", c, "Loads and lists that failed in the database, not counting missing keys.", s.Store.LoadFailed())
		m("wheal_store_busy_total", c, "Store calls refused because the queue was full.", s.Store.Busy())
		head("wheal_store_duration_seconds", "histogram", "How long database calls took, by operation.")
		for _, op := range []store.Op{store.OpSave, store.OpLoad, store.OpList} {
			s.Store.Durations(op).Write(w, "wheal_store_duration_seconds", `op="`+op.String()+`"`)
		}
		m("wheal_store_queue_capacity", g, "How many store jobs may wait.", s.Store.Cap())
		head("wheal_store_wait_seconds", "histogram", "How long store jobs waited in the queue before running.")
		s.Store.Wait().Write(w, "wheal_store_wait_seconds", "")
		m("wheal_save_bytes_total", c, "Bytes of data handed to saves.", s.Store.SavedBytes())
		head("wheal_store_timeouts_total", c, "Store calls that hit the call timeout, by operation; a save timeout is also a save failure.")
		for _, op := range []store.Op{store.OpSave, store.OpLoad, store.OpList} {
			fmt.Fprintf(w, "wheal_store_timeouts_total{op=\"%s\"} %d\n", op, s.Store.Timeouts(op))
		}
	}
	head("wheal_applies_by_kind_total", c, "Lib applies run, by kind (connect, input, disconnect, heartbeat, call_out, store, secret, gmcp, resize, shutdown).")
	set.ApplyKinds.write(w, "wheal_applies_by_kind_total")
	head("wheal_apply_errors_by_kind_total", c, "Lib applies that failed, by kind.")
	set.ApplyKindErrs.write(w, "wheal_apply_errors_by_kind_total")
	head("wheal_loop_iteration_seconds", "histogram", "How long the game loop spent on one wake-up, not counting the wait. Its upper tail is the lag players feel.")
	set.LoopIter.Write(w, "wheal_loop_iteration_seconds", "")
	head("wheal_input_apply_seconds", "histogram", "How long one player command took in the lib.")
	set.InputDur.Write(w, "wheal_input_apply_seconds", "")
	head("wheal_disconnects_total", c, "Clients gone, by reason: client (they left or the link broke), idle, flood, slow, kick (the lib), shutdown.")
	set.Disconnects.write(w, "wheal_disconnects_total")
	head("wheal_session_duration_seconds", "histogram", "How long clients stayed connected, observed when they leave.")
	set.SessionDur.Write(w, "wheal_session_duration_seconds", "")
	m("wheal_connections_no_input_total", c, "Clients that left without typing a line (port scanners, probes, abandoned logins).", set.NoInputConns.Load())
	head("wheal_client_terminals_total", c, "Clients by what they negotiated at connect: colour, utf8, reader, gmcp, eor.")
	set.Clients.write(w, "wheal_client_terminals_total")
	head("wheal_connections_by_transport_total", c, "Clients that reached the game loop, by transport: plain or tls.")
	set.Transports.write(w, "wheal_connections_by_transport_total")
	m("wheal_negotiation_timeouts_total", c, "Clients that never finished telnet negotiation in time (raw sockets and dead peers included).", set.NegTimeouts.Load())
	m("wheal_tls_handshake_failures_total", c, "TLS handshakes that failed, usually a client that does not trust the certificate.", set.TLSFails.Load())
	m("wheal_work_queue_depth", g, "Work jobs waiting for the pool.", set.WorkQueue.Load())
	m("wheal_work_queue_capacity", g, "How many Work jobs may wait.", set.WorkCap.Load())
	head("wheal_work_duration_seconds", "histogram", "How long a Work job (password hashing) took on the pool.")
	set.WorkDur.Write(w, "wheal_work_duration_seconds", "")
	m("wheal_loaded_queue_depth", g, "Finished store, work and http results waiting for the loop to run them as applies.", set.LoadedQueue.Load())
	m("wheal_loaded_queue_capacity", g, "How many such results may wait.", set.LoadedCap.Load())
	m("wheal_http_queue_depth", g, "Outbound http_request calls waiting for a worker.", set.HTTPQueue.Load())
	m("wheal_http_queue_capacity", g, "How many may wait.", set.HTTPQueueCap.Load())
	m("wheal_event_queue_blocks_total", c, "Times a connection reader found the loop's event queue full and had to wait; a sign the loop is behind.", set.EventBlocks.Load())
	m("wheal_call_outs_run_total", c, "call_outs that ran.", set.CallOutsRun.Load())
	head("wheal_call_out_lateness_seconds", "histogram", "How long after its due time a call_out ran; it grows when the loop is starved.")
	set.CallOutLate.Write(w, "wheal_call_out_lateness_seconds", "")
	m("wheal_output_messages_total", c, "Text messages the lib queued to clients (send and prompt).", set.OutMessages.Load())
	m("wheal_output_queue_max", g, "Longest client output queue at the last heartbeat; at the capacity a client is dropped as slow.", set.OutQueueMax.Load())
	m("wheal_output_queue_capacity", g, "Output queue size per client.", set.OutQueueCap.Load())
	head("wheal_limit_hits_total", c, "Requests refused because a limit was reached, by limit.")
	set.Limits.write(w, "wheal_limit_hits_total")
	if s.Store != nil {
		fmt.Fprintf(w, "wheal_limit_hits_total{limit=\"store_queue\"} %d\n", s.Store.Busy())
	}
	m("wheal_objects", g, "Live lib objects.", set.Objects.Load())
	m("wheal_objects_limit", g, "The -max-objects setting.", set.ObjectsCap.Load())
	head("wheal_object_events_total", c, "Object model events: blueprint, clone, destruct, program_load, reload_ok, reload_error.")
	set.ObjEvents.write(w, "wheal_object_events_total")
	head("wheal_http_calls_total", c, "Outbound http_request calls by host and outcome class (2xx, 3xx, 4xx, 5xx, error, denied; denied calls have host \"-\").")
	set.HTTPByHost.write(w, "wheal_http_calls_total")
	head("wheal_llm_calls_total", c, "llm_complete calls by alias and outcome (ok, or a code from contracts/llm.md; alias \"-\" for calls refused before an alias was known).")
	set.LLMCalls.write(w, "wheal_llm_calls_total")
	head("wheal_llm_purpose_total", c, "llm_complete calls by the lib's purpose label and outcome.")
	set.LLMPurpose.write(w, "wheal_llm_purpose_total")
	head("wheal_llm_tokens_total", c, "Tokens the gateway reported, by alias and kind (prompt, completion).")
	set.LLMTokens.write(w, "wheal_llm_tokens_total")
	m("wheal_llm_in_flight", g, "llm_complete calls being made now.", set.LLMInFlight.Load())
	m("wheal_llm_queue_depth", g, "Admitted llm_complete calls waiting for a worker.", set.LLMQueue.Load())
	m("wheal_llm_queue_capacity", g, "How many may wait.", set.LLMQueueCap.Load())
	m("wheal_llm_budget_used_tokens", g, "Tokens spent or reserved today (UTC), all aliases, llm_complete and decide together.", set.LLMBudgetUsed.Load())
	m("wheal_llm_budget_tokens", g, "The daily token budget.", set.LLMBudgetCap.Load())
	head("wheal_llm_call_duration_seconds", "histogram", "How long llm_complete calls took at the gateway.")
	set.LLMDur.Write(w, "wheal_llm_call_duration_seconds", "")
	head("wheal_llm_upstream_errors_total", c, "Gateway or provider failures below the outcome code, by api (llm, decide), alias and kind (transport, status_4xx, status_5xx, bad_reply). A 4xx is usually a bad key or model; 5xx is the provider.")
	set.LLMUpstream.write(w, "wheal_llm_upstream_errors_total")
	m("wheal_llm_usage_flush_failures_total", c, "Failed writes of the daily token totals to the database. They are retried every second; a rising count means the budget is not being persisted.", set.LLMFlushFails.Load())
	head("wheal_decide_calls_total", c, "decide calls by alias and outcome (ok, or a code from contracts/decide.md; alias \"-\" for calls refused before an alias was known).")
	set.DecideCalls.write(w, "wheal_decide_calls_total")
	head("wheal_decide_input_tokens_total", c, "Input tokens the decide provider reported, by alias.")
	set.DecideInput.write(w, "wheal_decide_input_tokens_total")
	m("wheal_decide_in_flight", g, "decide calls being made now.", set.DecideInFlight.Load())
	m("wheal_decide_queue_depth", g, "Admitted decide calls waiting for a worker.", set.DecideQueue.Load())
	m("wheal_decide_queue_capacity", g, "How many may wait.", set.DecideQueueCap.Load())
	head("wheal_decide_call_duration_seconds", "histogram", "How long decide calls took at the provider.")
	set.DecideDur.Write(w, "wheal_decide_call_duration_seconds", "")
	head("wheal_idp_flows_total", c, "External identity sign-ins by provider and outcome (ok, denied, expired, timeout, unavailable).")
	set.IdPFlows.write(w, "wheal_idp_flows_total")
	head("wheal_idp_requests_total", c, "Outbound requests to identity providers by provider, step (discovery, device, token, jwks) and class (2xx, 3xx, 4xx, 5xx, error, blocked).")
	set.IdPRequests.write(w, "wheal_idp_requests_total")
	head("wheal_idp_ldap_binds_total", c, "LDAP password checks by outcome.")
	set.IdPLDAP.write(w, "wheal_idp_ldap_binds_total")
	head("wheal_idp_rejected_total", c, "idp_* calls refused by the driver's own limits, by reason (cap, ip_cap, rate).")
	set.IdPRejected.write(w, "wheal_idp_rejected_total")
	m("wheal_idp_flows_active", g, "Sign-ins and LDAP checks in progress.", set.IdPActive.Load())
	head("wheal_lib_info", g, "The lib that is loaded; the value is always 1.")
	fmt.Fprintf(w, "wheal_lib_info{lib=\"%s\"} 1\n", esc(set.LibName))
	m("wheal_lib_loaded_timestamp_seconds", g, "Unix time the lib finished loading; mark deploys with it.", set.LibLoadedAt.Load())
	set.Lib.write(w)
	m("wheal_work_busy_total", c, "Work calls refused because the pool queue was full.", set.WorkBusy.Load())
	m("wheal_http_requests_total", c, "Outbound http_request calls that ran.", set.HTTPCalls.Load())
	m("wheal_http_denied_total", c, "Outbound http_request calls refused by the host or address policy.", set.HTTPDenied.Load())
	m("wheal_http_failures_total", c, "Outbound http_request calls that ended in an error, denied ones included.", set.HTTPFailed.Load())
	m("wheal_http_in_flight", g, "Outbound http_request calls being made now.", set.HTTPInFlight.Load())
	lm("wheal_http_rejected_total", c, "Outbound http_request calls refused by the driver's own limits, by reason.", "reason",
		lv{"rate", set.HTTPRejectRate.Load()}, lv{"concurrency", set.HTTPRejectConc.Load()}, lv{"queue", set.HTTPRejectQ.Load()})
	head("wheal_http_request_duration_seconds", "histogram", "How long outbound http_request calls took, denied and failed ones included.")
	set.HTTPDur.Write(w, "wheal_http_request_duration_seconds", "")
	m("wheal_flood_disconnects_total", c, "Clients disconnected for flooding.", set.FloodDrops.Load())
	m("wheal_idle_disconnects_total", c, "Clients disconnected for being idle.", set.IdleKicks.Load())
	m("wheal_slow_client_disconnects_total", c, "Clients dropped because their output buffer was full.", set.SlowDrops.Load())
	lm("wheal_refused_connections_total", c, "Clients refused, by reason: ban is valid_connect, per_ip_limit is -max-conn-per-ip.", "reason",
		lv{"ban", set.BanRefusals.Load()}, lv{"per_ip_limit", set.PerIPRefusals.Load()})
	m("wheal_mccp_connections_total", c, "MCCP2 compressed sessions started.", set.MCCPStarts.Load())
	lm("wheal_output_bytes_total", c, "Bytes written to client sockets; compressed=\"true\" is what left the socket inside MCCP2 streams.", "compressed",
		lv{"false", set.OutPlain.Load()}, lv{"true", set.OutZlib.Load()})
	m("wheal_mccp_uncompressed_bytes_total", c, "Bytes fed to MCCP2 streams before compression; divide by wheal_output_bytes_total{compressed=\"true\"} for the ratio.", set.OutZlibRaw.Load())
	m("wheal_input_bytes_total", c, "Bytes read from client sockets.", set.InBytes.Load())
	m("wheal_mssp_requests_total", c, "MSSP requests answered.", set.MSSPRequests.Load())
	head("wheal_gmcp_messages_total", c, "GMCP messages by direction and outcome. In, dropped: bad package name or body. Out, dropped: the client did not ask for the package, or was dropped.")
	for _, r := range []struct {
		dir, out string
		n        int64
	}{{"in", "delivered", set.GMCPInOK.Load()}, {"in", "dropped", set.GMCPInDropped.Load()}, {"out", "delivered", set.GMCPOutOK.Load()}, {"out", "dropped", set.GMCPOutDrop.Load()}} {
		fmt.Fprintf(w, "wheal_gmcp_messages_total{direction=\"%s\",outcome=\"%s\"} %d\n", r.dir, r.out, r.n)
	}
	m("wheal_call_outs_pending", g, "Pending call_outs.", set.CallOuts.Load())
	lm("wheal_log_messages_total", c, "Log records at WARN and at ERROR or above.", "level",
		lv{"warn", set.LogWarn.Load()}, lv{"error", set.LogError.Load()})
	if s.Tracker != nil {
		m("wheal_tracker_dropped_total", c, "Error reports dropped because the tracker queue was full.", s.Tracker.Dropped())
		m("wheal_tracker_failed_total", c, "Error reports the tracker could not be sent.", s.Tracker.Failed())
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	m("wheal_heap_bytes", g, "Go heap in use.", ms.HeapAlloc)
	if s.HeapLimit > 0 {
		m("wheal_heap_limit_bytes", g, "The -heap setting in bytes; wheal_heap_bytes over this is heap pressure.", s.HeapLimit)
	}
	m("wheal_heap_objects", g, "Live Go heap objects.", ms.HeapObjects)
	m("wheal_memory_sys_bytes", g, "Memory the Go runtime obtained from the system.", ms.Sys)
	m("wheal_gc_cycles_total", c, "Completed Go garbage collections.", ms.NumGC)
	if fds, rss, cpu := procStats(); fds >= 0 || rss >= 0 || cpu >= 0 {
		if fds >= 0 {
			m("wheal_open_fds", g, "Open file descriptors, sockets included; every client holds one.", fds)
		}
		if rss >= 0 {
			m("wheal_resident_memory_bytes", g, "Resident memory of the process.", rss)
		}
		if cpu >= 0 {
			m("wheal_cpu_seconds_total", c, "CPU time used by the process, user and system.", cpu)
		}
	}
	m("wheal_goroutines", g, "Goroutines now; a number that only climbs is a leak.", runtime.NumGoroutine())
	m("wheal_gc_pause_seconds_total", c, "Time the Go collector paused the program.", float64(ms.PauseTotalNs)/1e9)
	_, age := s.Healthy(time.Now())
	m("wheal_loop_heartbeat_age_seconds", g, "Seconds since the last heartbeat tick; normally 0 up to the tick period (-heartbeat, 2s), so it measures staleness, not loop latency.", age.Seconds())
}

// Handler serves /metrics, /healthz (liveness) and /readyz (readiness).
func (s Sources) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		s.Write(w)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		ok, age := s.Healthy(time.Now())
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintf(w, "game loop stalled: no heartbeat for %v\n", age.Round(time.Millisecond))
			return
		}
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if ok, why := s.Ready(); !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintln(w, "not ready: "+why)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	return mux
}

// Serve listens on ln until ctx ends. Timeouts keep a slow scraper from holding a goroutine.
func Serve(ctx context.Context, ln net.Listener, s Sources) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		return err
	}
	return nil
}

// ObjectEvent counts an object model event ("blueprint", "clone", "destruct",
// "program_load", "reload_ok", "reload_error", "refused_objects", "refused_contents")
// and, when live >= 0, sets the live object gauge. A refusal also counts as a limit hit.
func (s *Set) ObjectEvent(event string, live int) {
	s.ObjEvents.Add(1, event)
	if live >= 0 {
		s.Objects.Store(int64(live))
	}
	if limit, ok := strings.CutPrefix(event, "refused_"); ok {
		s.Limits.Add(1, limit)
	}
}
