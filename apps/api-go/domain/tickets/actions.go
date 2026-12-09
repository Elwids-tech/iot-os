package tickets

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Every change to a ticket (the PHP Tickets service). Each action locks the ticket,
// appends to its timeline, keeps the activity columns that drive unread marks and the
// team's queue, and queues the emails it causes, all in one transaction.

// now is the time an action happens, to the second as Laravel stores it.
func now(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// filing is what a member files.
type filing struct {
	ClientID string
	Type     string
	Title    string
	Body     *string
	// Context is what the browser said, as json_encode stores it, or nil.
	Context *string
}

// bodyOf is Tickets::body: the message with trailing space cut, which must say
// something unless files come with it.
func bodyOf(body *string, files []*rules.Upload) (string, *web422) {
	text := ""
	if body != nil {
		text = strings.TrimRight(*body, " \t\n\r\x00\x0B")
	}
	if strings.Trim(text, " \t\n\r\x00\x0B") == "" && len(files) == 0 {
		return "", &web422{"body", "Write a message or attach a file."}
	}

	return text, nil
}

// web422 is a ValidationException::withMessages of one field.
type web422 struct{ field, message string }

// file is Tickets::file. Sending the same client id again returns the ticket it made.
func file(ctx context.Context, reporter *authentication.User, organization int64, values filing, files []*rules.Upload) (*ticket, error) {
	body, refused := bodyOf(values.Body, files)
	if refused != nil {
		return nil, input.Refuse(api.Refused(refused.field, refused.message))
	}
	checked, err := check(files)
	if err != nil {
		return nil, err
	}
	if existing, err := filedBefore(ctx, reporter.ID, values, body); existing != nil || err != nil {
		return existing, err
	}
	var written []string
	var made *ticket
	err = db.Transaction(ctx, func(ctx context.Context) error {
		at := now(ctx)
		ids, err := db.Select[int64](ctx, `insert into public.support_tickets (uuid, organization_id, reporter_id, client_id, type, title, status, priority,
				context, revision, awaiting_team, last_activity_at, last_public_activity_at, last_public_actor_id, sequence, public_sequence, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?::uuid, ?, ?, 'new', 'normal', ?::json, 1, true, ?, ?, ?, 1, 1, ?, ?) returning id`,
			organization, reporter.ID, values.ClientID, values.Type, values.Title, values.Context, at, at, reporter.ID, at, at)
		if err != nil {
			return err
		}
		if made, err = find(ctx, ids[0], false); err != nil {
			return err
		}
		message, err := addMessage(ctx, made, reporter.ID, body, false, false, values.ClientID, at)
		if err != nil {
			return err
		}
		if err := storeAttachments(ctx, made, message, checked, &written); err != nil {
			return err
		}
		if _, err := addEvent(ctx, made, &reporter.ID, eventCreated, nil, nil, nil, nil, at); err != nil {
			return err
		}
		if err := seen(ctx, reporter.ID, made, at); err != nil {
			return err
		}

		return notifyFiled(ctx, made, message)
	})
	if err != nil {
		discard(ctx, written)
		if uniqueViolation(err) {
			// Two identical submissions raced; the first one won.
			if existing, again := filedBefore(ctx, reporter.ID, values, body); existing != nil || again != nil {
				return existing, again
			}
		}

		return nil, err
	}

	return made, nil
}

// filedBefore is the ticket this person filed under the client id, which must be the
// same ticket.
func filedBefore(ctx context.Context, reporter int64, values filing, body string) (*ticket, error) {
	found, err := db.Select[ticket](ctx, `select `+ticketColumns+` from public.support_tickets where reporter_id = ? and client_id = ?::uuid limit 1`, reporter, values.ClientID)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	first, err := db.Select[string](ctx, `select body from public.support_ticket_messages where ticket_id = ? order by id limit 1`, found[0].ID)
	if err != nil {
		return nil, err
	}
	if found[0].Type != values.Type || found[0].Title != values.Title || len(first) == 0 || first[0] != body {
		return nil, input.Refuse(api.Message(http.StatusConflict, "This ticket id was already used for a different ticket."))
	}

	return &found[0], nil
}

// message is a row of support_ticket_messages that an action wrote.
type message struct {
	ID       int64
	UUID     string
	AuthorID int64
	Body     string
	Internal bool
}

func addMessage(ctx context.Context, t *ticket, author int64, body string, internal, fromTeam bool, clientID string, at time.Time) (*message, error) {
	found, err := db.Select[message](ctx, `insert into public.support_ticket_messages (uuid, ticket_id, author_id, body, internal, from_team, client_id, created_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?::uuid, ?) returning id, uuid::text as uuid, author_id, body, internal`,
		t.ID, author, body, internal, fromTeam, clientID, at)
	if err != nil {
		return nil, err
	}

	return &found[0], nil
}

// event is a row of support_ticket_events that an action wrote.
type event struct {
	ID       int64
	Kind     string
	From     *string
	To       *string
	Internal bool
}

// addEvent appends a change to the timeline; from and to are stored as json_encode
// writes them.
func addEvent(ctx context.Context, t *ticket, actor *int64, kind string, from, to any, cause *string, messageID *int64, at time.Time) (*event, error) {
	stored := func(value any) *string {
		if value == nil {
			return nil
		}
		var text string
		switch value := value.(type) {
		case *person:
			if value == nil {
				return nil
			}
			object := php.NewObject()
			object.Set("id", php.Int(value.ID))
			object.Set("name", value.Name)
			text = php.EncodeStored(object, false)
		case string:
			text = php.EncodeStored(value, false)
		}

		return &text
	}
	found, err := db.Select[event](ctx, `insert into public.support_ticket_events (ticket_id, actor_id, kind, "from", "to", internal, cause, message_id, created_at)
		values (?, ?, ?, ?::json, ?::json, ?, ?, ?, ?) returning id, kind, "from"::text as "from", "to"::text as "to", internal`,
		t.ID, actor, kind, stored(from), stored(to), internalEvent(kind), cause, messageID, at)
	if err != nil {
		return nil, err
	}

	return &found[0], nil
}

// changeStatus is Tickets::changeStatus: a closed ticket keeps the time it first closed.
func changeStatus(ctx context.Context, t *ticket, actor int64, to string, at time.Time, cause *string, messageID *int64) (*event, error) {
	from := t.Status
	t.Status = to
	switch {
	case !isOpen(to) && isOpen(from):
		closed := at
		t.ClosedAt = &closed
	case isOpen(to):
		t.ClosedAt = nil
	}

	return addEvent(ctx, t, &actor, eventStatus, from, to, cause, messageID, at)
}

// touch is Tickets::touch: one more action on the ticket, and the person who acted has
// seen it.
func touch(ctx context.Context, t *ticket, actor int64, at time.Time, public bool) error {
	t.Sequence++
	t.LastActivityAt = at
	if public {
		t.PublicSequence++
		t.LastPublicActivityAt = at
		t.LastPublicActorID = &actor
	}
	if err := save(ctx, t, at); err != nil {
		return err
	}

	return seen(ctx, actor, t, at)
}

// save writes the ticket's columns an action changes, as Eloquent's save does with
// a fresh updated_at.
func save(ctx context.Context, t *ticket, at time.Time) error {
	t.UpdatedAt = at
	_, err := db.Exec(ctx, `update public.support_tickets set type = ?, title = ?, status = ?, priority = ?, assignee_id = ?, revision = ?, awaiting_team = ?,
			last_activity_at = ?, last_public_activity_at = ?, last_public_actor_id = ?, sequence = ?, public_sequence = ?, closed_at = ?, updated_at = ?
		where id = ?`, t.Type, t.Title, t.Status, t.Priority, t.AssigneeID, t.Revision, t.AwaitingTeam,
		t.LastActivityAt, t.LastPublicActivityAt, t.LastPublicActorID, t.Sequence, t.PublicSequence, t.ClosedAt, at, t.ID)

	return err
}

// seen is Tickets::seen: whoever acted has read the ticket up to their own action.
func seen(ctx context.Context, user int64, t *ticket, at time.Time) error {
	_, err := db.Exec(ctx, `insert into public.support_ticket_reads (ticket_id, user_id, sequence, public_sequence, read_at) values (?, ?, ?, ?, ?)
		on conflict (ticket_id, user_id) do update set sequence = excluded.sequence, public_sequence = excluded.public_sequence, read_at = excluded.read_at`,
		t.ID, user, t.Sequence, t.PublicSequence, at)

	return err
}

// replying is a reply as it was sent.
type replying struct {
	ClientID string
	Body     *string
}

// reply is Tickets::reply for a reporter or participant: a person's reply reopens a
// resolved ticket and answers a request for information.
func reply(ctx context.Context, author *authentication.User, t *ticket, values replying, files []*rules.Upload) error {
	body, refused := bodyOf(values.Body, files)
	if refused != nil {
		return input.Refuse(api.Refused(refused.field, refused.message))
	}
	checked, err := check(files)
	if err != nil {
		return err
	}
	if sent, err := sentBefore(ctx, author.ID, t, values.ClientID, body, false); sent || err != nil {
		return err
	}
	var written []string
	err = db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := find(ctx, t.ID, true)
		if err != nil {
			return err
		}
		if locked.Status == statusDeclined {
			return input.Refuse(api.Refused("body", "This ticket was declined, so it takes no more replies. File a new ticket about it instead."))
		}
		if err := ensureRoom(ctx, locked, len(checked)); err != nil {
			return err
		}
		at := now(ctx)
		message, err := addMessage(ctx, locked, author.ID, body, false, false, values.ClientID, at)
		if err != nil {
			return err
		}
		if err := storeAttachments(ctx, locked, message, checked, &written); err != nil {
			return err
		}
		var status *event
		if locked.Status == statusNeedsInfo || locked.Status == statusResolved {
			cause := "reply"
			if status, err = changeStatus(ctx, locked, author.ID, statusInReview, at, &cause, &message.ID); err != nil {
				return err
			}
			locked.Revision++
		}
		locked.AwaitingTeam = true
		if err := touch(ctx, locked, author.ID, at, true); err != nil {
			return err
		}

		return notifyPersonReplied(ctx, locked, message, status)
	})
	if err != nil {
		discard(ctx, written)
		if uniqueViolation(err) {
			if sent, again := sentBefore(ctx, author.ID, t, values.ClientID, body, false); sent || again != nil {
				return again
			}
		}
	}

	return err
}

// sentBefore is whether this person already sent the message under the client id,
// which must be the same message.
func sentBefore(ctx context.Context, author int64, t *ticket, clientID, body string, internal bool) (bool, error) {
	found, err := db.Select[struct {
		TicketID int64
		Body     string
		Internal bool
	}](ctx, `select ticket_id, body, internal from public.support_ticket_messages where author_id = ? and client_id = ?::uuid limit 1`, author, clientID)
	if err != nil || len(found) == 0 {
		return false, err
	}
	if found[0].TicketID != t.ID || found[0].Body != body || found[0].Internal != internal {
		return false, input.Refuse(api.Message(http.StatusConflict, "This message id was already used for a different message."))
	}

	return true, nil
}

// rename is Tickets::update for the reporter: a new title, or the ticket closed as
// resolved.
func rename(ctx context.Context, actor *authentication.User, t *ticket, title *string, status *string) (*ticket, error) {
	var changed *ticket
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := find(ctx, t.ID, true)
		if err != nil {
			return err
		}
		changed = locked
		at := now(ctx)
		events := 0
		if status != nil && *status != locked.Status {
			if _, err := changeStatus(ctx, locked, actor.ID, *status, at, nil, nil); err != nil {
				return err
			}
			events++
		}
		if title != nil && *title != locked.Title {
			if _, err := addEvent(ctx, locked, &actor.ID, eventTitle, locked.Title, *title, nil, nil, at); err != nil {
				return err
			}
			locked.Title = *title
			events++
		}
		if events == 0 {
			return nil
		}
		locked.Revision++

		return touch(ctx, locked, actor.ID, at, true)
	})

	return changed, err
}

// tag is Tickets::addParticipant.
func tag(ctx context.Context, actor *authentication.User, t *ticket, user int64) (*ticket, error) {
	var changed *ticket
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := find(ctx, t.ID, true)
		if err != nil {
			return err
		}
		changed = locked
		member, err := isMember(ctx, user, locked.OrganizationID)
		if err != nil {
			return err
		}
		if !member {
			return input.Refuse(api.Refused("user_id", "Only members of this ticket's organization can be added."))
		}
		participants, err := participantIDs(ctx, locked)
		if err != nil {
			return err
		}
		for _, id := range participants {
			if id == user {
				return nil
			}
		}
		if user == locked.ReporterID {
			return nil
		}
		if len(participants) >= maxParticipants {
			return input.Refuse(api.Refused("user_id", "A ticket can have "+strconv.Itoa(maxParticipants)+" people tagged."))
		}
		at := now(ctx)
		if _, err := db.Exec(ctx, `insert into public.support_ticket_participants (ticket_id, user_id, added_by, created_at) values (?, ?, ?, ?)`,
			locked.ID, user, actor.ID, at); err != nil {
			return err
		}
		added, err := personOf(ctx, &user)
		if err != nil {
			return err
		}
		event, err := addEvent(ctx, locked, &actor.ID, eventParticipantAdded, nil, added, nil, nil, at)
		if err != nil {
			return err
		}
		if err := touch(ctx, locked, actor.ID, at, true); err != nil {
			return err
		}

		return notifyParticipantAdded(ctx, locked, event, user, actor.ID)
	})

	return changed, err
}

// untag is Tickets::removeParticipant: someone removed, or leaving themself.
func untag(ctx context.Context, actor *authentication.User, t *ticket, user int64) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := find(ctx, t.ID, true)
		if err != nil {
			return err
		}
		removed, err := db.Exec(ctx, `delete from public.support_ticket_participants where id = (
			select id from public.support_ticket_participants where ticket_id = ? and user_id = ? order by id limit 1)`, locked.ID, user)
		if err != nil {
			return err
		}
		if count, err := removed.RowsAffected(); err != nil || count == 0 {
			if err != nil {
				return err
			}

			return input.Refuse(api.Message(http.StatusNotFound, "This person is not tagged on the ticket."))
		}
		at := now(ctx)
		kind := eventParticipantRemoved
		if actor.ID == user {
			kind = eventParticipantLeft
		}
		gone, err := personOf(ctx, &user)
		if err != nil {
			return err
		}
		if _, err := addEvent(ctx, locked, &actor.ID, kind, gone, nil, nil, nil, at); err != nil {
			return err
		}

		return touch(ctx, locked, actor.ID, at, true)
	})
}

// markRead is Tickets::markRead for a person: the public activity up to the sequence
// their page showed, when one is given, so what arrived after it loaded stays unread.
func markRead(ctx context.Context, user int64, t *ticket, shown *int64) error {
	fresh, err := find(ctx, t.ID, false)
	if err != nil {
		return err
	}
	upTo := fresh.PublicSequence
	if shown != nil && *shown < upTo {
		upTo = *shown
	}
	rows, err := db.Select[struct {
		Sequence       int64
		PublicSequence int64
	}](ctx, `select sequence, public_sequence from public.support_ticket_reads where ticket_id = ? and user_id = ?`, fresh.ID, user)
	if err != nil {
		return err
	}
	var sequence int64
	if len(rows) > 0 {
		if rows[0].PublicSequence >= upTo {
			return nil
		}
		sequence = rows[0].Sequence
	}
	_, err = db.Exec(ctx, `insert into public.support_ticket_reads (ticket_id, user_id, sequence, public_sequence, read_at) values (?, ?, ?, ?, ?)
		on conflict (ticket_id, user_id) do update set sequence = excluded.sequence, public_sequence = excluded.public_sequence, read_at = excluded.read_at`,
		fresh.ID, user, sequence, upTo, now(ctx))

	return err
}

// uniqueViolation is whether the database refused a row it already has.
func uniqueViolation(err error) bool {
	var coded interface{ SQLState() string }

	return errors.As(err, &coded) && coded.SQLState() == "23505"
}

// encodedContext is the browser's context as the PHP application stores it.
func encodedContext(value php.Value) *string {
	if value == nil {
		return nil
	}
	text := php.EncodeStored(value, false)

	return &text
}
