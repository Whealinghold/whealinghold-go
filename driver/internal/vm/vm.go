// Package vm is the boundary between the driver and the lib. The driver calls
// the lib through Runtime (the "applies"). The lib calls the driver through Host
// (the "efuns"). Nothing outside this package tree knows how the lib is run.
//
// vm imports nothing else from the driver, so any implementation (a Go fake, an
// interpreter) depends only on these types.
package vm

import "time"

// ConnID identifies a connected client. The lib only ever sees this, never a
// socket.
type ConnID int64

// Host is what the driver offers the lib (efuns). All calls happen on the game
// loop goroutine, from inside an apply.
type Host interface {
	// Send queues text for a client. It never blocks, and never calls back into
	// the lib. text is markup, rendered for the client (doc/driver/output.md).
	// Sending to a client that is gone is a no-op.
	Send(id ConnID, text string)

	// Option reads a per-client output option: "colour" (none, 16, 256,
	// truecolor), "utf8", "reader" or "emoji" (on, off). Unknown names are an error.
	Option(id ConnID, name string) (string, error)
	// SetOption changes one. Bad names or values, and clients that are gone,
	// are errors.
	SetOption(id ConnID, name, value string) error

	// GMCP sends a structured message beside the text: pkg is "Room.Info" style,
	// json is one JSON value. It reports whether the client got it: false (and no
	// error) means the client does not speak GMCP or did not ask for pkg, so the
	// lib can fall back to text. A bad pkg or invalid json is an error.
	GMCP(id ConnID, pkg, json string) (bool, error)

	// CallOut schedules fn to run after delay, later, on the game loop. The
	// driver runs it as an apply: one at a time, never inside another apply. owner
	// is a connection; its pending calls are dropped when it disconnects (0 means
	// no owner). It returns a handle for RemoveCallOut. It errors if too many
	// calls are pending.
	CallOut(owner ConnID, delay time.Duration, fn func() error) (int64, error)
	// RemoveCallOut cancels a pending call and reports whether there was one.
	RemoveCallOut(handle int64) bool

	// Save queues data (one JSON document) under key and returns at once; the
	// write happens later, off the game loop, in the order saves are queued. It
	// errors if the key is bad, the data too big, the queue full, or there is
	// no store. A failed write is only logged.
	Save(key string, data []byte) error
	// Load queues a read. Later, as its own apply on the game loop, the driver
	// calls fn with the result: found is false (and err nil) if nothing was
	// saved under key. Load itself errors for the same reasons as Save.
	Load(key string, fn func(data []byte, found bool, err error) error) error
	// List queues a listing of the saved keys that start with prefix. Later, as its
	// own apply, the driver calls fn with them in sorted order.
	List(prefix string, fn func(keys []string, err error) error) error

	// ReadSecret sends prompt (markup), asks the client not to echo what it types,
	// and takes that connection's NEXT line out of normal input: later, as its own
	// apply, the driver calls fn with it, then turns echo back on and sends a
	// newline. The line is never logged and never reaches Runtime.Input. hidden is
	// false when the driver cannot ask the client to hide input (the prompt is sent
	// anyway). It errors if the connection is gone or already has a ReadSecret
	// pending. If the connection closes first, fn is never called. Echo is always
	// restored, whether fn succeeds or fails.
	ReadSecret(id ConnID, prompt string, fn func(line string) error) (hidden bool, err error)
	// Kick sends text (markup) and then closes the connection. The Runtime's
	// Disconnect apply follows once, as for any dropped client, after the current
	// apply returns. Kicking a connection that is gone is a no-op.
	Kick(id ConnID, text string)
	// PeerAddress is the client's network address without the port ("203.0.113.5",
	// "::1"), or "" if the connection is gone. It is personal data.
	PeerAddress(id ConnID) string
	// SetIdleTimeout sets how long connection id may send no input before the driver
	// drops it (after a warning). 0 turns the check off for it; otherwise d must be
	// from 10 seconds to 24 hours. It errors for a bad d or a connection that is gone.
	SetIdleTimeout(id ConnID, d time.Duration) error
	// Shutdown starts a graceful stop that ends in d (0 to 1 hour): the loop calls the
	// runtime's Shutdowner each second with the time left, then stops. It errors for a
	// bad d, or if a stop is already under way.
	Shutdown(d time.Duration) error
	// Work runs run on a bounded worker pool, off the game loop (for slow CPU work such
	// as password hashing). When it returns, the driver calls done with its result as
	// its own apply on the game loop. run must not touch lib or driver state. Work
	// errors with ErrBusy-like "busy" when the queue is full, and fn is then never
	// called. At shutdown, queued work may be dropped.
	Work(run func() any, done func(result any) error) error
}

// MetricsHost is an optional interface of a Host (the metric_* efuns). Metric records one
// value for a metric the lib names: kind is "counter" (add v), "gauge" (set v) or
// "histogram" (observe v). label may be "". It errors for a bad name, label or value, or
// when the lib has made too many metrics. A Host without it makes the efuns do nothing.
type MetricsHost interface {
	Metric(kind, name, label string, v float64) error
}

// Runtime is what the lib offers the driver (applies). The game loop calls it on
// its own goroutine, one call at a time, and each call runs to completion.
// A returned error means the lib failed. The driver logs it and carries on.
type Runtime interface {
	Connect(id ConnID) error
	Input(id ConnID, line string) error
	Disconnect(id ConnID) error
	Heartbeat() error
}

// SaveFailer is an optional interface of a Runtime. The loop calls SaveFailed, as an
// apply, when a save_object write that was queued fails in the store. reason is
// "timeout" or "database error"; the detail is in the driver log. A runtime without
// it is simply not told.
type SaveFailer interface {
	SaveFailed(key, reason string) error
}

// GMCPReceiver is an optional interface of a Runtime. The loop calls GMCP, as an
// apply, for a GMCP message a client sent, except Core.Supports.* (the driver keeps
// that list itself). pkg is a valid package name and data is valid JSON text (or
// empty), both bounded by the telnet reader. A runtime without it ignores client GMCP.
type GMCPReceiver interface {
	GMCP(id ConnID, pkg, data string) error
}

// ResizeReceiver is an optional interface of a Runtime. The loop calls Resize, as an
// apply, when a client that agreed to NAWS reports a new window size (columns, rows;
// both at least 1). Resizes are coalesced and rate limited by the server. A runtime
// without it can still read the size with the width and height options.
type ResizeReceiver interface {
	Resize(id ConnID, width, height int) error
}

// Prompter is an optional interface of a Host (the prompt efun). Prompt is Send, then
// a marker that ends the prompt line for the client: IAC EOR if it agreed to EOR, IAC GA
// if it is a telnet client that did not, nothing for a raw socket. The marker is added
// after rendering. A Host without it makes the efun plain Send.
type Prompter interface {
	Prompt(id ConnID, text string)
}

// MSSPProvider is an optional interface of a Runtime. The loop calls MSSP, as an
// apply, now and then (the master's mssp(self)); the pairs are extra MSSP variables.
// The driver bounds them and its own keys win. An error is only logged.
type MSSPProvider interface {
	MSSP() (map[string]string, error)
}

// ErrorReporter is an optional interface of a Runtime. The loop calls LibError, as an
// apply, after a lib apply failed with err. conn is the connection the apply was for,
// or 0 if none. The lib sees the file, line and message in err; the loop never passes
// text that could hold a ReadSecret line. An error from LibError is only logged: it
// is never reported again.
type ErrorReporter interface {
	LibError(conn ConnID, err error) error
}

// Shutdowner is an optional interface of a Runtime. During a countdown the loop calls
// Shutdown, as an apply, once at the start and then every second, with the whole
// seconds left (the last call has 0, and the loop stops after it). The lib uses it to
// warn players and queue final saves. An error is reported like any apply error.
type Shutdowner interface {
	Shutdown(secondsLeft int) error
}

// ConnectGuard is an optional interface of a Runtime. The loop calls ValidConnect, as
// an apply, when a client connects and before Connect. ip is the client's address
// without the port. Only true lets the client in; false or an error turns it away
// (it fails closed), and neither Connect nor Disconnect is then called. A runtime
// without it lets every client in.
type ConnectGuard interface {
	ValidConnect(ip string) (bool, error)
}

// Factory builds a Runtime that talks to host. It fails if the lib cannot be
// loaded (for example, a missing or broken master object).
type Factory func(host Host) (Runtime, error)
