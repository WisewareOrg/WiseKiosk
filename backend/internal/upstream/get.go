// Package upstream is the one path from a module to its data source: a Supplier
// holds the policy a source is called under, Get makes one call through the
// response cache, a shared in-flight call, the source's rate limit and a bounded
// outbound call, Held answers from that cache alone, and Route serves a module's
// request around them. A failure served from the cache is marked Held. NewFallback
// answers the API paths no route takes.
package upstream

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/cache"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/secret"
)

// DefaultTimeout is the outbound deadline a module's Config starts from. The
// reasoning for the figure is docs/ARCHITECTURE.md § Outbound timeout default.
const DefaultTimeout = 15 * time.Second

// Config is the policy one Supplier runs. Every field but HoldUntil, Secret and Inject is
// required, and only Timeout has a framework default (docs/ARCHITECTURE.md §
// Backend).
type Config struct {
	// SuccessTTL is how long a success is served from cache.
	SuccessTTL time.Duration
	// NegativeTTL is how long a failure is served from cache.
	NegativeTTL time.Duration
	// RequestsPerMinute is the rate the supplier's bucket refills at.
	RequestsPerMinute int
	// Burst is the supplier's bucket capacity.
	Burst int
	// Timeout bounds one outbound call.
	Timeout time.Duration
	// MaxBytes is the largest response body accepted. A body over it is a
	// failure rather than a truncation.
	MaxBytes int64
	// HoldUntil, where set, ends the hold on a target it governs at the instant
	// it returns, for a success and a failure alike, in place of SuccessTTL and
	// NegativeTTL. It is given the target and the instant the answer is stored,
	// and reports false for a target it does not govern, which keeps the TTLs.
	HoldUntil func(target string, stored time.Time) (until time.Time, ok bool)
	// Secret is the logical name of the secret the source needs, empty where it
	// needs none.
	Secret string
	// Inject places the resolved secret value in the outbound request. Set
	// exactly where Secret is, and reached only then.
	Inject func(request *http.Request, secretValue string)
}

// answer is one flight's result as the cache holds it: the body, or the failure.
type answer struct {
	body    []byte
	failure *Error
}

// Supplier is the policy and state one data source is called under, and the
// transport its calls are made over. It is safe for concurrent use, and one is
// built per source.
type Supplier struct {
	cfg     Config
	client  *http.Client
	now     func() time.Time
	results *cache.Cache[answer]
	limiter *rate.Limiter
	flights singleflight.Group
}

// NewSupplier returns a Supplier running cfg against the wall clock, calling its
// source over transport. A cfg naming a secret without a way to place it, or
// placing one without naming it, panics here rather than at the request it
// would fail.
func NewSupplier(cfg Config, transport http.RoundTripper) *Supplier {
	return newSupplier(cfg, transport, time.Now)
}

// newSupplier builds the supplier against the clock now, which its cache TTLs
// and its rate limit are measured on. Its client follows no redirect, returning
// the 3xx as the response, and sets no timeout of its own: the deadline is the
// one the supplier puts on the call's context.
func newSupplier(cfg Config, transport http.RoundTripper, now func() time.Time) *Supplier {
	if (cfg.Secret == "") != (cfg.Inject == nil) {
		panic("upstream: a config must name a secret and a way to place it, or neither")
	}
	return &Supplier{
		cfg: cfg,
		client: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:     now,
		results: cache.New[answer](now),
		limiter: rate.NewLimiter(rate.Limit(float64(cfg.RequestsPerMinute)/time.Minute.Seconds()), cfg.Burst),
	}
}

// NewTransport returns a clone of the default transport that holds at most one
// connection to an upstream host, the figure and reasoning docs/ARCHITECTURE.md
// § Backend records. Suppliers given the one transport share that limit.
func NewTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxConnsPerHost = 1
	return transport
}

// Get returns what mapFn makes of the body the source answers target with, calling
// the source only where the cache holds nothing and the supplier has a token to
// spend. Concurrent callers of one uncached target share a single call and its
// answer, and one flight spends one token however many callers it answers.
//
// The target is the cache key. The mapping result is never cached, so mapFn runs
// for every caller and must modify neither body nor anything callers share. A
// failure is an *Error: the source's own, or Malformed where mapFn fails, or
// ShuttingDown where ctx ends before there is an answer. The call itself
// belongs to the supplier rather than to any caller, so one caller leaving
// neither cancels it nor denies its answer to the callers still waiting.
func Get[T any](ctx context.Context, s *Supplier, target string, mapFn func(body []byte) (T, error)) (T, error) {
	held, cached := s.results.Get(target)
	if !cached {
		flight := s.flights.DoChan(target, func() (any, error) { return s.fly(target), nil })
		select {
		case result := <-flight:
			answered := result.Val.(flown)
			held, cached = answered.answer, answered.fromCache
		case <-ctx.Done():
			var zero T
			return zero, &Error{Outcome: ShuttingDown}
		}
	}
	return served(held, cached, mapFn)
}

// Held returns what Get would for a target the cache holds, and true. For any
// other target it returns false and makes no call: it neither starts nor joins a
// flight and spends no token, so a target whose flight has not yet stored its
// answer is not held.
func Held[T any](s *Supplier, target string, mapFn func(body []byte) (T, error)) (T, bool, error) {
	held, cached := s.results.Get(target)
	if !cached {
		var zero T
		return zero, false, nil
	}
	mapped, err := served(held, true, mapFn)
	return mapped, true, err
}

// served is what Get and Held make of an answer: its failure, marked held where
// it came from the cache, or what mapFn makes of its body, Malformed where mapFn
// fails.
func served[T any](a answer, cached bool, mapFn func(body []byte) (T, error)) (T, error) {
	var zero T
	if a.failure != nil {
		failure := *a.failure
		failure.Held = cached
		return zero, &failure
	}

	mapped, err := mapFn(a.body)
	if err != nil {
		return zero, &Error{Outcome: Malformed}
	}
	return mapped, nil
}

// flown is a flight's result: its answer, and whether the answer was found in
// the cache rather than produced by the flight.
type flown struct {
	answer
	fromCache bool
}

// fly produces the answer for one flight and stores it, or returns the one a
// finished flight stored since the caller's cache read, marked as from the
// cache. A rate-limited answer is not stored (docs/ARCHITECTURE.md § Backend).
// Only a flight that spent a token stores.
func (s *Supplier) fly(target string) flown {
	if held, ok := s.results.Get(target); ok {
		return flown{answer: held, fromCache: true}
	}
	if !s.limiter.AllowN(s.now(), 1) {
		return flown{answer: answer{failure: &Error{Outcome: RateLimited}}}
	}

	result := s.call(target)
	ttl := s.cfg.SuccessTTL
	if result.failure != nil {
		ttl = s.cfg.NegativeTTL
	}
	stored := s.now()
	if s.cfg.HoldUntil != nil {
		if until, ok := s.cfg.HoldUntil(target, stored); ok {
			ttl = until.Sub(stored)
		}
	}
	s.results.Set(target, result, ttl)
	return flown{answer: result}
}

// call makes the outbound call under the deadline and the size bound, and
// classifies what comes back. No failure it returns carries the request URL
// (SRS008<!-- No secret value in any backend output -->).
func (s *Supplier) call(target string) answer {
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.Timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return answer{failure: &Error{Outcome: Unreachable}}
	}

	if s.cfg.Secret != "" {
		resolved, err := secret.Resolve(s.cfg.Secret)
		if err != nil {
			return answer{failure: &Error{Outcome: SecretUnresolvable, secret: s.cfg.Secret}}
		}
		// Unwrapped here and handed straight to the injector (ADR 0023 rev 2).
		s.cfg.Inject(request, resolved.Reveal())
	}

	response, err := s.client.Do(request)
	if err != nil {
		return answer{failure: &Error{Outcome: transportOutcome(ctx, err)}}
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < 200 || response.StatusCode > 299 {
		return answer{failure: &Error{Outcome: UpstreamStatus, Status: response.StatusCode}}
	}

	// Reading one byte past the bound is what tells a body at the bound from
	// one over it without holding the whole of an unbounded response.
	body, err := io.ReadAll(io.LimitReader(response.Body, s.cfg.MaxBytes+1))
	if err != nil {
		return answer{failure: &Error{Outcome: transportOutcome(ctx, err)}}
	}
	if int64(len(body)) > s.cfg.MaxBytes {
		return answer{failure: &Error{Outcome: Oversize}}
	}
	return answer{body: body}
}

// transportOutcome tells an exchange the deadline ended from one that failed on
// its own.
func transportOutcome(ctx context.Context, err error) Outcome {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Timeout
	}
	return Unreachable
}
