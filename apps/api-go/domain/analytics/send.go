package analytics

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/httpclient"

	"app/support/php"
	"app/support/platformsettings"
	"app/support/settings"
)

// Batch is what a page sent, its shape already checked.
type Batch struct {
	Session    string
	Version    string
	Device     string
	Installed  bool
	Activities []Activity
}

// Activity is one thing a person did, as the page says it.
type Activity struct {
	ID, Name string
	// Ago is how long before the page sent it. A page's clock may be wrong by years; how
	// long it measured is not.
	Ago       time.Duration
	CanManage bool
	Details   *php.Object
}

// capture is one activity as PostHog takes it (capture v1; specs/055-product-analytics/
// contracts/posthog.md).
type capture struct {
	Event      string         `json:"event"`
	UUID       string         `json:"uuid"`
	DistinctID string         `json:"distinct_id"`
	Timestamp  string         `json:"timestamp"`
	SessionID  string         `json:"session_id"`
	Options    captureOptions `json:"options"`
	Properties map[string]any `json:"properties"`
}

type captureOptions struct {
	ProcessPersonProfile bool `json:"process_person_profile"`
}

const moment = "2006-01-02T15:04:05.000Z"

// Prepare is the request that sends what the list allows of a batch, and how many activities
// that is. Who did it and where come from the session, never from the page. The request is nil
// when nothing is allowed.
func Prepare(ctx context.Context, organization string, person Person, batch Batch) (*Request, int, error) {
	now := date.Now(ctx).UTC()
	sent := make([]capture, 0, len(batch.Activities))
	for _, each := range batch.Activities {
		module, properties, allowed := checked(each.Name, each.Details)
		if !allowed {
			continue
		}
		properties["organization"] = organization
		properties["module"] = module
		properties["can_manage"] = each.CanManage
		properties["device"] = batch.Device
		properties["installed"] = batch.Installed
		properties["app_version"] = batch.Version
		// PostHog would otherwise look the address of the request up, which is this server's.
		properties["$geoip_disable"] = true
		sent = append(sent, capture{
			Event:      each.Name,
			UUID:       strings.ToLower(each.ID),
			DistinctID: "user:" + strconv.FormatInt(person.ID, 10),
			Timestamp:  now.Add(-each.Ago).Format(moment),
			SessionID:  strings.ToLower(batch.Session),
			Options:    captureOptions{ProcessPersonProfile: true},
			Properties: properties,
		})
	}
	if len(sent) == 0 {
		return nil, 0, nil
	}
	body, err := json.Marshal(struct {
		CreatedAt string    `json:"created_at"`
		Batch     []capture `json:"batch"`
	}{now.Format(moment), sent})
	if err != nil {
		return nil, 0, err
	}
	on := platformsettings.Effective(ctx)
	host := settings.From(ctx).ProductAnalyticsHost
	if host == "" {
		host = "https://" + on.ProductAnalyticsRegion + ".i.posthog.com"
	}

	return &Request{url: host + "/i/v1/analytics/events", key: on.ProductAnalyticsKey, body: body}, len(sent), nil
}

// Request is one request to PostHog.
type Request struct {
	url, key string
	body     []byte
}

// Send sends it once, for web.Request.Background: activity is worth less than the work it
// describes, so what does not get through is lost, and nobody waits for it.
func (q *Request) Send(ctx context.Context) error {
	outgoing.send(ctx, q)

	return nil
}

// atOnce is how many requests one process has open. When PostHog does not answer, more would
// only pile up.
const atOnce = 8

// sender holds the places for open requests, and when it last said that one was lost.
type sender struct {
	places chan struct{}
	post   func(ctx context.Context, q *Request) (status int, err error)

	mu     sync.Mutex
	warned time.Time
	lost   int
}

var outgoing = newSender(post)

func newSender(post func(context.Context, *Request) (int, error)) *sender {
	return &sender{places: make(chan struct{}, atOnce), post: post}
}

func post(ctx context.Context, q *Request) (int, error) {
	res, err := httpclient.ConnectTimeout(3*time.Second).TotalTimeout(5*time.Second).
		CheckRedirect(func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }).
		Token(q.key).AcceptJSON().Body(q.body, "application/json").Post(ctx, q.url)
	if err != nil {
		return 0, err
	}

	return res.Status, nil
}

func (s *sender) send(ctx context.Context, q *Request) {
	select {
	case s.places <- struct{}{}:
		defer func() { <-s.places }()
	default:
		s.warn(ctx, "too many requests are waiting for an answer")

		return
	}
	switch status, err := s.post(ctx, q); {
	case err != nil:
		s.warn(ctx, "no answer")
	case status < 200 || status > 299:
		s.warn(ctx, "answered "+strconv.Itoa(status))
	}
}

// warn says at most once a minute that activity was lost, and why, never what it was.
func (s *sender) warn(ctx context.Context, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lost++
	now := time.Now()
	if !s.warned.IsZero() && now.Sub(s.warned) < time.Minute {
		return
	}
	slog.WarnContext(ctx, "Product analytics could not be sent.", "reason", reason, "batches_lost", s.lost)
	s.warned, s.lost = now, 0
}
