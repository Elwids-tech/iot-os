// Package ending ends sign-ins to other applications (spec 052, ADR-079) and writes down
// which applications to tell. It knows nothing of requests, so what ends a person's
// session here (domain/authentication) and what ends their access (domain/signin) both
// use it. An ended sign-in is renewed no more; the notice is sent later (signin.Notify),
// so an application that cannot be reached never holds up a sign-out.
package ending

import (
	"context"
	"encoding/json"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// Why a sign-in ended.
const (
	SignedOut      = "signed_out"
	Disconnected   = "disconnected"
	MemberRemoved  = "member_removed"
	ApplicationOff = "application_off"
)

// Browser ends the sign-ins a browser session made: those it lists, and those of the kept
// sign-in it came from (0 is none).
func Browser(ctx context.Context, held []string, kept int64) error {
	if len(held) == 0 && kept == 0 {
		return nil
	}
	list, err := json.Marshal(append([]string{}, held...))
	if err != nil {
		return err
	}

	return end(ctx, SignedOut, true, `(sid in (select value::uuid from jsonb_array_elements_text(?::jsonb)) or kept_sign_in_id = ?)`, string(list), kept)
}

// Person ends every sign-in of a person but those of one browser, which may be none.
func Person(ctx context.Context, user int64, but []string, butKept int64) error {
	list, err := json.Marshal(append([]string{}, but...))
	if err != nil {
		return err
	}

	return end(ctx, SignedOut, true, `user_id = ? and sid not in (select value::uuid from jsonb_array_elements_text(?::jsonb)) and kept_sign_in_id is distinct from ?`,
		user, string(list), butKept)
}

// Application ends every sign-in to an application, of one person or everybody.
func Application(ctx context.Context, application int64, user *int64, why string) error {
	return end(ctx, why, false, `sign_in_application_id = ? and (?::bigint is null or user_id = ?::bigint)`, application, user, user)
}

// end marks the live sign-ins that match, and keeps a notice for each application that
// wants one: of each sign-in, or, when a person's are all over there, one for them all.
func end(ctx context.Context, why string, each bool, which string, args ...any) error {
	at := date.Now(ctx).UTC().Truncate(time.Second)
	told := `select distinct sign_in_application_id, user_id, null::uuid as sid from ended`
	if each {
		told = `select sign_in_application_id, user_id, sid from ended`
	}
	_, err := db.Exec(ctx, `with ended as (update public.sign_in_sessions set ended_at = ?, ended_reason = ? where ended_at is null and `+which+`
			returning sign_in_application_id, user_id, sid)
		insert into public.sign_in_notices (uuid, sign_in_application_id, user_id, sid, status, next_attempt_at, created_at)
		select gen_random_uuid(), t.sign_in_application_id, t.user_id, t.sid, 'pending', ?, ? from (`+told+`) t
			join public.sign_in_applications a on a.id = t.sign_in_application_id where a.backchannel_logout_uri is not null`,
		append(append([]any{at, why}, args...), at, at)...)

	return err
}
