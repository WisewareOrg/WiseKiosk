// Live heap is read from the Go runtime's own memory statistics, and open
// descriptors are read from /proc, so the sampling half of the harness is
// constrained to Linux by this file's name. The predicates it judges with
// carry no such constraint and sit beside it.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/canarytest"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/staticserve"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/upstream"
)

// The run's shape, tunable from the command line so a longer observation is a
// flag rather than an edit.
var (
	loadDuration = flag.Duration("footprint-duration", 2*time.Minute,
		"how long the footprint run drives load before judging the samples")
	sampleInterval = flag.Duration("footprint-interval", 2*time.Second,
		"how often the footprint run samples memory, descriptors and goroutines")
)

const (
	// loadWorkers is the size of the request-issuing pool. It is fixed for the
	// whole run, so it contributes the same goroutines to the first and last
	// sample alike.
	loadWorkers = 8
	// requestPause is how long a worker waits between its requests.
	requestPause = time.Millisecond
	// minRequests is the traffic below which the run is treated as not having
	// exercised the server.
	minRequests = 1000
	// floorReadings and floorSpacing are how a sample's goroutine count is
	// taken: the lowest of several readings, spaced apart. A goroutine serving
	// a request in flight at one reading has returned by another, while one
	// that leaked is present in all of them, so the lowest reading is the count
	// held between requests rather than during one.
	floorReadings = 8
	floorSpacing  = 5 * time.Millisecond
)

// requests is the mix each worker rotates through: liveness, the served index,
// a served file, a served miss, a cached API answer, an API answer whose
// station varies so it misses the cache, and two rejections. want is the status
// the preflight pass asserts, so the mix is known to reach those paths before
// any of it is driven at volume. A request's body is what names its station,
// and a varying one is given the number that makes its cache key new.
var requests = []struct {
	method string
	target string
	body   func(suffix string) string
	want   int
	vary   bool
}{
	{method: http.MethodGet, target: healthPath, want: http.StatusOK},
	{method: http.MethodGet, target: "/", want: http.StatusOK},
	{method: http.MethodGet, target: "/config.json", want: http.StatusOK},
	{method: http.MethodGet, target: "/no-such-asset.js", want: http.StatusNotFound},
	{method: http.MethodPost, target: "/api/keyed", body: station("cached"), want: http.StatusOK},
	{method: http.MethodPost, target: "/api/keyed", body: station("varied-"), want: http.StatusOK, vary: true},
	{method: http.MethodPost, target: "/api/unknown", body: station("one"), want: http.StatusNotFound},
	{method: http.MethodPost, target: "/api/keyed", want: http.StatusBadRequest},
	{method: http.MethodPost, target: "/api/crafting", body: craftingPlace, want: http.StatusOK, vary: true},
	{method: http.MethodPost, target: "/api/camping", body: campingPlace, want: http.StatusOK, vary: true},
}

// craftingPlace names the place of crafting's largest count that suffix numbers, every one at a box.
func craftingPlace(suffix string) string {
	n, _ := strconv.Atoi(suffix)
	return fmt.Sprintf(`{"craft":%q,"position":%d,"fromNewest":16,"width":300,"height":200}`, []string{"knitting", "sewing", "quilting"}[n/16%3], n%16+1)
}

// campingPlace names the place of camping's largest count that suffix numbers, asking its largest photo number.
func campingPlace(suffix string) string {
	n, _ := strconv.Atoi(suffix)
	return fmt.Sprintf(`{"position":%d,"photos":14,"width":300,"height":200}`, n%24+1)
}

// campingHosts answers camping's list with thirty eligible campgrounds of fourteen photos each, its parks with a
// one-state record and its photos with a small JPEG, and passes every other request on.
func campingHosts(next http.RoundTripper) roundTripFunc {
	var photo bytes.Buffer
	_ = jpeg.Encode(&photo, image.NewGray(image.Rect(0, 0, 64, 48)), nil)
	var campgrounds strings.Builder
	for c := range 30 {
		var images []string
		for p := range 14 {
			images = append(images, fmt.Sprintf(`{"url":"https://www.nps.gov/c%d/p%d.jpg"}`, c, p))
		}
		if c > 0 {
			campgrounds.WriteString(",")
		}
		fmt.Fprintf(&campgrounds, `{"id":"c%d","name":"Campground %d","parkCode":"p%d","description":"A place to camp.","accessibility":{"rvAllowed":"1","trailerAllowed":"0"},"addresses":[{"type":"Physical","stateCode":"UT"}],"images":[%s]}`,
			c, c, c%5, strings.Join(images, ","))
	}
	list := []byte(`{"data":[` + campgrounds.String() + `]}`)
	park := []byte(`{"data":[{"fullName":"A Park","description":"A park.","states":"UT"}]}`)
	return func(r *http.Request) (*http.Response, error) {
		var body []byte
		switch {
		case r.URL.Host == "developer.nps.gov" && r.URL.Path == "/api/v1/campgrounds":
			body = list
		case r.URL.Host == "developer.nps.gov" && r.URL.Path == "/api/v1/parks":
			body = park
		case r.URL.Host == "www.nps.gov":
			body = photo.Bytes()
		default:
			return next.RoundTrip(r)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
	}
}

// craftingHosts answers crafting's feeds with sixteen posts and its photos with a small JPEG.
func craftingHosts(next http.RoundTripper) roundTripFunc {
	var photo bytes.Buffer
	_ = jpeg.Encode(&photo, image.NewGray(image.Rect(0, 0, 64, 48)), nil)
	return func(r *http.Request) (*http.Response, error) {
		body := photo.Bytes()
		if strings.HasSuffix(r.URL.Path, "/rss-feed") {
			var items strings.Builder
			for n := range 16 {
				fmt.Fprintf(&items, `<item><title>%d</title><enclosure url="https://irepo.primecp.com/%s/%d.jpg"/></item>`, n, r.URL.Host, n)
			}
			body = []byte("<rss><channel>" + items.String() + "</channel></rss>")
		} else if r.URL.Host != "irepo.primecp.com" {
			return next.RoundTrip(r)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
	}
}

// station is the body naming one station, followed by the suffix a varying
// request is given.
func station(name string) func(suffix string) string {
	return func(suffix string) string { return `{"station":"` + name + suffix + `"}` }
}

// issue sends one request from the mix, with suffix making a varying request's
// key new, and returns what it was answered.
func issue(server http.Handler, index int, suffix string) *httptest.ResponseRecorder {
	request := requests[index]
	if !request.vary {
		suffix = ""
	}
	body := ""
	if request.body != nil {
		body = request.body(suffix)
	}
	return sendJSON(server, request.method, request.target, body)
}

// TestRunningFootprintStaysBounded drives the assembled server under sustained
// load, samples live heap, open descriptors and the goroutine count at a
// fixed interval, and judges the post-warmup series with the three predicates
// beside it. An idle sample taken before anything has issued a request is what
// the descriptor margin is measured against.
// TST004, TST043, TST044
func TestRunningFootprintStaysBounded(t *testing.T) {
	canarytest.Plant(t, canarySecret)
	t.Setenv("NPS_API_KEY_FILE", os.Getenv(canarySecret+"_FILE"))
	source := newKeyedSource(t)
	transport := upstream.NewTransport()
	t.Cleanup(transport.CloseIdleConnections)
	server := newServer(campingHosts(craftingHosts(transport)), staticserve.New(http.Dir(servedTree(t))), keyedSeam(transport, source))

	// Before preflight, not after: preflight's two upstream calls leave pooled
	// sockets behind, and a baseline holding them counts them into itself
	// rather than against the descriptor margin.
	baseline := takeSample(t, 0)
	preflight(t, server)

	var issued atomic.Int64
	stop := make(chan struct{})
	var workers sync.WaitGroup
	for worker := 0; worker < loadWorkers; worker++ {
		workers.Add(1)
		go func(worker int) {
			defer workers.Done()
			drive(server, worker, stop, &issued)
		}(worker)
	}

	series := collect(t, *loadDuration, *sampleInterval)
	close(stop)
	workers.Wait()

	if count := issued.Load(); count < minRequests {
		t.Fatalf("the load pool issued %d requests, too few to accumulate a per-request leak (want at least %d)", count, minRequests)
	}
	if len(series) < warmupSamples+minJudgedSamples {
		t.Fatalf("the run produced %d samples, want at least %d: raise -footprint-duration or lower -footprint-interval",
			len(series), warmupSamples+minJudgedSamples)
	}
	judged := series[warmupSamples:]

	failed := false
	if growth, grew := memoryGrew(judged, *memoryGrowthLimit); grew {
		failed = true
		t.Errorf("live heap rose %.1f%% across the run, past the %.1f%% the run allows",
			growth*100, *memoryGrowthLimit*100)
	}
	if peak, grew := handlesGrew(judged, baseline.fds); grew {
		failed = true
		t.Errorf("open descriptors peaked at %d, more than %d above the idle baseline of %d",
			peak, handleMargin, baseline.fds)
	}
	if first, last, grew := tasksGrew(judged); grew {
		failed = true
		t.Errorf("goroutines ended the run at %d, above the %d the first judged sample held", last, first)
	}

	t.Logf("idle baseline: live heap %d kB, descriptors %d, goroutines %d", baseline.heapKB, baseline.fds, baseline.goroutines)
	t.Logf("%d requests over %s, %d samples at %s, %d judged after warmup",
		issued.Load(), *loadDuration, len(series), *sampleInterval, len(judged))
	if failed {
		t.Log("sample series:\n" + render(series))
	}
}

// preflight issues one of every request in the mix and asserts the status it
// declares, so a mix that stopped reaching the paths it names fails here rather
// than passing the whole run against a server answering nothing. It then fills
// each of crafting's 48 places and camping's 24, so the run reads the largest count kept.
func preflight(t *testing.T, server http.Handler) {
	t.Helper()

	for n, spec := range requests {
		if recorder := issue(server, n, "preflight"); recorder.Code != spec.want {
			t.Fatalf("%s %s: status = %d, want %d (%s)", spec.method, spec.target, recorder.Code, spec.want, recorder.Body)
		}
	}
	for place := range 48 {
		if recorder := sendJSON(server, http.MethodPost, "/api/crafting", craftingPlace(strconv.Itoa(place))); recorder.Code != http.StatusOK {
			t.Fatalf("crafting's place %d: status = %d, want 200 (%s)", place, recorder.Code, recorder.Body)
		}
	}
	for place := range 24 {
		if recorder := sendJSON(server, http.MethodPost, "/api/camping", campingPlace(strconv.Itoa(place))); recorder.Code != http.StatusOK {
			t.Fatalf("camping's place %d: status = %d, want 200 (%s)", place, recorder.Code, recorder.Body)
		}
	}
}

// drive issues the request mix in rotation until stop closes, counting what it
// issued. A varying request's suffix is its rotation's number: a fresh cache key, so a varying
// station reaches the supplier's miss path, and crafting's reads go through its places in turn.
func drive(server http.Handler, worker int, stop <-chan struct{}, issued *atomic.Int64) {
	for n := worker; ; n++ {
		select {
		case <-stop:
			return
		default:
		}

		issue(server, n%len(requests), strconv.Itoa(n/len(requests)))
		issued.Add(1)
		time.Sleep(requestPause)
	}
}

// collect samples every interval for the whole duration, on the test's own
// goroutine so a sampling failure can end the test.
func collect(t *testing.T, duration, interval time.Duration) []sample {
	t.Helper()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	started := time.Now()
	deadline := time.After(duration)

	var series []sample
	for {
		select {
		case <-ticker.C:
			// Reclaim before each reading so a sample carries retained memory
			// rather than uncollected garbage or GC-pacing slack; a real leak
			// retains memory GC cannot free and still reads as growth.
			runtime.GC()
			series = append(series, takeSample(t, time.Since(started).Round(time.Millisecond)))
		case <-deadline:
			return series
		}
	}
}

// takeSample reads the three resources at one instant.
func takeSample(t *testing.T, at time.Duration) sample {
	t.Helper()
	return sample{at: at, heapKB: heapInuseKB(t), fds: openDescriptors(t), goroutines: goroutineFloor()}
}

// heapInuseKB reads the Go runtime's live-heap accounting, in kilobytes.
func heapInuseKB(t *testing.T) int {
	t.Helper()

	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return int(stats.HeapInuse / 1024)
}

// openDescriptors counts the entries of /proc/self/fd. The handle the read
// itself holds is one of them, in every sample alike.
func openDescriptors(t *testing.T) int {
	t.Helper()

	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatalf("reading /proc/self/fd: %v", err)
	}
	return len(entries)
}

// heapSink holds the allocation TestHeapInuseSamplerReflectsHeldMemory
// measures, at package scope so the compiler cannot prove it dead and elide
// it.
var heapSink []byte

// TestHeapInuseSamplerReflectsHeldMemory drives a known allocation through the
// live-heap sampler directly: held, live heap must rise by most of what was
// allocated; freed and collected, it must fall back to most of the way where
// it started. The bound is a fraction of the allocation itself, not a tuned
// constant, so the test needs no artifact-specific calibration and stays
// deterministic.
func TestHeapInuseSamplerReflectsHeldMemory(t *testing.T) {
	const holdKB = 8 * 1024 // 8 MiB, in the kB heapInuseKB reports

	runtime.GC()
	baseline := heapInuseKB(t)

	heapSink = make([]byte, holdKB*1024)
	for i := range heapSink {
		heapSink[i] = byte(i)
	}
	runtime.GC()
	held := heapInuseKB(t)

	if grew := held - baseline; grew < holdKB/2 {
		t.Fatalf("holding %d kB raised live heap by %d kB (baseline %d kB, held %d kB), want at least %d kB",
			holdKB, grew, baseline, held, holdKB/2)
	}

	heapSink = nil
	runtime.GC()
	after := heapInuseKB(t)

	if remaining := after - baseline; remaining >= holdKB/2 {
		t.Fatalf("freeing the hold left live heap %d kB above baseline (baseline %d kB, after %d kB), want under %d kB",
			remaining, baseline, after, holdKB/2)
	}
}

// goroutineFloor is the lowest of floorReadings goroutine counts taken
// floorSpacing apart.
func goroutineFloor() int {
	floor := runtime.NumGoroutine()
	for reading := 1; reading < floorReadings; reading++ {
		time.Sleep(floorSpacing)
		if count := runtime.NumGoroutine(); count < floor {
			floor = count
		}
	}
	return floor
}
