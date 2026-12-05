// Package health answers process liveness over HTTP. The route it serves is
// registered by the generated boundary package, so the path is the schema's
// rather than one written here (ADR 0008 rev 8).
package health

import "net/http"

// Route serves the boundary schema's liveness path. It satisfies the generated
// boundary.ServerInterface, which is what registers the path — nothing here
// names it.
type Route struct{}

// GetHealthz reports that the process is serving and nothing else: it reads no
// configuration and consults no dependency (ADR 0007 rev 2). The 200 carries no
// body, because the schema declares none and every consumer reads the status.
// A bodiless response still declares a type
// (SRS028<!-- Served responses declare their type, and forbid the browser inferring one -->),
// set before WriteHeader since a header written after is dropped.
func (Route) GetHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}
