package devices

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/runtime"
)

// The shared runtime's health as a portal shows it (spec 041, T065): the PHP
// application's RuntimeStatusController and RuntimeStatus::current. Broker and tenant
// details stay out because the runtime is shared; any member may read it.

// runtimeStatusKey is the key RuntimeStatus keeps its answer under, for ten seconds.
const (
	runtimeStatusKey = "devices.runtime-status"
	runtimeStatusTTL = 10 * time.Second
)

// runtimeStatusView is what a portal is told, in PHP's order.
type runtimeStatusView struct {
	State           string  `json:"state"`
	LiveData        string  `json:"live_data"`
	Automations     string  `json:"automations"`
	AutomationFault *string `json:"automation_fault"`
	Since           *string `json:"since"`
	CheckedAt       string  `json:"checked_at"`
}

// RuntimeStatus answers GET /v1/organizations/{organization}/runtime-status. The
// organization only scopes access: the middleware has let its members in.
func RuntimeStatus(r *web.Request) *web.Response {
	view, err := cache.Remember(r.Context(), runtimeStatusKey, runtimeStatusTTL, askRuntimeStatus)
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}

	return web.JSON(map[string]runtimeStatusView{"data": view})
}

// CurrentRuntimeState is the runtime's state as asked now, past what is kept: `unknown` when
// that fails.
func CurrentRuntimeState(ctx context.Context) string {
	view, err := askRuntimeStatus(ctx)
	if err != nil {
		return "unknown"
	}

	return view.State
}

// askRuntimeStatus is the summary of the runtime's own status. A runtime that cannot
// answer is unavailable; what it rejects as invalid (422) is passed on, as the
// ValidationException RuntimeClient throws is, and nothing is kept.
func askRuntimeStatus(ctx context.Context) (runtimeStatusView, error) {
	checked := api.Time(date.Now(ctx))
	answer, refused, err := runtime.Get(ctx, "/internal/status", nil)
	if err != nil {
		return runtimeStatusView{}, err
	}
	if refused != nil {
		if refused.Status == http.StatusUnprocessableEntity {
			return runtimeStatusView{}, input.Refuse(refused)
		}

		return runtimeStatusView{State: "unavailable", LiveData: "unavailable", Automations: "unknown", CheckedAt: checked}, nil
	}

	status, _ := php.ObjectOf(answer)
	text := func(object *php.Object, key string) (string, bool) {
		if object == nil {
			return "", false
		}
		value, _ := object.Get(key)
		found, isText := value.(string)

		return found, isText
	}
	// `(array) ($status['workflows'] ?? [])`: anything but an array is an array of
	// itself, with no keys of a status.
	var workflows *php.Object
	if status != nil {
		value, _ := status.Get("workflows")
		workflows, _ = php.ObjectOf(value)
	}
	var fault *php.Object
	if workflows != nil {
		value, _ := workflows.Get("fault")
		fault, _ = php.ObjectOf(value)
	}

	storage, _ := text(status, "storage")
	messaging, _ := text(status, "messaging")
	view := runtimeStatusView{LiveData: "unavailable", Automations: "unknown", CheckedAt: checked}
	if storage == "ok" && messaging == "ok" {
		view.LiveData = "available"
	}
	if state, isText := text(workflows, "state"); isText && (state == "running" || state == "delayed" || state == "paused") {
		view.Automations = state
	}
	switch {
	case storage != "ok":
		view.State = "unavailable"
	case view.LiveData == "available" && view.Automations != "paused":
		view.State = "operational"
	default:
		view.State = "degraded"
	}
	if code, isText := text(fault, "code"); isText {
		view.AutomationFault = &code
	}
	if since, isText := text(fault, "since"); isText {
		view.Since = &since
	}

	return view, nil
}
