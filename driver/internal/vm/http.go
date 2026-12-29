package vm

// HTTPHost is an optional interface of a Host: the outbound HTTP efun. A Host without
// it makes http_request fail with "outbound http is not configured".
type HTTPHost interface {
	// HTTPRequest queues req on a bounded pool, off the game loop, and returns at
	// once. Later, as its own apply, the driver calls done with the response, or with
	// an error whose text is safe to show the lib (it never holds a URL, header or
	// secret). It errors at once if the queue is full ("busy") or HTTP is not configured.
	// At shutdown, queued requests are dropped and running ones cancelled; done is
	// then never called.
	HTTPRequest(req HTTPRequest, done func(HTTPResponse, error) error) error
}

// HTTPRequest is one outbound call, as the lib asked for it. The URL is URL, or the
// secret named URLSecret; a header value is Value, or the secret named Secret with
// Prefix in front. The lib never sees a secret: the driver substitutes it when it sends.
type HTTPRequest struct {
	Method, URL, URLSecret string
	Headers                []HTTPHeader
	Body                   []byte
	Caller                 string // the lib file that asked, for the log
}

type HTTPHeader struct{ Name, Value, Secret, Prefix string }

// HTTPResponse has only allowlisted headers, with lower-case names.
type HTTPResponse struct {
	Status  int
	Headers map[string]string
	Body    []byte
}
