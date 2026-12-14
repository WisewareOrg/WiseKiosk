package headers

import (
	_ "embed"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/boundary"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/health"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/staticserve"
)

// wantCSPFile and wantPermissionsPolicyFile hold csp.txt and
// permissions-policy.txt, read independently of headers.go's own embed.
//
//go:embed csp.txt
var wantCSPFile string

//go:embed permissions-policy.txt
var wantPermissionsPolicyFile string

// stubModules answers the schema's module data routes. This package's cases
// read the headers a response carries, not what a module makes of a request, so
// the shared package names no module (docs/CI.md § Module and framework
// structure).
type stubModules struct{}

func (stubModules) PostApiWeather(w http.ResponseWriter, _ *http.Request) { answerJSON(w) }

// PostApiParkWaitTimes answers the way a module's failure does: an error status
// carrying a JSON body.
func (stubModules) PostApiParkWaitTimes(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
}

func (stubModules) PostApiCrafting(w http.ResponseWriter, _ *http.Request) { answerJSON(w) }

func (stubModules) PostApiCraftingPhoto(w http.ResponseWriter, _ *http.Request) { answerJSON(w) }

func answerJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
}

// schemaRoutes assembles the schema surface backend/cmd wires into newServer,
// with the module data routes answered by the stand-in above.
type schemaRoutes struct {
	health.Route
	stubModules
}

var _ boundary.ServerInterface = schemaRoutes{}

// assembled serves a temporary tree holding an index and a configuration,
// wrapped the way newServer wraps it.
func assembled(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><div id=\"app\"></div>"), 0o644); err != nil {
		t.Fatalf("writing the index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("writing config.json: %v", err)
	}

	mux := http.NewServeMux()
	boundary.HandlerFromMux(schemaRoutes{}, mux)
	mux.Handle("/", staticserve.New(http.Dir(dir)))
	return Wrap(mux)
}

// weatherBody is the body the weather case posts; the stand-in route reads none
// of it, since this test's route coverage is about the headers a served response
// carries.
const weatherBody = `{"lat":0,"lon":0}`

// headerCase is one request to the assembled server and the content type its
// response carries.
type headerCase struct {
	name        string
	method      string
	target      string
	body        string
	contentType string
	// file marks a response the file server writes, which adds the validators and
	// length it owns to the four.
	file bool
}

// servedSurfaces is every kind of response the server gives: the served tree,
// the configuration, liveness, a module's success and a module's failure.
var servedSurfaces = []headerCase{
	{name: "the served tree", method: http.MethodGet, target: "/", contentType: "text/html; charset=utf-8", file: true},
	{name: "the configuration", method: http.MethodGet, target: "/config.json", contentType: "application/json", file: true},
	{name: "liveness", method: http.MethodGet, target: "/healthz", contentType: "text/plain; charset=utf-8"},
	{name: "a weather request", method: http.MethodPost, target: "/api/weather", body: weatherBody, contentType: "application/json"},
	{name: "a module's failure", method: http.MethodPost, target: "/api/park-wait-times", body: weatherBody, contentType: "application/json"},
}

func TestServesTheHeaderSetOnEveryRoute(t *testing.T) {
	wantCSP := strings.TrimSpace(wantCSPFile)
	wantPermissionsPolicy := strings.TrimSpace(wantPermissionsPolicyFile)
	handler := assembled(t)

	cases := servedSurfaces

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var body io.Reader
			if c.body != "" {
				body = strings.NewReader(c.body)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(c.method, c.target, body))

			if got := recorder.Header().Get("Content-Security-Policy"); got != wantCSP {
				t.Errorf("Content-Security-Policy = %q, want %q", got, wantCSP)
			}
			if strings.Contains(recorder.Header().Get("Content-Security-Policy"), "\n") {
				t.Errorf("Content-Security-Policy carries a newline")
			}
			if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := recorder.Header().Get("Permissions-Policy"); got != wantPermissionsPolicy {
				t.Errorf("Permissions-Policy = %q, want %q", got, wantPermissionsPolicy)
			}
			if got := recorder.Header().Get("Content-Type"); got != c.contentType {
				t.Errorf("Content-Type = %q, want %q", got, c.contentType)
			}
		})
	}
}

// The header set of a response the backend itself writes is the four every
// response carries and nothing else: a header added to any of them must be added
// here knowingly.
func TestEveryResponseCarriesTheFourHeadersAndNoOthers(t *testing.T) {
	handler := assembled(t)
	want := []string{"Content-Security-Policy", "Content-Type", "Permissions-Policy", "X-Content-Type-Options"}

	for _, c := range servedSurfaces {
		if c.file {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			var body io.Reader
			if c.body != "" {
				body = strings.NewReader(c.body)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(c.method, c.target, body))

			got := slices.Sorted(maps.Keys(recorder.Header()))
			if !slices.Equal(got, want) {
				t.Errorf("response headers = %v, want exactly %v", got, want)
			}
		})
	}
}

func TestPermissionsPolicyFileMatchesTheGeneration(t *testing.T) {
	generated := generatePermissionsPolicy(universe, allowlist)
	want := strings.TrimSpace(wantPermissionsPolicyFile)
	if generated != want {
		t.Errorf("permissions-policy.txt has drifted from the universe/allowlist generation:\ngenerated: %s\ntracked:   %s", generated, want)
	}
}

// cspDirectives splits a Content-Security-Policy header value into each
// directive's name and token list.
func cspDirectives(value string) map[string][]string {
	directives := make(map[string][]string)
	for _, part := range strings.Split(value, ";") {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		directives[fields[0]] = fields[1:]
	}
	return directives
}

// servedCSP is the directives of the policy the assembled handler serves at the root.
func servedCSP(t *testing.T) map[string][]string {
	t.Helper()
	recorder := httptest.NewRecorder()
	assembled(t).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	return cspDirectives(recorder.Header().Get("Content-Security-Policy"))
}

func TestCSPConnectDefaultAndBaseAreExactlySelf(t *testing.T) {
	directives := servedCSP(t)
	for _, name := range []string{"default-src", "connect-src", "base-uri"} {
		if got := directives[name]; len(got) != 1 || got[0] != "'self'" {
			t.Errorf("%s = %v, want exactly [\"'self'\"] — no host, wildcard, scheme-source or 'unsafe-' form admitted", name, got)
		}
	}
}

func TestCSPImagesComeFromTheSiteOrAnObjectURLOnly(t *testing.T) {
	directives := servedCSP(t)
	if got, want := directives["img-src"], []string{"'self'", "blob:"}; !slices.Equal(got, want) {
		t.Errorf("img-src = %v, want exactly %q — no host, wildcard or other scheme admitted", got, want)
	}
}

// permissionsPolicyGrants splits a Permissions-Policy header value into the
// features it grants and the features it denies.
func permissionsPolicyGrants(value string) (granted, denied map[string]bool) {
	granted = make(map[string]bool)
	denied = make(map[string]bool)
	for _, entry := range strings.Split(value, ",") {
		name, list, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if !ok {
			continue
		}
		if strings.Trim(list, "()") == "" {
			denied[name] = true
		} else {
			granted[name] = true
		}
	}
	return granted, denied
}

func TestPermissionsPolicyGrantsExactlyTheAllowlist(t *testing.T) {
	handler := assembled(t)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	granted, denied := permissionsPolicyGrants(recorder.Header().Get("Permissions-Policy"))

	wantGranted := make(map[string]bool, len(allowlist))
	for _, feature := range allowlist {
		wantGranted[feature] = true
	}

	for feature := range wantGranted {
		if !granted[feature] {
			t.Errorf("allowlisted feature %q is not granted in the served Permissions-Policy", feature)
		}
	}
	for feature := range granted {
		if !wantGranted[feature] {
			t.Errorf("served Permissions-Policy grants %q, which is not on the allowlist", feature)
		}
	}
	for _, feature := range universe {
		if !wantGranted[feature] && !denied[feature] {
			t.Errorf("universe feature %q is served neither granted nor denied", feature)
		}
	}
}

// TestGeneratePermissionsPolicyGrantsTheAllowlist drives generatePermissionsPolicy
// directly with a synthetic universe/allowlist — the production allowlist is
// empty, so this is the only case that reaches the grant branch.
func TestGeneratePermissionsPolicyGrantsTheAllowlist(t *testing.T) {
	got := generatePermissionsPolicy([]string{"b", "a"}, []string{"b"})
	want := "a=(), b=(self)"
	if got != want {
		t.Errorf("generatePermissionsPolicy = %q, want %q", got, want)
	}
}
