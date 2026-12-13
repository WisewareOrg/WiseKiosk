// Package upstream is the one path from a module to its data source: a Supplier
// holds the policy a source is called under, Get makes one call through the
// response cache, a shared in-flight call, the source's rate limit and a bounded
// outbound call, Held and HeldSince answer from what the cache holds alone, never calling, and Route
// serves a module's request around it. NewFallback answers the API paths no
// route takes.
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

// Config is the policy one Supplier runs. Every field but Secret, Inject and
// HoldUntil is required, and only Timeout has a framework default (docs/ARCHITECTURE.md §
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
	// HoldUntil, where set, decides how long the outcome for target is held,
	// success or failure: where ok is true it is held until the returned
	// instant, and otherwise under SuccessTTL or NegativeTTL. stored is the
	// supplier's clock at store time.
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
	// stored is the supplier's clock when fly stored the answer.
	stored time.Time
}

// flown is what a flight hands its callers: the answer, and whether fly read
// it from what the cache holds.
type flown struct {
	answer
	fromHold bool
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
	var zero T

	got, fromHold := s.results.Get(target)
	if !fromHold {
		flight := s.flights.DoChan(target, func() (any, error) { return s.fly(target), nil })
		select {
		case result := <-flight:
			done := result.Val.(flown)
			got, fromHold = done.answer, done.fromHold
		case <-ctx.Done():
			return zero, &Error{Outcome: ShuttingDown}
		}
	}
	return resolve(got, fromHold, mapFn)
}

// resolve makes the result of an answer: a failure comes back as a copy marked
// Held where the answer was read from what the cache holds, and a mapFn failure is
// Malformed and never Held.
func resolve[T any](a answer, fromHold bool, mapFn func(body []byte) (T, error)) (T, error) {
	var zero T
	if a.failure != nil {
		failure := *a.failure
		failure.Held = fromHold
		return zero, &failure
	}

	mapped, err := mapFn(a.body)
	if err != nil {
		return zero, &Error{Outcome: Malformed}
	}
	return mapped, nil
}

// Held returns what mapFn makes of the body the supplier holds for target, and
// whether it held anything. It reads the response cache alone, whatever a TTL
// or a HoldUntil instant holds there: it joins no flight, spends
// no token and makes no call, so a miss is (zero, false, nil). A held failure
// comes back as an *Error with Held set, and a mapFn failure as Malformed.
func Held[T any](s *Supplier, target string, mapFn func(body []byte) (T, error)) (T, bool, error) {
	a, hit := s.results.Get(target)
	if !hit {
		var zero T
		return zero, false, nil
	}
	v, err := resolve(a, true, mapFn)
	return v, true, err
}

// HeldSince returns what mapFn makes of the body the supplier stored for target
// at or after since, and whether it held one. It reads the response cache alone:
// it joins no flight, spends no token and makes no call, so a miss, or an entry
// stored before since, is (zero, false, nil) and mapFn does not run. A held
// failure comes back as an *Error, and a mapFn failure as Malformed.
func HeldSince[T any](s *Supplier, target string, since time.Time, mapFn func(body []byte) (T, error)) (T, bool, error) {
	a, hit := s.results.Get(target)
	if !hit || a.stored.Before(since) {
		var zero T
		return zero, false, nil
	}
	v, err := resolve(a, true, mapFn)
	return v, true, err
}

// fly produces the answer for one flight and stores it, or returns the one a
// finished flight stored since the caller's cache read. A rate-limited answer
// is not stored (docs/ARCHITECTURE.md § Backend). Only a flight that spent a
// token stores.
func (s *Supplier) fly(target string) flown {
	if held, ok := s.results.Get(target); ok {
		return flown{answer: held, fromHold: true}
	}
	if !s.limiter.AllowN(s.now(), 1) {
		return flown{answer: answer{failure: &Error{Outcome: RateLimited}}, fromHold: false}
	}

	result := s.call(target)
	result.stored = s.now()
	if s.cfg.HoldUntil != nil {
		if until, ok := s.cfg.HoldUntil(target, s.now()); ok {
			s.results.SetUntil(target, result, until)
			return flown{answer: result, fromHold: false}
		}
	}
	ttl := s.cfg.SuccessTTL
	if result.failure != nil {
		ttl = s.cfg.NegativeTTL
	}
	s.results.Set(target, result, ttl)
	return flown{answer: result, fromHold: false}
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

	// A declared length over the bound is refused unread; ContentLength is -1
	// when the transport does not know it, which leaves the read bound below.
	if response.ContentLength > s.cfg.MaxBytes {
		return answer{failure: &Error{Outcome: Oversize}}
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
