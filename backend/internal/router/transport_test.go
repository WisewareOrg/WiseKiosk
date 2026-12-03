package router

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestSharedTransportReleasesConnectionSlot guards the per-host connection
// limit the package's init sets on http.DefaultTransport: a connection that
// dies after a completed request must free its slot, or every later request to
// that host blocks until restart.
func TestSharedTransportReleasesConnectionSlot(t *testing.T) {
	cases := []struct {
		name      string
		http2     bool
		wantProto string
		kill      func(srv *httptest.Server, tr *http.Transport)
	}{
		{"h2 server closes connection", true, "HTTP/2.0", func(srv *httptest.Server, _ *http.Transport) { srv.CloseClientConnections() }},
		{"h2 client idle close", true, "HTTP/2.0", func(_ *httptest.Server, tr *http.Transport) { tr.CloseIdleConnections() }},
		{"h1 server closes connection", false, "HTTP/1.1", func(srv *httptest.Server, _ *http.Transport) { srv.CloseClientConnections() }},
		{"h1 client idle close", false, "HTTP/1.1", func(_ *httptest.Server, tr *http.Transport) { tr.CloseIdleConnections() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "ok")
			}))
			srv.EnableHTTP2 = c.http2
			srv.StartTLS()
			defer srv.Close()

			tr := http.DefaultTransport.(*http.Transport).Clone()
			if tr.MaxConnsPerHost != 1 {
				t.Fatalf("MaxConnsPerHost = %d, want 1: the test must run under the production limit", tr.MaxConnsPerHost)
			}
			pool := x509.NewCertPool()
			pool.AddCert(srv.Certificate())
			tr.TLSClientConfig = &tls.Config{RootCAs: pool}
			defer tr.CloseIdleConnections()
			client := &http.Client{Transport: tr}

			get := func(timeout time.Duration) (*http.Response, error) {
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := client.Do(req)
				if err != nil {
					return nil, err
				}
				if _, err := io.Copy(io.Discard, resp.Body); err != nil {
					return nil, err
				}
				return resp, resp.Body.Close()
			}

			first, err := get(5 * time.Second)
			if err != nil {
				t.Fatalf("first request: %v", err)
			}
			if first.Proto != c.wantProto {
				t.Fatalf("first response proto = %q, want %q", first.Proto, c.wantProto)
			}

			c.kill(srv, tr)

			second, err := get(2 * time.Second)
			if err != nil {
				t.Fatalf("second request after the connection died: %v", err)
			}
			if second.StatusCode != http.StatusOK {
				t.Fatalf("second response status = %d, want 200", second.StatusCode)
			}
		})
	}
}
