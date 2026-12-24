package canarytest

import (
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mockTB is the part of a test Plant uses, over a directory the test owns, recording what it sets.
type mockTB struct {
	dir string
	env map[string]string
}

func (mockTB) Helper()                    {}
func (m mockTB) TempDir() string          { return m.dir }
func (m mockTB) Setenv(key, value string) { m.env[key] = value }
func (mockTB) Cleanup(func())             {}

func TestPlantPointsTheNamedFileVariableAtAFileHoldingTheValue(t *testing.T) {
	dir := t.TempDir()
	mock := mockTB{dir: dir, env: map[string]string{}}

	Plant(mock, "CANARYTEST_SOURCE")

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	contents, err := root.ReadFile("secret")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(contents)); got != Value {
		t.Errorf("the planted file holds %q, want %q", got, Value)
	}
	if got, want := mock.env["CANARYTEST_SOURCE_FILE"], filepath.Join(dir, "secret"); got != want {
		t.Errorf("CANARYTEST_SOURCE_FILE = %q, want %q", got, want)
	}
}

func TestCaptureLogHoldsWhatTheStandardLoggerWrote(t *testing.T) {
	captured := CaptureLog(t)

	log.Print("a line")

	if !strings.Contains(captured.String(), "a line") {
		t.Errorf("the captured log is %q, want the line written", captured.String())
	}
}

func TestLeaksNamesEveryPlaceTheValueAppears(t *testing.T) {
	recorder := httptest.NewRecorder()
	recorder.Header().Set("X-Leak", "prefix "+Value)
	recorder.Header().Set("X-Clean", "nothing")
	recorder.WriteHeader(http.StatusOK)
	if _, err := recorder.WriteString("body " + Value); err != nil {
		t.Fatal(err)
	}

	got := Leaks(recorder)

	if len(got) != 2 || got[0] != "the body" || got[1] != "the X-Leak header" {
		t.Errorf("Leaks = %q, want the body and the X-Leak header", got)
	}
}
