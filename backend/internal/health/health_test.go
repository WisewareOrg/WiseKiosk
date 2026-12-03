package health

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRouteReportsServing(t *testing.T) {
	recorder := httptest.NewRecorder()
	Route{}.GetHealthz(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if recorder.Body.Len() != 0 {
		t.Errorf("body = %q, want none — the schema declares no body", recorder.Body.String())
	}
}
