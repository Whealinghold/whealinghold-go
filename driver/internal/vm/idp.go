package vm

// IdPError is why an external sign-in did not work. Only these four reach the lib.
type IdPError string

const (
	IdPDenied      IdPError = "denied"
	IdPExpired     IdPError = "expired"
	IdPTimeout     IdPError = "timeout"
	IdPUnavailable IdPError = "unavailable"
)

// IdPProvider is what the lib may know of an identity provider: no URL, no secret.
type IdPProvider struct{ Name, Kind string }

// IdPInfo is what a player is shown to sign in on another device.
type IdPInfo struct {
	URL, Code, Ticket string
	ExpiresIn         int
}

// IdPClaims is a verified identity. The lib never sees a token.
type IdPClaims struct{ Issuer, Subject, Name string }

// IdPHost is an optional interface of a Host: the idp_* efuns. A Host without it makes
// them fail with "identity providers are not configured". caller is the lib file that
// made the call. Each call returns at once; later, as its own apply, the driver calls
// done, unless the connection closed first (done is then never called). A call that
// cannot start returns an error whose text is safe to show the lib ("busy" when a cap
// or queue is full).
type IdPHost interface {
	IdPProviders() []IdPProvider
	IdPBegin(provider string, conn ConnID, caller string, done func(IdPInfo, IdPError) error) error
	// IdPWait takes a ticket from IdPBegin: once, and only for the file that began it.
	IdPWait(ticket, caller string, done func(IdPClaims, IdPError) error) error
	IdPPassword(provider string, conn ConnID, user, pass, caller string, done func(IdPClaims, IdPError) error) error
}

// OperatorRunner is an optional interface of a Runtime: the master's operator(args)
// apply, run by `wheal [flags] operator ARG...`. It returns text to print at once, or
// ready false when the lib will call the operator_result efun later.
type OperatorRunner interface {
	Operator(args []string) (text string, ready bool, err error)
}

// OperatorHost is an optional interface of a Host: the operator_result efun. It errors
// outside operator mode, and when a result was already given.
type OperatorHost interface {
	OperatorResult(text string, ok bool) error
}
