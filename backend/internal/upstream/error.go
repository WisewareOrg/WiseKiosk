package upstream

import (
	"fmt"
	"net/http"
)

// Outcome is what became of a request that did not produce a payload. The zero
// Outcome is not one.
type Outcome int

// The outcomes a module's failure is read as, each with a row in the table
// below.
const (
	// InvalidParameters is a request naming values its source will not carry
	// upstream, rejected before any call.
	InvalidParameters Outcome = iota + 1
	// RateLimited is a request the source's bucket had no token for, so no
	// outbound call was made.
	RateLimited
	// ShuttingDown is a caller whose context ended before the answer was ready.
	ShuttingDown
	// Unreachable is an exchange that failed at the transport level, with no
	// response or with a body that could not be read.
	Unreachable
	// Timeout is an exchange the outbound deadline ended.
	Timeout
	// UpstreamStatus is a response carrying a status outside 200-299.
	UpstreamStatus
	// Oversize is a response body over the size bound.
	Oversize
	// SecretUnresolvable is a source whose secret could not be resolved, so no
	// call was made.
	SecretUnresolvable
	// Malformed is a response the module's mapping could not read.
	Malformed
)

// Error is a failed request, in the terms the outcome table renders to the
// boundary. A module reads one with errors.As.
type Error struct {
	// Outcome is which failure this is.
	Outcome Outcome
	// Status is the upstream response status, carried by UpstreamStatus and
	// zero otherwise.
	Status int

	// text is the module's own message, carried by InvalidParameters.
	text string
	// secret is the name of the secret that could not be resolved, carried by
	// SecretUnresolvable. Never its value or the path it was looked for at.
	secret string
}

// Invalid is the failure a module returns for a request it will not carry
// upstream. The text is the module's, so it says what that source accepts.
func Invalid(text string) error {
	return &Error{Outcome: InvalidParameters, text: text}
}

// wireRow is one outcome as the wire carries it.
type wireRow struct {
	status int
	// rejection is true where the body is a client rejection, which names no
	// module, rather than an upstream failure.
	rejection bool
	cause     string
	// message is the message text, a format where the outcome carries a value.
	message string
}

// outcomes is the one place a failure becomes a status and a wire body.
var outcomes = map[Outcome]wireRow{
	InvalidParameters:  {http.StatusBadRequest, true, "invalid-parameters", ""},
	RateLimited:        {http.StatusTooManyRequests, true, "rate-limited", "this source is being asked for more often than its limit allows"},
	ShuttingDown:       {http.StatusServiceUnavailable, false, "shutting-down", "this backend stopped serving before this source could answer"},
	Unreachable:        {http.StatusBadGateway, false, "unreachable", "the source could not be reached"},
	Timeout:            {http.StatusGatewayTimeout, false, "timeout", "the source did not answer in time"},
	UpstreamStatus:     {http.StatusBadGateway, false, "upstream-status", "the source answered with status %d"},
	Oversize:           {http.StatusBadGateway, false, "oversize", "the source's response was larger than this route accepts"},
	SecretUnresolvable: {http.StatusBadGateway, false, "secret-unresolvable", "the secret %s this source needs is not available"},
	Malformed:          {http.StatusBadGateway, false, "malformed-payload", "the source's response could not be read as this module's payload"},
}

// Error is the message the wire carries for this failure.
func (e *Error) Error() string {
	switch e.Outcome {
	case InvalidParameters:
		return e.text
	case UpstreamStatus:
		return fmt.Sprintf(outcomes[e.Outcome].message, e.Status)
	case SecretUnresolvable:
		return fmt.Sprintf(outcomes[e.Outcome].message, e.secret)
	}
	return outcomes[e.Outcome].message
}
