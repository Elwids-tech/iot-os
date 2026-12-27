package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"

	"app/domain/tickets"
	"app/support/smtp"
	"app/tests"
)

// Support tickets for the people on them (spec 015, spec 041 T081): members file them
// with screenshots and PDFs, tag colleagues, reply and leave, at the times the PHP
// application answered at, and everyone on a ticket and the team are emailed as the
// alerts worker sent the PHP application's emails.
func Test_v1_organizations_tickets(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	mails := mailtest.New(client)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "tickets.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	// The application's role may not move a sequence: its owner does, outside the test's
	// transaction (a sequence ignores transactions anyway).
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, tests.AdminURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, setup); err != nil {
		t.Fatal(err)
	}
	owner.Close(ctx)
	clock := func(at time.Time) { client.TravelTo(at) }
	rewrite := map[string]string{}
	browser := func() *tests.Browser {
		opened := tests.NewBrowser(t, client.Client)
		opened.Clock, opened.Learn, opened.Rewrite = clock, true, rewrite

		return opened
	}

	vik := browser()
	vik.Replay("tickets.login.viewer.csrf-cookie")
	vik.Replay("tickets.login.viewer")
	vik.Replay("tickets.index.empty")
	for _, name := range []string{"empty", "invalid", "context", "title", "title-long", "blank", "context-list", "svg", "many", "nameless", "throttled"} {
		vik.Replay("tickets.store." + name)
	}

	asha := browser()
	asha.Replay("tickets.login.admin.csrf-cookie")
	asha.Replay("tickets.login.admin")
	for _, name := range []string{"store", "store.again", "store.reused", "store.feature", "store.improvement", "store.declined", "store.waiting"} {
		asha.Replay("tickets." + name)
	}
	var statuses string
	if err := json.Unmarshal(tests.Recorded(t, "tickets.statuses").Request.Body, &statuses); err != nil {
		t.Fatal(err)
	}
	exec(t, client, statuses)
	for _, name := range []string{"people", "people.search", "people.invalid", "tag.viewer", "tag.again", "tag.reporter", "tag.stranger", "tag.missing",
		"tag.twostep", "tag.declined", "update.title", "update.same", "update.invalid", "update.resolve", "update.closed", "reply.declined", "reply.invalid",
		"reply.needs-info", "reply.again", "reply.reused", "reply.missing", "attachment.image", "attachment.pdf", "attachment.elsewhere", "attachment.missing",
		"index.all", "index.open", "index.closed", "index.bug", "index.number", "index.search", "index.number-bare", "index.invalid", "index.page",
		"show", "summary"} {
		asha.Replay("tickets." + name)
	}
	for _, name := range []string{"summary", "index", "show", "read.invalid", "read.part", "summary.part", "read", "read.behind", "reply", "update",
		"people", "tag", "untag", "declined", "leave", "gone", "unfiled", "leave.again"} {
		vik.Replay("tickets.viewer." + name)
	}
	for _, name := range []string{"untag", "untag.absent", "elsewhere", "show.after"} {
		asha.Replay("tickets." + name)
	}

	nora := browser()
	nora.Replay("tickets.login.nobody.csrf-cookie")
	nora.Replay("tickets.login.nobody")
	nora.Replay("tickets.outsider")
	nora.Replay("tickets.outsider.missing")

	cara := browser()
	cara.Replay("tickets.login.chief.csrf-cookie")
	cara.Replay("tickets.login.chief")
	tests.Matches(t, "tickets.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))
	for _, name := range []string{"store", "index", "show"} {
		cara.Replay("tickets.super." + name)
	}

	// The team's queue.
	for _, name := range []string{"index", "summary", "assignees", "show", "missing", "update", "destroy"} {
		asha.Replay("adminTickets.forbidden." + name)
	}
	for _, name := range []string{"summary", "assignees", "index.open", "index.closed", "index.all", "index.statuses", "index.bug", "index.priority",
		"index.organization", "index.unassigned", "index.awaiting", "index.search", "index.number", "index.page", "index.invalid", "show", "show.missing",
		"people", "people.search", "read.invalid", "read.part", "read", "read.behind", "index.read",
		"update.invalid", "update.stale", "update", "update.internal", "update.title", "update.same", "update.closed",
		"message.invalid", "message.revisionless", "message.note", "message.note.again", "message.note.status", "message.stale", "message",
		"message.same-status", "message.declined", "message.reused", "attachment.note", "attachment.image", "attachment.elsewhere", "attachment.missing"} {
		cara.Replay("adminTickets." + name)
	}
	asha.Replay("tickets.attachment.internal")
	asha.Replay("tickets.show.team")
	cara.Replay("adminTickets.tag")
	cara.Replay("adminTickets.tag.stranger")
	cara.Replay("adminTickets.tag.missing")
	asha.Replay("adminTickets.forbidden.tag")
	for _, name := range []string{"untag", "untag.absent", "destroy", "destroy.files", "destroy.again", "index.after", "summary.after"} {
		cara.Replay("adminTickets." + name)
	}
	guest := browser()
	guest.Replay("tickets.guest.csrf-cookie")
	guest.Replay("tickets.guest")

	// The alerts worker sends each delivery in turn, a tick after the last request.
	last, err := time.Parse(time.RFC3339, tests.Recorded(t, "adminTickets.summary.after").At)
	if err != nil {
		t.Fatal(err)
	}
	client.TravelTo(last.Add(7 * time.Second))
	deliverTicketEmails(t, client)

	organizationEffects(t, client, "tickets.effects")
	ticketMails(t, mails, rewrite)
}

// deliverTicketEmails runs every ticket email job still waiting, oldest first.
func deliverTicketEmails(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	pending, err := db.Select[int64](client.Context(), `select id from public.support_ticket_email_deliveries where status = 'pending' order by id`)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range pending {
		if err := (tickets.DeliverTicketEmail{Delivery: id}).Handle(client.Context()); err != nil {
			t.Errorf("delivery %d: %v", id, err)
		}
	}
}

// ticketMails compares the emails sent with the PHP application's, each naming its own
// delivery and its ticket's thread, with the UUIDs the PHP application made read as the
// ones this build made.
func ticketMails(t *testing.T, mails *mailtest.Fake, rewrite map[string]string) {
	t.Helper()
	var want []struct {
		From       []struct{ Email, Name string }
		To         []struct{ Email, Name string }
		Subject    string
		Text       string
		MessageID  string `json:"message_id"`
		References string
		InReplyTo  string `json:"in_reply_to"`
	}
	if err := json.Unmarshal(tests.Recorded(t, "tickets.mails").Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	made := func(text string) string {
		for recorded, instead := range rewrite {
			text = strings.ReplaceAll(text, recorded, instead)
		}

		return text
	}
	got := mails.Emails()
	if len(got) != len(want) {
		t.Errorf("sent %d emails, PHP sent %d", len(got), len(want))
	}
	for i, w := range want[:min(len(want), len(got))] {
		email := got[i]
		if email.Subject != w.Subject || email.Text != made(w.Text) {
			t.Errorf("email %d: %q\n%s\nPHP: %q\n%s", i, email.Subject, email.Text, w.Subject, made(w.Text))
		}
		if email.From.Email != w.From[0].Email || email.From.Name != w.From[0].Name {
			t.Errorf("email %d from %+v, PHP %+v", i, email.From, w.From[0])
		}
		if len(email.To) != 1 || email.To[0].Email != w.To[0].Email {
			t.Errorf("email %d to %+v, PHP %+v", i, email.To, w.To)
		}
		named, has, err := email.Option[smtp.MessageID]()
		if err != nil || !has || "<"+named.ID+">" != w.MessageID {
			t.Errorf("email %d is named %+v, PHP %s", i, named, w.MessageID)
		}
		if email.Headers["References"] != made(w.References) || email.Headers["In-Reply-To"] != made(w.InReplyTo) {
			t.Errorf("email %d threads %q %q, PHP %q %q", i, email.Headers["References"], email.Headers["In-Reply-To"], made(w.References), made(w.InReplyTo))
		}
	}
}

// The reporter closing a ticket the team closed in the meantime is told so: the team's
// decision is not written over.
func Test_v1_organizations_tickets_update_DoesNotReopenWhatTheTeamClosed(t *testing.T) {
	between := &interruption{}
	client := tests.New(t, between)
	const ticket = "00000000-0000-4000-8000-0000000c0001"
	exec(t, client, `insert into public.support_tickets (uuid, organization_id, reporter_id, client_id, type, title, last_activity_at, last_public_activity_at, created_at, updated_at)
		select ?, 1, id, ?, 'bug', 'The pump page is blank', now(), now(), now(), now() from public.users where email = 'viewer@example.test'`, ticket, ticket)
	vik := browserOf(t, client, "viewer@example.test")
	between.next("updated_at from public.support_tickets where id", func() {
		exec(t, client, `update public.support_tickets set status = 'declined', closed_at = now() where uuid = ?`, ticket)
	})
	answers(t, vik.Send(http.MethodPatch, acmeManagedPath+"/tickets/"+ticket, map[string]any{"status": "resolved"}, nil), http.StatusUnprocessableEntity, "This ticket is already closed.")
	client.AssertDatabaseHas("public.support_tickets", map[string]any{"uuid": ticket, "status": "declined"})
}

// What is searched for is text: "%" and "_" find themselves, not everything.
func Test_v1_organizations_tickets_search_TakesItsTextLiterally(t *testing.T) {
	client := tests.New(t)
	for i, title := range []string{"Tank at 100% since Monday", "Tank at 1000 litres"} {
		exec(t, client, `insert into public.support_tickets (uuid, organization_id, reporter_id, client_id, type, title, last_activity_at, last_public_activity_at, created_at, updated_at)
			select ?, 1, id, ?, 'bug', ?, now(), now(), now(), now() from public.users where email = 'viewer@example.test'`,
			fmt.Sprintf("00000000-0000-4000-8000-0000000c001%d", i), fmt.Sprintf("00000000-0000-4000-8000-0000000c001%d", i), title)
	}
	vik := browserOf(t, client, "viewer@example.test")
	res := vik.Send(http.MethodGet, acmeManagedPath+"/tickets?search=100%25", nil, nil)
	answers(t, res, http.StatusOK, "Tank at 100% since Monday")
	if strings.Contains(res.Body, "1000 litres") {
		t.Errorf("a search for 100%% found %s", res.Body)
	}
	people := vik.Send(http.MethodGet, acmeManagedPath+"/tickets/00000000-0000-4000-8000-0000000c0010/people?search=_", nil, nil)
	answers(t, people, http.StatusOK, `"data":[]`)
}

// A ticket the team deletes while somebody acts on it is not found, as it is a moment later.
func Test_tickets_ATicketDeletedMeanwhileIsNotFound(t *testing.T) {
	between := &interruption{}
	client := tests.New(t, between)
	const ticket, client1 = "00000000-0000-4000-8000-0000000c0101", "00000000-0000-4000-8000-0000000c0102"
	vik, chief := signedInPerson(t, client, "viewer@example.test"), signedInPerson(t, client, "chief@example.test")
	viewer := value[string](t, client, `select id::text from public.users where email = 'viewer@example.test'`)
	colleague := value[string](t, client, `select id::text from public.users where email = 'manager@example.test'`)
	ours, teams := acmeManagedPath+"/tickets/"+ticket, "/api/v1/admin/tickets/"+ticket
	for _, one := range []struct {
		browser      *tests.Browser
		method, path string
		body         any
	}{
		{vik, http.MethodPatch, ours, map[string]any{"title": "Another title"}},
		{vik, http.MethodPost, ours + "/messages", map[string]any{"client_id": client1, "body": "Still blank"}},
		{vik, http.MethodPost, ours + "/read", map[string]any{}},
		{vik, http.MethodPut, ours + "/participants/" + colleague, nil},
		{vik, http.MethodDelete, ours + "/participants/" + viewer, nil},
		{chief, http.MethodPatch, teams, map[string]any{"revision": 1, "priority": "high"}},
		{chief, http.MethodPost, teams + "/messages", map[string]any{"client_id": client1, "body": "Which page?"}},
		{chief, http.MethodPost, teams + "/read", map[string]any{}},
		{chief, http.MethodPut, teams + "/participants/" + colleague, nil},
		{chief, http.MethodDelete, teams + "/participants/" + colleague, nil},
		{chief, http.MethodDelete, teams, nil},
	} {
		exec(t, client, `insert into public.support_tickets (uuid, organization_id, reporter_id, client_id, type, title, last_activity_at, last_public_activity_at, created_at, updated_at)
			select ?, 1, id, ?, 'bug', 'The pump page is blank', now(), now(), now(), now() from public.users where email = 'viewer@example.test'`, ticket, ticket)
		between.next("updated_at from public.support_tickets where id", func() {
			exec(t, client, `delete from public.support_tickets where uuid = ?`, ticket)
		})
		if res := one.browser.Send(one.method, one.path, one.body, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s %s answers %d %s", one.method, one.path, res.Status, res.Body)
		}
	}
	// Marking it read can find it and lose it before the mark is stored.
	for path, browser := range map[string]*tests.Browser{ours: vik, teams: chief} {
		exec(t, client, `insert into public.support_tickets (uuid, organization_id, reporter_id, client_id, type, title, last_activity_at, last_public_activity_at, sequence, public_sequence, created_at, updated_at)
			select ?, 1, id, ?, 'bug', 'The pump page is blank', now(), now(), 1, 1, now(), now() from public.users where email = 'viewer@example.test'`, ticket, ticket)
		between.next("public_sequence from public.support_ticket_reads", func() {
			exec(t, client, `delete from public.support_tickets where uuid = ?`, ticket)
		})
		answers(t, browser.Send(http.MethodPost, path+"/read", map[string]any{}, nil), http.StatusNotFound)
	}
	if left := value[int64](t, client, `select count(*) from public.activity_log where subject_uuid = ?`, ticket); left != 0 {
		t.Errorf("%d deletions of a ticket already gone were recorded", left)
	}
}
