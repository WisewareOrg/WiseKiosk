package canarytest

import (
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/failtest"
)

// sweptFor runs AssertClean on recorder and what the standard logger carries, reporting whether it failed.
func sweptFor(t *testing.T, recorder *httptest.ResponseRecorder, logged *Log) (failed bool) {
	t.Helper()
	return failtest.Run(t, func(t testing.TB) { AssertClean(t, "the surface", recorder, logged) })
}

func TestPlantWritesTheValueToAFileOnlyTheOwnerReadsPointsTheDeliveryVariableAtItAndCapturesNoLog(t *testing.T) {
	writer := log.Writer()

	Plant(t, "CANARYTEST_SOURCE_KEY")

	path := os.Getenv("CANARYTEST_SOURCE_KEY_FILE")
	contents, readErr := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if readErr != nil || statErr != nil {
		t.Fatalf("CANARYTEST_SOURCE_KEY_FILE = %q, read: %v, stat: %v, want a readable file", path, readErr, statErr)
	}
	if string(contents) != Value+"\n" {
		t.Errorf("the planted file holds %q, want the value and a newline", contents)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the planted file has mode %v, want 0600", info.Mode().Perm())
	}
	if log.Writer() != writer {
		t.Error("Plant changed where the standard logger writes, want it to capture nothing")
	}
}

func TestAssertCleanFailsWhereverTheValueSits(t *testing.T) {
	for _, row := range []struct {
		name  string
		place func(recorder *httptest.ResponseRecorder)
	}{
		{"the body", func(r *httptest.ResponseRecorder) { _, _ = r.WriteString(`{"error":"key ` + Value + ` is not valid"}`) }},
		{"a response header", func(r *httptest.ResponseRecorder) { r.Header().Set("X-Echo", "key="+Value) }},
		{"the log", func(*httptest.ResponseRecorder) { log.Print("the module failed with key " + Value) }},
	} {
		t.Run(row.name, func(t *testing.T) {
			logged := CaptureLog(t)
			recorder := httptest.NewRecorder()
			row.place(recorder)

			if !sweptFor(t, recorder, logged) {
				t.Errorf("AssertClean passed with the value in %s, want it failed", row.name)
			}
		})
	}
}

func TestCaptureLogRestoresTheStandardLoggerWhenTheTestEnds(t *testing.T) {
	writer := log.Writer()

	t.Run("the capture", func(t *testing.T) { CaptureLog(t) })

	if log.Writer() != writer {
		t.Error("the standard logger still writes to the capture after the test ended, want the writer it replaced")
	}
}

func TestAssertCleanPassesARecorderAndLogThatCarryNoValue(t *testing.T) {
	logged := CaptureLog(t)
	log.Print("an ordinary line")
	recorder := httptest.NewRecorder()
	recorder.Header().Set("Content-Type", "application/json")
	recorder.WriteHeader(http.StatusOK)
	_, _ = recorder.WriteString(`{"reading":42}`)

	if sweptFor(t, recorder, logged) {
		t.Error("AssertClean failed a clean recorder and log, want it to pass")
	}
}
