package adapters

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/manager"
	"app/support/php"
	"app/support/rules"
)

// Fetch now and the connection test (spec 041, Part 13e): PollingController::fetch with
// PollingService::fetch, and AdapterController::connectionTest. Both ask the adapter
// manager to reach the source as the saved draft describes it.

// fetchSecrets are the source's secrets a fetch is given (PollingService::fetch).
var fetchSecrets = []string{"api_key", "token", "username", "password", "ca_certificate"}

// FetchNow answers POST .../device-adapters/{adapter}/fetch-now: one request to a
// polling source, as the saved draft describes it, at most six a minute per source.
func FetchNow(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"draft_revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	// `$adapter->draft_revision === $revision`: a revision sent as text never matches.
	if revision, whole := fields.Values["draft_revision"].(php.Int); !whole || int64(revision) != adapter.DraftRevision {
		return api.Message(http.StatusConflict, "Save the draft before Fetch now.")
	}
	if adapter.sourceType() != "poll" {
		return api.Message(http.StatusUnprocessableEntity, "Fetch now is for HTTP polling sources.")
	}
	result, refusedBy, err := fetchNow(r.Context(), adapter)
	if refusedBy != nil || err != nil {
		return answered(refusedBy, err)
	}

	return data(result)
}

// fetchNow is PollingService::fetch of a polling source: what its API answered, and the
// data source's health told of it.
func fetchNow(ctx context.Context, adapter *adapterRow) (*php.Object, *web.Response, error) {
	refused, wait, err := api.Attempt(ctx, "adapter-fetch:"+strconv.FormatInt(adapter.ID, 10), api.PerMinute(6, "adapter", nil))
	if err != nil {
		return nil, nil, err
	}
	if refused {
		seconds := strconv.Itoa(wait)

		return nil, api.Message(http.StatusTooManyRequests, "Fetch now is limited to 6 a minute. Try again in "+seconds+" seconds.").WithHeader("Retry-After", seconds), nil
	}
	source := adapter.source()
	cursor := get(get(stored(adapter.PollState), "cursor"), "value")
	if cursor == nil {
		// `$source['cursor']['kind']` where there is none is a PHP warning, a 500.
		settings, isArray := php.ObjectOf(get(source, "cursor"))
		if !isArray {
			return nil, nil, errNoCursor
		}
		kind, named := settings.Get("kind")
		if !named {
			return nil, nil, errNoCursor
		}
		if kind != "token" {
			lookback := int64(3600)
			if given := get(source, "initial_lookback_seconds"); given != nil {
				lookback = rules.Whole(given)
			}
			start := date.Now(ctx).UTC().Add(-secondsOf(lookback))
			switch get(source, "time_format") {
			case "epoch_s":
				cursor = strconv.FormatInt(start.Unix(), 10)
			case "epoch_ms":
				cursor = strconv.FormatInt(start.UnixMilli(), 10)
			default:
				cursor = start.Format("2006-01-02T15:04:05.000Z")
			}
		}
	}
	secrets, err := adapter.secrets(ctx)
	if err != nil {
		return nil, nil, err
	}
	sent := spread(source)
	for _, key := range secrets.Keys {
		for _, kept := range fetchSecrets {
			if key == kept {
				sent.Set(key, secrets.Values[key])
			}
		}
	}
	body := php.NewObject()
	body.Set("source", sent)
	body.Set("cursor", cursor)
	answer, refusedBy, err := manager.Post(ctx, "/poll-test", body)
	if refusedBy != nil || err != nil {
		return nil, refusedBy, err
	}
	result := spread(answer)
	result.Set("headers", asObject(get(result, "headers")))
	status := get(result, "status")
	ok := rules.Whole(or(status, php.Int(0))) >= 200 && rules.Whole(or(status, php.Int(0))) < 300 && blank(get(result, "error"))
	var problem php.Value
	if !ok {
		said := get(result, "error")
		if said == nil {
			shown := "?"
			if status != nil {
				shown = text(status)
			}
			said = "HTTP " + shown
		}
		problem = characters(text(said), 200)
	}
	fetched := php.NewObject()
	fetched.Set("at", stamp(nowIn(ctx)))
	fetched.Set("ok", ok)
	fetched.Set("records", php.Int(rules.Whole(or(get(result, "record_count"), php.Int(0)))))
	fetched.Set("error", problem)
	health := adapter.health()
	health.Set("last_fetch", fetched)
	if _, err := db.Exec(ctx, `update public.device_adapters set health = ?, updated_at = ? where id = ?`, document(health), wall(nowIn(ctx)), adapter.ID); err != nil {
		return nil, nil, err
	}

	return result, nil, nil
}

// ConnectionTest answers POST .../device-adapters/{adapter}/connection-test: a platform
// MQTT source's endpoint made ready, or any other source but a webhook or a polling one
// reached once.
func ConnectionTest(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceConnections); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	ctx := r.Context()
	switch adapter.sourceType() {
	case "poll":
		return api.Message(http.StatusUnprocessableEntity, "Use Fetch now to check a polling source.")
	case "webhook":
		return api.Message(http.StatusUnprocessableEntity, "Webhook sources are checked by their deliveries.")
	case "platform":
		found, refused, err := tenant(ctx, adapter.OrganizationID)
		if refused != nil || err != nil {
			return answered(refused, err)
		}
		payload, err := found.payload(ctx)
		if err != nil {
			return web.Fail(err)
		}
		body := php.NewObject()
		body.Set("tenant", payload)
		result, refused, err := manager.Post(ctx, "/provision", body)
		if refused != nil || err != nil {
			return answered(refused, err)
		}
		if err := ready(ctx, found.ID, result); err != nil {
			return web.Fail(err)
		}
		answer, _ := php.ObjectOf(result)
		var broker php.Value
		named := false
		if answer != nil {
			broker, named = answer.Get("broker_url")
		}
		if !named {
			return web.Fail(errNoBroker)
		}
		out := php.NewObject()
		out.Set("connected", true)
		out.Set("broker_url", broker)

		return data(out)
	}
	secrets, err := adapter.secrets(ctx)
	if err != nil {
		return web.Fail(err)
	}
	sent := spread(adapter.source())
	extra := spread(secrets)
	for _, key := range extra.Keys {
		sent.Set(key, extra.Values[key])
	}
	result, refused, err := manager.Post(ctx, "/connection-test", sent)
	if refused != nil || err != nil {
		return answered(refused, err)
	}

	return data(result)
}

// asObject is PHP's `(object) ($value ?? [])`: an array's keys as an object's, and any
// other value under "scalar".
func asObject(value php.Value) *php.Object {
	if value == nil {
		return php.NewObject()
	}
	if inside, isArray := php.ObjectOf(value); isArray {
		out := php.NewObject()
		for _, key := range inside.Keys {
			out.Set(key, inside.Values[key])
		}

		return out
	}
	out := php.NewObject()
	out.Set("scalar", value)

	return out
}

// blank is Laravel's blank(): null, text of only whitespace, or an empty array.
func blank(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(value) == ""
	case bool:
		return false
	}
	if inside, isArray := php.ObjectOf(value); isArray {
		return len(inside.Keys) == 0
	}

	return false
}

// text is PHP's `(string)` of a value read from JSON.
func text(value php.Value) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case bool:
		if value {
			return "1"
		}

		return ""
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		return php.FormatFloat(float64(value))
	}

	return "Array"
}

// The source keeps no cursor settings, or the manager named no broker: PHP's warning
// for the missing key, a 500.
var (
	errNoCursor = errors.New("the polling source names no cursor kind")
	errNoBroker = errors.New("the adapter manager answered without a broker URL")
)

// secondsOf is a count of seconds as a duration.
func secondsOf(seconds int64) time.Duration { return time.Duration(seconds) * time.Second }
