package tickets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/queue"

	"app/domain/branding"
	"app/support/outbox"
	"app/support/php"
	"app/support/settings"
	"app/support/smtp"
)

// Who is emailed about each ticket action (the PHP TicketNotifier, spec 015 US5): one
// delivery for each recipient, queued in the action's transaction, which holds the
// ticket lock. Access and preferences are checked again when the email is sent.

const (
	audiencePeople = "people"
	audienceTeam   = "team"
	messageDomain  = "support.iot-os.local"
	excerptLength  = 500
)

// notifyFiled is TicketNotifier::filed: every super administrator but the reporter.
func notifyFiled(ctx context.Context, t *ticket, m *message) error {
	team, err := teamOf(ctx, nil)
	if err != nil {
		return err
	}

	return queueEach(ctx, t, "filed", recipientsOf(except(team, t.ReporterID), audienceTeam), &m.ID, nil)
}

// notifyPersonReplied is TicketNotifier::personReplied: the other people on the ticket,
// and the assignee, or the whole team when nobody is assigned.
func notifyPersonReplied(ctx context.Context, t *ticket, m *message, status *event) error {
	team, err := teamOf(ctx, t.AssigneeID)
	if err != nil {
		return err
	}
	on, err := peopleOf(ctx, t)
	if err != nil {
		return err
	}
	var recipients []recipient
	set := func(id int64, audience string) {
		for i := range recipients {
			if recipients[i].id == id {
				recipients[i].audience = audience

				return
			}
		}
		recipients = append(recipients, recipient{id, audience})
	}
	for _, id := range on {
		audience := audiencePeople
		for _, member := range team {
			if member == id {
				audience = audienceTeam
			}
		}
		set(id, audience)
	}
	for _, id := range team {
		set(id, audienceTeam)
	}
	kept := recipients[:0]
	for _, one := range recipients {
		if one.id != m.AuthorID {
			kept = append(kept, one)
		}
	}
	var statusID *int64
	if status != nil {
		statusID = &status.ID
	}

	return queueEach(ctx, t, "reply", kept, &m.ID, statusID)
}

// notifyTeamActed is TicketNotifier::teamActed: a team reply, a status change or both
// in one action, to the people on the ticket.
func notifyTeamActed(ctx context.Context, t *ticket, actor int64, m *message, status *event) error {
	if m == nil && status == nil {
		return nil
	}
	on, err := peopleOf(ctx, t)
	if err != nil {
		return err
	}
	kind := "status"
	var messageID, statusID *int64
	if m != nil {
		kind, messageID = "reply", &m.ID
	}
	if status != nil {
		statusID = &status.ID
	}

	return queueEach(ctx, t, kind, recipientsOf(except(on, actor), audiencePeople), messageID, statusID)
}

// notifyParticipantAdded is TicketNotifier::participantAdded: the person tagged.
func notifyParticipantAdded(ctx context.Context, t *ticket, e *event, user, actor int64) error {
	if user == actor {
		return nil
	}

	return queueEach(ctx, t, eventParticipantAdded, []recipient{{user, audiencePeople}}, nil, &e.ID)
}

type recipient struct {
	id       int64
	audience string
}

func recipientsOf(ids []int64, audience string) []recipient {
	recipients := make([]recipient, len(ids))
	for i, id := range ids {
		recipients[i] = recipient{id, audience}
	}

	return recipients
}

func except(ids []int64, user int64) []int64 {
	var kept []int64
	for _, id := range ids {
		if id != user {
			kept = append(kept, id)
		}
	}

	return kept
}

// peopleOf is the reporter, then participants in the order they were tagged.
func peopleOf(ctx context.Context, t *ticket) ([]int64, error) {
	participants, err := participantIDs(ctx, t)
	if err != nil {
		return nil, err
	}
	on := []int64{t.ReporterID}
	for _, id := range participants {
		if id != t.ReporterID {
			on = append(on, id)
		}
	}

	return on, nil
}

// teamOf is the assignee while they are on the team, else every super administrator,
// by id.
func teamOf(ctx context.Context, assignee *int64) ([]int64, error) {
	if assignee != nil {
		found, err := db.Select[int64](ctx, `select id from public.users where is_super_admin and id = ?`, *assignee)
		if err != nil || len(found) > 0 {
			return found, err
		}
	}

	return db.Select[int64](ctx, `select id from public.users where is_super_admin order by id`)
}

// queueEach is TicketNotifier::queueEach: a delivery and its job for each recipient
// not already told of the action.
func queueEach(ctx context.Context, t *ticket, kind string, recipients []recipient, messageID, eventID *int64) error {
	dash := func(id *int64) string {
		if id == nil {
			return "-"
		}

		return itoa(*id)
	}
	sum := sha256.Sum256([]byte(itoa(t.ID) + ":" + kind + ":" + dash(messageID) + ":" + dash(eventID)))
	key := hex.EncodeToString(sum[:])
	at := now(ctx)
	for _, one := range recipients {
		known, err := db.Select[int](ctx, `select 1 from public.support_ticket_email_deliveries where action_key = ? and user_id = ? limit 1`, key, one.id)
		if err != nil {
			return err
		}
		if len(known) > 0 {
			continue
		}
		ids, err := db.Select[int64](ctx, `insert into public.support_ticket_email_deliveries (ticket_id, user_id, action_key, audience, kind, message_id, event_id,
				status, created_at, updated_at) values (?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?) returning id`,
			t.ID, one.id, key, one.audience, kind, messageID, eventID, at, at)
		if err != nil {
			return err
		}
		if err := outbox.Dispatch(ctx, DeliverTicketEmail{Delivery: ids[0]}); err != nil {
			return err
		}
	}

	return nil
}

// DeliverTicketEmail is the PHP job of that name on the alerts queue: it sends one
// ticket email once the recipient may still have it.
type DeliverTicketEmail struct {
	Delivery int64 `json:"deliveryId"`
}

func (DeliverTicketEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "alerts",
		Tries:   3,
		Backoff: []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute},
		Timeout: 30 * time.Second,
	}
}

type delivery struct {
	ID        int64
	TicketID  int64
	UserID    int64
	Audience  string
	Kind      string
	MessageID *int64
	EventID   *int64
	Status    string
}

// recipientRow is what the job checks of the person it would email.
type recipientRow struct {
	Email        string
	Verified     bool
	IsSuperAdmin bool
	EmailEnabled *bool
	TicketEmail  *bool
}

func (j DeliverTicketEmail) Handle(ctx context.Context) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		found, err := db.Select[delivery](ctx, `select id, ticket_id, user_id, audience, kind, message_id, event_id, status
			from public.support_ticket_email_deliveries where id = ? for update`, j.Delivery)
		if err != nil || len(found) == 0 || found[0].Status != "pending" {
			return err
		}
		d := found[0]
		t, err := find(ctx, d.TicketID, false)
		if err != nil {
			return err
		}
		users, err := db.Select[recipientRow](ctx, `select u.email, u.email_verified_at is not null as verified, u.is_super_admin, p.email_enabled, p.ticket_email
			from public.users u left join public.notification_preferences p on p.user_id = u.id where u.id = ?`, d.UserID)
		if err != nil {
			return err
		}
		var m *mailMessage
		if d.MessageID != nil {
			messages, err := db.Select[mailMessage](ctx, `select m.id, m.body, m.internal, u.name as author_name from public.support_ticket_messages m
				left join public.users u on u.id = m.author_id where m.id = ?`, *d.MessageID)
			if err != nil {
				return err
			}
			if len(messages) > 0 {
				m = &messages[0]
			}
		}
		var e *mailEvent
		if d.EventID != nil {
			events, err := db.Select[mailEvent](ctx, `select e.kind, e."from"::text as "from", e."to"::text as "to", u.name as actor_name
				from public.support_ticket_events e left join public.users u on u.id = e.actor_id where e.id = ?`, *d.EventID)
			if err != nil {
				return err
			}
			if len(events) > 0 {
				e = &events[0]
			}
		}
		team := d.Audience == audienceTeam
		allowed := t != nil && len(users) > 0 && users[0].Verified && wantsTicketEmail(users[0]) &&
			(m == nil || team || !m.Internal) && (d.MessageID == nil || m != nil) && (d.EventID == nil || e != nil)
		if allowed {
			if team {
				allowed = users[0].IsSuperAdmin
			} else if allowed, err = canSeeAsPerson(ctx, d.UserID, t); err != nil {
				return err
			}
		}
		at := now(ctx)
		if !allowed {
			_, err := db.Exec(ctx, `update public.support_ticket_email_deliveries set status = 'cancelled', updated_at = ? where id = ?`, at, d.ID)

			return err
		}
		message, err := activityMail(ctx, t, d, team, m, e)
		if err != nil {
			return err
		}
		message.To = []mail.Address{{Email: users[0].Email}}
		if err := mail.Send(ctx, message); err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update public.support_ticket_email_deliveries set status = 'sent', sent_at = ?, updated_at = ? where id = ?`, at, at, d.ID)

		return err
	})
}

// Failed gives up on a delivery still waiting.
func (j DeliverTicketEmail) Failed(ctx context.Context, _ error) error {
	_, err := db.Exec(ctx, `update public.support_ticket_email_deliveries set status = 'failed', updated_at = ? where id = ? and status = 'pending'`,
		now(ctx), j.Delivery)

	return err
}

// wantsTicketEmail is Preferences::ticketEmail: on until the person switches email or
// ticket email off.
func wantsTicketEmail(user recipientRow) bool {
	return (user.EmailEnabled == nil || *user.EmailEnabled) && (user.TicketEmail == nil || *user.TicketEmail)
}

type mailMessage struct {
	ID         int64
	Body       string
	Internal   bool
	AuthorName *string
}

type mailEvent struct {
	Kind      string
	From      *string
	To        *string
	ActorName *string
}

// activityMail is TicketActivityMail: plain text about one action, quoting at most 500
// characters of a reply and never an internal note, an attachment or the priority.
func activityMail(ctx context.Context, t *ticket, d delivery, team bool, m *mailMessage, e *mailEvent) (mail.Message, error) {
	organization, err := db.Select[struct {
		UUID             string
		Name             string
		BillingAccountID *int64
	}](ctx, `select uuid::text as uuid, name, billing_account_id from public.organizations where id = ? and deleted_at is null`, t.OrganizationID)
	if err != nil {
		return mail.Message{}, err
	}
	author, actor := "Someone", "Someone"
	if m != nil && m.AuthorName != nil {
		author = *m.AuthorName
	}
	if e != nil && e.ActorName != nil {
		actor = *e.ActorName
	}
	statusLine := func() string {
		label := func(stored *string) string {
			var status string
			if stored != nil {
				_ = json.Unmarshal([]byte(*stored), &status)
			}
			if known, ok := statusLabel(status); ok {
				return known
			}

			return "unknown"
		}
		var from, to *string
		if e != nil {
			from, to = e.From, e.To
		}

		return "Changed the status from " + label(from) + " to " + label(to)
	}
	var lead string
	switch d.Kind {
	case "filed":
		in := "a deleted organization"
		if len(organization) > 0 {
			in = organization[0].Name
		}
		lead = author + " filed a new " + strings.ToLower(typeLabel(t.Type)) + " in " + in + ":"
	case "reply":
		lead = author + " replied:"
	case "status":
		line := statusLine()
		lead = actor + " " + strings.ToLower(line[:1]) + line[1:] + "."
	case eventParticipantAdded:
		lead = actor + " added you to this ticket. You can now read it and reply."
	default:
		lead = "There is new activity on this ticket."
	}
	body := ""
	attachments := 0
	if m != nil {
		body = m.Body
		counted, err := db.Select[int](ctx, `select count(*) from public.support_ticket_attachments where message_id = ?`, m.ID)
		if err != nil {
			return mail.Message{}, err
		}
		attachments = counted[0]
	}
	excerpt := php.Limit(strings.Trim(body, " \t\n\r\x00\x0B"), excerptLength)
	var link string
	if team {
		link = strings.TrimRight(settings.From(ctx).Admin, "/") + "/tickets/" + t.UUID
	} else {
		portal := settings.From(ctx).Portal
		var account *int64
		organizationUUID := ""
		if len(organization) > 0 {
			account, organizationUUID = organization[0].BillingAccountID, organization[0].UUID
		}
		if address, err := branding.MainURL(ctx, account); err == nil && address != nil {
			portal = strings.TrimRight(*address, "/")
		} else if err != nil {
			return mail.Message{}, err
		}
		link = portal + "/organizations/" + organizationUUID + "/support/" + t.UUID
	}
	footer := "You receive this because you are on this ticket. Switch ticket emails off in Settings → Email."
	if team {
		footer = "You receive this because you are a super administrator. Switch ticket emails off in Settings → Email."
	}

	// resources/views/support/ticket-email.blade.php
	var text strings.Builder
	text.WriteString(lead + "\n")
	if excerpt != "" {
		text.WriteString("\n" + excerpt + "\n")
	}
	if attachments > 0 {
		noun := "attachments"
		if attachments == 1 {
			noun = "attachment"
		}
		text.WriteString("\n(" + itoa(int64(attachments)) + " " + noun + " on the ticket)\n")
	}
	if d.Kind != "status" && e != nil && e.Kind == eventStatus {
		text.WriteString("\n" + statusLine() + ".\n")
	}
	text.WriteString("\nOpen the ticket: " + link + "\n\n" + footer + "\n")

	thread := "ticket-" + t.UUID + "@" + messageDomain
	message := mail.Message{
		Subject: "[#" + itoa(t.ID) + "] " + t.Title,
		Text:    text.String(),
		Headers: map[string]string{"References": "<" + thread + ">", "In-Reply-To": "<" + thread + ">"},
		Options: []mail.TransportOption{smtp.MessageID{ID: "ticket-delivery-" + itoa(d.ID) + "@" + messageDomain}},
	}
	if !team && len(organization) > 0 && organization[0].BillingAccountID != nil {
		brands, err := branding.InEffect(ctx, []int64{*organization[0].BillingAccountID})
		if err != nil {
			return mail.Message{}, err
		}
		if brand, has := brands[*organization[0].BillingAccountID]; has {
			message.From = mail.Address{Email: settings.From(ctx).MailFrom, Name: brand.ProductName}
		}
	}

	return message, nil
}
