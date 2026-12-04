package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
)

const (
	// apiPrefix is the path space every route sits in.
	apiPrefix = "/api/"
	// moduleRouteMethod is the method the boundary schema declares every module
	// data route under, and so the method the generated router registers each
	// of them by. It is read here to tell a path the schema declares from one
	// it does not, which is a question about the schema rather than about any
	// module.
	moduleRouteMethod = http.MethodPost
	// maxRequestBytes is how much of a request body a route reads before
	// refusing the rest. It is a free choice, argued in docs/ARCHITECTURE.md §
	// Backend.
	maxRequestBytes = 1 << 10
	// contentTypeJSON is the type every body here is written as.
	contentTypeJSON = "application/json"
)

// Route serves one module's data route: it decodes the request, calls Fetch,
// and writes the payload or the failure.
type Route[Req, Resp any] struct {
	// Module names the module a failure body is contained to.
	Module string
	// New returns the request value a body is decoded onto, for a module whose
	// omitted fields mean something other than the zero value. Nil is the zero
	// value.
	New func() Req
	// Fetch answers one request. A failure it returns is read with errors.As
	// as an *Error; anything else is a module bug.
	Fetch func(ctx context.Context, request Req) (Resp, error)
}

// ServeHTTP reads at most 1 KiB of the request as the module's own type,
// strictly: an unknown field, a body that is not one JSON value of that shape and
// a body that cannot be read are the same rejection. Bytes trailing a complete
// value count toward the cap and are otherwise ignored.
func (rt Route[Req, Resp]) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request Req
	if rt.New != nil {
		request = rt.New()
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&request)
	}
	if err != nil {
		rt.fail(w, Invalid("the request body could not be read as this source's parameters"))
		return
	}

	payload, err := rt.Fetch(r.Context(), request)
	if err != nil {
		rt.fail(w, err)
		return
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		rt.fail(w, &Error{Outcome: Malformed})
		return
	}
	writeEncoded(w, http.StatusOK, encoded)
}

// fail writes the outcome table's body for err. An error no row names is a
// module bug: it is logged with the module named and answered as an
// undistinguished failure.
func (rt Route[Req, Resp]) fail(w http.ResponseWriter, err error) {
	var failure *Error
	var row wireRow
	named := false
	if errors.As(err, &failure) {
		row, named = outcomes[failure.Outcome]
	}
	if !named {
		log.Printf("upstream: module %s returned an error no outcome names: %v", rt.Module, err)
		writeJSON(w, http.StatusBadGateway, boundary.UpstreamFailure{
			Module:  rt.Module,
			Cause:   "upstream-failure",
			Message: "this source could not be served",
		})
		return
	}

	if row.rejection {
		writeJSON(w, row.status, boundary.ClientRejection{Cause: row.cause, Message: failure.Error()})
		return
	}
	writeJSON(w, row.status, boundary.UpstreamFailure{Module: rt.Module, Cause: row.cause, Message: failure.Error()})
}

// NewFallback returns the handler for the API paths the schema's own routes did
// not take. It is mounted over the API path space beneath those routes, on the
// multiplexer they registered on.
func NewFallback(mux *http.ServeMux) http.Handler {
	return &fallback{mux: mux}
}

// fallback answers the API paths the schema's own routes did not take: a
// declared route reached by a method it does not serve, and anything else.
type fallback struct {
	mux *http.ServeMux
}

// ServeHTTP tells the two apart by asking the multiplexer the schema's routes
// registered on which pattern would take this path under the method a module
// data route is declared with. A pattern of its own is a route that exists and
// refused the method; this handler's own pattern is a path no route declares. So
// the set of sources is the schema's, rather than a list kept beside it naming
// every module.
func (f *fallback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	probe := &http.Request{Method: moduleRouteMethod, URL: r.URL, Host: r.Host}
	if _, pattern := f.mux.Handler(probe); pattern != apiPrefix {
		w.Header().Set("Allow", moduleRouteMethod)
		writeJSON(w, http.StatusMethodNotAllowed, boundary.ClientRejection{
			Cause:   "method-not-allowed",
			Message: "this source answers " + moduleRouteMethod + " only",
		})
		return
	}
	writeJSON(w, http.StatusNotFound, boundary.ClientRejection{
		Cause:   "unknown-source",
		Message: "this backend serves no such source",
	})
}

// writeJSON writes value as the response body under status.
func writeJSON(w http.ResponseWriter, status int, value any) {
	encoded, err := json.Marshal(value)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	writeEncoded(w, status, encoded)
}

// writeEncoded writes an already-encoded body under status.
func writeEncoded(w http.ResponseWriter, status int, encoded []byte) {
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}
