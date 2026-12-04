// Package upstream is the one path from a module to its data source: a Supplier
// holds the policy a source is called under, Get makes one call through the
// response cache, a shared in-flight call, the source's rate limit and a bounded
// outbound call, and Route serves a module's request around it.
package upstream

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/sync/singleflight"
	"golang.org/x/time/rate"

	"github.com/WisewareOrg/WiseKiosk/backend/internal/cache"
	"github.com/WisewareOrg/WiseKiosk/backend/internal/secret"
)

// DefaultTimeout is the outbound deadline a module's Config starts from,
// defined here so the figure and the reasoning docs/ARCHITECTURE.md § Cache,
// rate-limit and timeout defaults records for it are one value rather than two
// that agree today.
const DefaultTimeout = 15 * time.Second

// Config is the policy one Supplier runs. Every field but Secret and Inject is
// required: Burst and MaxBytes have no default in the tree, so each module
// decides its own.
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

// Supplier is the policy and state one data source is called under. It is safe
// for concurrent use, and one is built per source.
type Supplier struct {
	cfg     Config
	now     func() time.Time
	results *cache.Cache[answer]
	limiter *rate.Limiter
	flights singleflight.Group
}

// NewSupplier returns a Supplier running cfg against the wall clock. A cfg
// naming a secret without a way to place it, or placing one without naming it,
// panics here rather than at the request it would fail.
func NewSupplier(cfg Config) *Supplier {
	return newSupplier(cfg, time.Now)
}

// newSupplier builds the supplier against the clock now, which its cache TTLs
// and its rate limit are measured on.
func newSupplier(cfg Config, now func() time.Time) *Supplier {
	if (cfg.Secret == "") != (cfg.Inject == nil) {
		panic("upstream: a config must name a secret and a way to place it, or neither")
	}
	return &Supplier{
		cfg:     cfg,
		now:     now,
		results: cache.New[answer](now),
		limiter: rate.NewLimiter(rate.Limit(float64(cfg.RequestsPerMinute)/time.Minute.Seconds()), cfg.Burst),
	}
}

// outbound is the client every supplier's call is made with. It follows no
// redirect, returning the 3xx as the response, and sets no timeout of its own:
// the deadline is the one the supplier puts on the call's context.
//
// Its Transport is nil, so each call resolves http.DefaultTransport as it is
// made. A suite stages its source by swapping that global, so naming a
// Transport here would leave those suites counting calls that no longer reach
// them, with nothing failing to say so. The per-host connection limit lives on
// the default transport for the same reason (init below).
var outbound = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// init limits the default transport to one connection per upstream host, the
// figure and reasoning docs/ARCHITECTURE.md § Backend records.
func init() {
	http.DefaultTransport.(*http.Transport).MaxConnsPerHost = 1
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

	held, cached := s.results.Get(target)
	if !cached {
		flight := s.flights.DoChan(target, func() (any, error) { return s.fly(target), nil })
		select {
		case result := <-flight:
			held = result.Val.(answer)
		case <-ctx.Done():
			return zero, &Error{Outcome: ShuttingDown}
		}
	}
	if held.failure != nil {
		return zero, held.failure
	}

	mapped, err := mapFn(held.body)
	if err != nil {
		return zero, &Error{Outcome: Malformed}
	}
	return mapped, nil
}

// fly produces the answer for one flight and stores it. A rate-limited answer
// is not stored: it is a fact about this moment's budget rather than about the
// source, and storing it would outlast the refill that ends it. Only a flight
// that spent a token stores, which is what bounds the cache.
func (s *Supplier) fly(target string) answer {
	if !s.limiter.AllowN(s.now(), 1) {
		return answer{failure: &Error{Outcome: RateLimited}}
	}

	result := s.call(target)
	ttl := s.cfg.SuccessTTL
	if result.failure != nil {
		ttl = s.cfg.NegativeTTL
	}
	s.results.Set(target, result, ttl)
	return result
}

// call makes the outbound call under the deadline and the size bound, and
// classifies what comes back. No failure it returns carries the request URL: an
// injector may place its secret in the query string, and the answer is held for
// the negative TTL.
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

	response, err := outbound.Do(request)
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
// its own. The *url.Error net/http returns renders the request URL, so only the
// cause beneath it is read.
func transportOutcome(ctx context.Context, err error) Outcome {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Timeout
	}
	return Unreachable
}
