// Package audit writes the platform's audit trail (ADR-028) in the shape the PHP
// application writes and reads it: one row of `public.activity_log` per event, as its
// `App\Domain\Audit\Services\ActivityLog::record` leaves it (spec 041, T048).
package audit

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// logName is the PHP application's `activitylog.default_log_name`.
const logName = "audit"

// secret is the PHP application's ActivityChanges::SECRET: keys whose values are never
// recorded, at any depth.
var secret = regexp.MustCompile(`(?i)^(.*_)?(password|secret|token|api_key|private_key|client_secret|credentials?)$`)

// Subject is the row acted on. Type is its PHP class (package php) and ID its key; UUID
// and Name are what the PHP application takes from it: its `uuid`, and the first of its
// `display_name`, `name`, `title` and `email` that is not blank.
type Subject struct {
	Type string
	ID   int64
	UUID string
	Name string
}

// Entry is one event.
type Entry struct {
	// Action is the event code, such as `person.recovery_code_used`.
	Action string
	// Organization whose data changed; nil at platform level.
	Organization *int64
	// Actor is the person who did it; nil for the server.
	Actor *int64
	// Subject is the row acted on, or SubjectUUID when only its UUID is at hand.
	Subject     *Subject
	SubjectUUID string
	// Details describe the action. Secret-looking keys are dropped.
	Details map[string]any
	// Changed and Old are the fields an edit changed, new values and old.
	Changed, Old map[string]any
	// ImpersonatedBy is the super administrator acting as the actor, if any.
	ImpersonatedBy *int64
}

// actingKey holds the super administrator acting as the signed-in person this request.
type actingKey struct{}

type acting struct{ person, impersonator int64 }

// ActingAs marks a request in which a super administrator acts as the signed-in person:
// what that person is recorded doing carries `impersonated_by` (ActivityLog::impersonator).
func ActingAs(ctx context.Context, person, impersonator int64) context.Context {
	return context.WithValue(ctx, actingKey{}, acting{person, impersonator})
}

// userClass is the class PHP names a causer by.
const userClass = `App\Domain\Shared\Models\User`

// Record writes the event. Call it inside the transaction of the change it describes,
// so a rolled-back change leaves no event.
func Record(ctx context.Context, entry Entry) error {
	details := scrub(entry.Details)
	// What Within added comes first, and the event's own details win.
	if within, _ := ctx.Value(withinKey{}).(map[string]any); len(within) > 0 {
		merged := scrub(within)
		for key, value := range details {
			merged[key] = value
		}
		details = merged
	}
	impersonator := entry.ImpersonatedBy
	if acting, ok := ctx.Value(actingKey{}).(acting); ok && impersonator == nil && entry.Actor != nil && *entry.Actor == acting.person {
		impersonator = &acting.impersonator
	}
	if impersonator != nil && entry.Actor != nil {
		details["impersonated_by"] = *impersonator
	}
	// An empty collection is stored as `[]`, as the PHP application stores it.
	var properties any = details
	if len(details) == 0 {
		properties = []any{}
	}
	propertiesJSON, err := json.Marshal(properties)
	if err != nil {
		return err
	}

	var changes *string
	if changed := scrub(entry.Changed); len(changed) > 0 {
		encoded, err := json.Marshal(map[string]any{"attributes": changed, "old": scrub(entry.Old)})
		if err != nil {
			return err
		}
		text := string(encoded)
		changes = &text
	}

	var causerType *string
	if entry.Actor != nil {
		class := userClass
		causerType = &class
	}
	var subjectType, subjectUUID, subjectName *string
	var subjectID *int64
	switch {
	case entry.Subject != nil:
		subjectType, subjectID = &entry.Subject.Type, &entry.Subject.ID
		subjectUUID = present(entry.Subject.UUID)
		subjectName = present(name(entry.Subject.Name))
	case entry.SubjectUUID != "":
		subjectUUID = &entry.SubjectUUID
	}

	// Laravel writes `now()` to the second.
	now := date.Now(ctx).UTC().Truncate(time.Second)
	_, err = db.Exec(ctx, `insert into public.activity_log
		(log_name, description, subject_type, subject_id, subject_uuid, subject_name, event,
		 causer_type, causer_id, organization_id, attribute_changes, properties, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?)`,
		logName, entry.Action, subjectType, subjectID, subjectUUID, subjectName, entry.Action,
		causerType, entry.Actor, entry.Organization, changes, string(propertiesJSON), now, now)

	return err
}

type withinKey struct{}

// Within adds details to every event recorded with the context it returns, as
// ActivityLog::within does: a partner application's name beside what a person did
// through it (ADR-033).
func Within(ctx context.Context, details map[string]any) context.Context {
	merged := map[string]any{}
	if before, _ := ctx.Value(withinKey{}).(map[string]any); before != nil {
		for key, value := range before {
			merged[key] = value
		}
	}
	for key, value := range details {
		merged[key] = value
	}

	return context.WithValue(ctx, withinKey{}, merged)
}

// scrub drops secret-looking keys at any depth, as ActivityChanges::scrub does.
func scrub(values map[string]any) map[string]any {
	kept := make(map[string]any, len(values))
	for key, value := range values {
		if secret.MatchString(key) {
			continue
		}
		kept[key] = scrubValue(value)
	}

	return kept
}

func scrubValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		return scrub(value)
	case []any:
		list := make([]any, len(value))
		for i, item := range value {
			list[i] = scrubValue(item)
		}

		return list
	}

	return value
}

// name is a subject's name as the PHP application keeps it: trimmed as PHP's trim()
// trims, at most 255 characters.
func name(value string) string {
	value = strings.Trim(value, " \t\n\r\v\x00")
	if utf8.RuneCountInString(value) > 255 {
		value = string([]rune(value)[:255])
	}

	return value
}

func present(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}
