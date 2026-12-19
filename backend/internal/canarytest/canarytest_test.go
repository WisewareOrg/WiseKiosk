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

func TestAssertCleanFailsWhereTheValueIsInTheBody(t *testing.T) {
	logged := CaptureLog(t)
	recorder := httptest.NewRecorder()
	_, _ = recorder.WriteString(`{"error":"key ` + Value + ` is not valid"}`)

	if !sweptFor(t, recorder, logged) {
		t.Error("AssertClean passed a body carrying the value, want it failed")
	}
}

func TestAssertCleanFailsWhereTheValueIsInAResponseHeader(t *testing.T) {
	logged := CaptureLog(t)
	recorder := httptest.NewRecorder()
	recorder.Header().Set("X-Echo", "key="+Value)

	if !sweptFor(t, recorder, logged) {
		t.Error("AssertClean passed a header carrying the value, want it failed")
	}
}

func TestCaptureLogCapturesTheStandardLoggerUntilCleanupAndAssertCleanFailsWhereTheValueWasLogged(t *testing.T) {
	writer := log.Writer()
	var failedWhereLogged bool

	t.Run("the capture", func(t *testing.T) {
		logged := CaptureLog(t)
		log.Print("the module failed with key " + Value)

		failedWhereLogged = sweptFor(t, httptest.NewRecorder(), logged)
	})

	if !failedWhereLogged {
		t.Error("AssertClean passed a log carrying the value, want it failed")
	}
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
