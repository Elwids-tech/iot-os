package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/web"
)

// Rule is one bound on how often something may be asked: Max times in each window of
// Every, counted apart for each value of Key.
type Rule struct {
	Max   int
	Every time.Duration
	// By names what requests are counted by, as the contract's `x-rate-limits` does:
	// `ip`, `email`, `user`, `organization`.
	By string
	// Key is the value a request is counted under.
	Key func(r *web.Request) string
}

// PerMinute is a rule of max requests a minute.
func PerMinute(max int, by string, key func(r *web.Request) string) Rule {
	return Rule{Max: max, Every: time.Minute, By: by, Key: key}
}

// Throttle counts requests the way the PHP application's limiters do, so both builds
// refuse the same request: fixed windows that start at the first request, every
// request counted, and the headers of the rule closest to running out. The
// framework's own throttle is a token bucket, which lets a different request through.
//
// The counts live in this application's cache, not the PHP application's: a switch of
// build starts them again.
type Throttle struct {
	// Name is the limiter's name in the PHP application and in the contract's
	// `x-rate-limits`; empty for a limit written on the route itself.
	Name string
	// Rules are checked in order.
	Rules []Rule
	// TooMany answers a refused request; nil gives Laravel's "Too Many Attempts."
	TooMany func(retryAfter int) *web.Response
}

// Described is a rule as the contract's `x-rate-limits` writes it.
type Described struct {
	Limit int    `json:"limit"`
	Per   string `json:"per"`
	Key   string `json:"key"`
	Name  string `json:"name,omitempty"`
}

// Describe writes the rules as the contract does, for the check that compares them
// with it (tooling/api-conformance.mjs).
func (m Throttle) Describe() []Described {
	described := make([]Described, len(m.Rules))
	for i, rule := range m.Rules {
		per := rule.Every.String()
		switch rule.Every {
		case time.Second:
			per = "second"
		case time.Minute:
			per = "minute"
		case time.Hour:
			per = "hour"
		case 24 * time.Hour:
			per = "day"
		}
		described[i] = Described{Limit: rule.Max, Per: per, Key: rule.By, Name: m.Name}
	}

	return described
}

func (m Throttle) Handle(r *web.Request, next web.Next) *web.Response {
	limits, keys := m.Rules, make([]string, len(m.Rules))
	for i, limit := range limits {
		sum := sha256.Sum256([]byte(m.Name + "\x00" + limit.By + "\x00" + limit.Key(r)))
		keys[i] = "throttle:" + hex.EncodeToString(sum[:])

		refused, retryAfter, err := tooMany(r, keys[i], limit)
		if err != nil {
			return web.Fail(err)
		}
		if refused {
			return m.refuse(r, limit, retryAfter)
		}
		refused, retryAfter, err = hit(r, keys[i], limit)
		if err != nil {
			return web.Fail(err)
		}
		if refused {
			return m.refuse(r, limit, retryAfter)
		}
	}

	res := next(r)

	// The headers describe the limit with the fewest requests left; the first wins a tie.
	shown, left := -1, 0
	for i, limit := range limits {
		attempts, _, err := cache.Get[int64](r, keys[i])
		if err != nil {
			return web.Fail(err)
		}
		if remaining := max(limit.Max-int(attempts), 0); shown < 0 || remaining < left {
			shown, left = i, remaining
		}
	}
	if shown >= 0 {
		res.Header.Set("X-RateLimit-Limit", strconv.Itoa(limits[shown].Max))
		res.Header.Set("X-RateLimit-Remaining", strconv.Itoa(left))
	}

	return res
}

func (m Throttle) refuse(r *web.Request, limit Rule, retryAfter int) *web.Response {
	var res *web.Response
	if m.TooMany != nil {
		res = m.TooMany(retryAfter)
	} else {
		res = Message(http.StatusTooManyRequests, "Too Many Attempts.")
	}

	// Laravel renders the refusal where the limiter throws it, before the no-store rule
	// a signed-in person's answers get.
	return Early(res).
		WithHeader("X-RateLimit-Limit", strconv.Itoa(limit.Max)).
		WithHeader("X-RateLimit-Remaining", "0").
		WithHeader("Retry-After", strconv.Itoa(retryAfter)).
		WithHeader("X-RateLimit-Reset", strconv.FormatInt(date.Now(r).Unix()+int64(retryAfter), 10))
}

// tooMany reports whether the window under key is used up, and for how many seconds
// more. A count that outlived its window is dropped.
func tooMany(r context.Context, key string, limit Rule) (refused bool, retryAfter int, err error) {
	attempts, _, err := cache.Get[int64](r, key)
	if err != nil || int(attempts) < limit.Max {
		return false, 0, err
	}
	until, running, err := cache.Get[int64](r, key+":timer")
	if err != nil {
		return false, 0, err
	}
	if !running {
		return false, 0, cache.Forget(r, key)
	}

	return true, int(max(until-date.Now(r).Unix(), 0)), nil
}

// hit counts one request, starting the window when there is none, and refuses it when
// that takes the count past the limit: requests that arrive together all pass tooMany,
// and the count's atomic increment lets through only as many as there is room for.
func hit(r context.Context, key string, limit Rule) (refused bool, retryAfter int, err error) {
	if _, err := cache.Add(r, key+":timer", date.Now(r).Add(limit.Every).Unix(), limit.Every); err != nil {
		return false, 0, err
	}
	attempts, err := cache.IncrementOrAdd(r, key, 1, limit.Every)
	if err != nil || attempts <= int64(limit.Max) {
		return false, 0, err
	}
	until, _, err := cache.Get[int64](r, key+":timer")

	return true, int(max(until-date.Now(r).Unix(), 0)), err
}

// Attempt is Laravel's `RateLimiter::attempt` for one rule: refused, with the seconds
// until the window ends, when it is used up; else the request is counted.
func Attempt(r context.Context, key string, rule Rule) (refused bool, retryAfter int, err error) {
	sum := sha256.Sum256([]byte(key))
	counted := "limiter:" + hex.EncodeToString(sum[:])
	if refused, retryAfter, err := tooMany(r, counted, rule); err != nil || refused {
		return refused, retryAfter, err
	}

	return hit(r, counted, rule)
}
