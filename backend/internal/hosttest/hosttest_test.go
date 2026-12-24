package hosttest

import (
	"net/http"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/errtest"
)

type card struct{ Name string }

func routeAnswering(status int, body string) *Route[struct{}, card] {
	return NewRoute[struct{}, card](func(http.RoundTripper) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			errtest.Ignore(w.Write([]byte(body)))
		}
	}, "/", func(c card) string { return c.Name })
}

func TestAskIsUnreadableForAnOKAnswerThatIsNotExactlyACard(t *testing.T) {
	answered := routeAnswering(http.StatusOK, `{"Name":"a","Other":1}`).Ask(struct{}{})

	if answered.Outcome != "unreadable" || answered.Card != nil {
		t.Errorf("outcome = %q, card = %v, want unreadable and no card", answered.Outcome, answered.Card)
	}
}

func TestAskIsTheFailuresCauseForAnAnswerThatIsNotOK(t *testing.T) {
	answered := routeAnswering(http.StatusBadGateway, `{"Cause":"timeout"}`).Ask(struct{}{})

	if answered.Outcome != "timeout" {
		t.Errorf("outcome = %q, want timeout", answered.Outcome)
	}
}

func TestPhotoOfIsTheAddressOfTheJPEGServedAndNothingForAnyOtherBody(t *testing.T) {
	w := New()
	w.ServePhoto("https://photos.test/a.jpg")
	w.ServePhoto("https://photos.test/b.jpg")

	if got := w.PhotoOf(w.Staged("https://photos.test/b.jpg")); got != "https://photos.test/b.jpg" {
		t.Errorf("PhotoOf the second photo = %q, want its address", got)
	}
	if got := w.PhotoOf([]byte("not an image")); got != "" {
		t.Errorf("PhotoOf a body that is no image = %q, want none", got)
	}
}
