package feature_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"sort"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"app/domain/tickets"
	"app/tests"
)

// Support ticket rules only the PHP application's tests checked (spec 015): who reaches
// a ticket, who is emailed, and what a ticket may hold.

const smallPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\xdac\x64\x60\xf8_\x0f\x00\x02\x87\x01\x80\xeb\x47\xba\x92\x00\x00\x00\x00IEND\xaeB`\x82"

// sendTicketForm posts a ticket form with files, as the portal does.
func sendTicketForm(t *testing.T, browser *tests.Browser, path string, fields map[string]string, files ...string) *webtest.Response {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for name, text := range fields {
		if err := form.WriteField(name, text); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range files {
		part, err := form.CreateFormFile("files[]", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(smallPNG)); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	return browser.Send(http.MethodPost, path, json.RawMessage(body.Bytes()), map[string]string{"Origin": tests.Origin, "Content-Type": form.FormDataContentType()})
}

// ticketOf files a ticket with one screenshot, and gives its path in its organization
// and its attachment's UUID.
func ticketOf(t *testing.T, client *laraveltest.Client, browser *tests.Browser, organization string) (string, string) {
	t.Helper()
	path := "/api/v1/organizations/" + organization + "/tickets"
	res := sendTicketForm(t, browser, path, map[string]string{"client_id": value[string](t, client, `select gen_random_uuid()::text`), "type": "bug", "title": "Chart stops updating", "body": "It froze."}, "chart.png")
	var made struct {
		Data struct {
			UUID     string
			Timeline []struct{ Attachments []struct{ UUID string } }
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &made); err != nil || res.Status != http.StatusCreated || len(made.Data.Timeline) == 0 || len(made.Data.Timeline[0].Attachments) != 1 {
		t.Fatalf("filing answers %d %s", res.Status, res.Body)
	}

	return path + "/" + made.Data.UUID, made.Data.Timeline[0].Attachments[0].UUID
}

// colleague adds a member to Acme and signs them in.
func colleague(t *testing.T, client *laraveltest.Client, email string) *tests.Browser {
	t.Helper()
	exec(t, client, `with person as (insert into public.users (name, email, password, email_verified_at, created_at, updated_at)
		select 'Colleague', ?, password, now(), now(), now() from public.users where email = 'viewer@example.test' returning id)
		insert into public.organization_user (organization_id, user_id) select (select id from public.organizations where slug = 'acme-manufacturing'), id from person`, email)
	browser := tests.NewBrowser(t, client.Client)
	browser.SignIn(email)

	return browser
}

// emailed delivers what waits and gives who was emailed since the last call.
func emailed(t *testing.T, client *laraveltest.Client, mails *mailtest.Fake, seen *int) string {
	t.Helper()
	deliverTicketEmails(t, client)
	var to []string
	for _, email := range mails.Emails()[*seen:] {
		to = append(to, email.To[0].Email)
	}
	*seen = len(mails.Emails())
	sort.Strings(to)

	return strings.Join(to, ", ")
}

func personID(t *testing.T, client *laraveltest.Client, email string) int64 {
	t.Helper()

	return value[int64](t, client, `select id from public.users where email = ?`, email)
}

func Test_kept_support_OnlyThePeopleOnATicketReachIt(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	acme, harbour := organizationUUID(t, client, "acme-manufacturing"), value[string](t, client, `select uuid::text from public.organizations where name = 'Harbour Shop'`)
	vik, asha, nora := tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client), tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	asha.SignIn("admin@example.test")
	nora.SignIn("nobody@example.test")
	ticket, attachment := ticketOf(t, client, vik, acme)
	id := ticket[strings.LastIndex(ticket, "/")+1:]
	member := fmt.Sprint(personID(t, client, "viewer@example.test"))

	// Asha manages the organization and is in Harbour Shop too; a plain colleague is not
	// on the ticket either. Neither finds it, by any of its routes.
	routes := func(ticket string) map[string]*struct {
		method string
		body   any
	} {
		return map[string]*struct {
			method string
			body   any
		}{
			ticket: {http.MethodGet, nil}, ticket + "/messages": {http.MethodPost, map[string]any{"client_id": id, "body": "Hi."}},
			ticket + "/read": {http.MethodPost, map[string]any{"sequence": 1}}, ticket + "/people": {http.MethodGet, nil},
			ticket + "/participants/" + member: {http.MethodPut, nil}, ticket + "/attachments/" + attachment: {http.MethodGet, nil},
		}
	}
	for name, browser := range map[string]*tests.Browser{"the organization's administrator": asha, "a colleague": colleague(t, client, "colleague@example.test")} {
		for path, route := range routes(ticket) {
			if res := browser.Send(route.method, path, route.body, nil); res.Status != http.StatusNotFound {
				t.Errorf("%s %s answers %s %d %s", route.method, path, name, res.Status, res.Body)
			}
		}
		if res := browser.Send(http.MethodPatch, ticket, map[string]any{"title": "Mine now"}, nil); res.Status != http.StatusNotFound {
			t.Errorf("changing it answers %s %d %s", name, res.Status, res.Body)
		}
		if res := browser.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/tickets", nil, nil); res.Status != http.StatusOK || strings.Contains(res.Body, id) {
			t.Errorf("the list gives %s %d %s", name, res.Status, res.Body)
		}
		if res := browser.Send(http.MethodGet, "/api/v1/organizations/"+acme+"/tickets/summary", nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, `"unread":0`) {
			t.Errorf("the summary gives %s %d %s", name, res.Status, res.Body)
		}
	}

	// Another organization's member is refused at Acme and finds nothing at their own.
	for path, route := range routes(ticket) {
		if res := nora.Send(route.method, path, route.body, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s %s answers another organization's member %d %s", route.method, path, res.Status, res.Body)
		}
	}
	elsewhere := "/api/v1/organizations/" + harbour + "/tickets/" + id
	for path, route := range routes(elsewhere) {
		if res := nora.Send(route.method, path, route.body, nil); res.Status != http.StatusNotFound {
			t.Errorf("%s %s answers another organization's member %d %s", route.method, path, res.Status, res.Body)
		}
	}
	if got := value[int64](t, client, `select count(*) from public.support_ticket_messages`); got != 1 {
		t.Errorf("the ticket has %d messages", got)
	}

	// Its reporter reaches it until they leave the organization.
	if res := vik.Send(http.MethodGet, ticket, nil, nil); res.Status != http.StatusOK {
		t.Fatalf("the reporter gets %d %s", res.Status, res.Body)
	}
	exec(t, client, `delete from public.organization_user where user_id = `+member+` and organization_id = (select id from public.organizations where slug = 'acme-manufacturing')`)
	for path, route := range routes(ticket) {
		if res := vik.Send(route.method, path, route.body, nil); res.Status != http.StatusForbidden {
			t.Errorf("%s %s answers a former member %d %s", route.method, path, res.Status, res.Body)
		}
	}
}

func Test_kept_support_OnlyTheAssigneeHearsFromPeople(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	mails, seen := mailtest.New(client), 0
	exec(t, client, `update public.users set is_super_admin = false where email <> 'chief@example.test'`)
	exec(t, client, `update public.users set email_verified_at = now() where email = 'viewer@example.test'`)
	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	ticket, _ := ticketOf(t, client, vik, organizationUUID(t, client, "acme-manufacturing"))
	coleen := colleague(t, client, "colleague@example.test")
	if got := emailed(t, client, mails, &seen); got != "chief@example.test" {
		t.Errorf("a new ticket emails %q", got)
	}
	if res := vik.Send(http.MethodPut, fmt.Sprintf("%s/participants/%d", ticket, personID(t, client, "colleague@example.test")), nil, nil); res.Status != http.StatusOK {
		t.Fatalf("tagging answers %d %s", res.Status, res.Body)
	}
	if got := emailed(t, client, mails, &seen); got != "colleague@example.test" {
		t.Errorf("tagging emails %q", got)
	}
	exec(t, client, `update public.users set is_super_admin = true where email = 'manager@example.test'`)
	if res := sendTicketForm(t, coleen, ticket+"/messages", map[string]string{"client_id": "00000000-0000-4000-8000-000000078001", "body": "Seeing it too."}); res.Status != http.StatusCreated {
		t.Fatalf("a reply answers %d %s", res.Status, res.Body)
	}
	if got := emailed(t, client, mails, &seen); got != "chief@example.test, manager@example.test, viewer@example.test" {
		t.Errorf("a reply before anyone is assigned emails %q", got)
	}
	exec(t, client, `update public.support_tickets set assignee_id = (select id from public.users where email = 'manager@example.test')`)
	if res := sendTicketForm(t, vik, ticket+"/messages", map[string]string{"client_id": "00000000-0000-4000-8000-000000078002", "body": "Any news?"}); res.Status != http.StatusCreated {
		t.Fatalf("a reply answers %d %s", res.Status, res.Body)
	}
	if got := emailed(t, client, mails, &seen); got != "colleague@example.test, manager@example.test" {
		t.Errorf("a reply to the assignee emails %q", got)
	}

	// A job the queue runs again sends nothing again.
	ids, err := db.Select[int64](client.Context(), `select id from public.support_ticket_email_deliveries`)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := (tickets.DeliverTicketEmail{Delivery: id}).Handle(client.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(mails.Emails()) != seen {
		t.Errorf("running the jobs again sent %d emails", len(mails.Emails())-seen)
	}
}

// Someone who turned ticket emails off, or left the organization, before the worker got
// to an email is not sent it.
func Test_kept_support_PreferencesAndLostAccessCancelAnEmail(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	mails, seen := mailtest.New(client), 0
	exec(t, client, `update public.users set email_verified_at = now() where email = 'viewer@example.test'`)
	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	ticket, _ := ticketOf(t, client, vik, organizationUUID(t, client, "acme-manufacturing"))
	colleague(t, client, "colleague@example.test")
	vik.Send(http.MethodPut, fmt.Sprintf("%s/participants/%d", ticket, personID(t, client, "colleague@example.test")), nil, nil)
	emailed(t, client, mails, &seen)

	cara := tests.NewBrowser(t, client.Client)
	cara.SignIn("chief@example.test")
	cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil)
	revision := value[int64](t, client, `select revision from public.support_tickets`)
	if res := cara.Send(http.MethodPost, "/api/v1/admin/tickets/"+ticket[strings.LastIndex(ticket, "/")+1:]+"/messages",
		map[string]any{"client_id": "00000000-0000-4000-8000-000000078003", "body": "An update.", "internal": false, "revision": revision}, nil); res.Status != http.StatusCreated {
		t.Fatalf("the team's reply answers %d %s", res.Status, res.Body)
	}
	exec(t, client, `insert into public.notification_preferences (user_id, email_enabled, revision, grid, ticket_email, created_at, updated_at)
		select id, true, 1, '{}', false, now(), now() from public.users where email = 'viewer@example.test' on conflict (user_id) do update set ticket_email = false`)
	exec(t, client, `delete from public.organization_user where user_id = (select id from public.users where email = 'colleague@example.test')`)
	if got := emailed(t, client, mails, &seen); got != "" {
		t.Errorf("emailed %q", got)
	}
	if got := value[string](t, client, `select string_agg(person.email || ' ' || delivery.status, ', ' order by person.email) from public.support_ticket_email_deliveries delivery
		join public.users person on person.id = delivery.user_id where delivery.kind = 'reply'`); got != "colleague@example.test cancelled, viewer@example.test cancelled" {
		t.Errorf("the deliveries are %q", got)
	}
}

func Test_kept_support_ATicketHoldsTenPeopleAndFiftyFiles(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	ticket, _ := ticketOf(t, client, vik, organizationUUID(t, client, "acme-manufacturing"))
	exec(t, client, `insert into public.users (name, email, password, email_verified_at) select 'Colleague ' || n, 'colleague' || n || '@example.test', 'none', now() from generate_series(1, 11) n`)
	exec(t, client, `insert into public.organization_user (organization_id, user_id) select (select id from public.organizations where slug = 'acme-manufacturing'), id from public.users where email like 'colleague%'`)
	for n := 1; n <= 11; n++ {
		res := vik.Send(http.MethodPut, fmt.Sprintf("%s/participants/%d", ticket, personID(t, client, fmt.Sprintf("colleague%d@example.test", n))), nil, nil)
		if n <= 10 && res.Status != http.StatusOK || n == 11 && (res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, "user_id")) {
			t.Errorf("tagging person %d answers %d %s", n, res.Status, res.Body)
		}
	}
	if got := value[int64](t, client, `select count(*) from public.support_ticket_participants`); got != 10 {
		t.Errorf("%d people are tagged", got)
	}

	exec(t, client, `insert into public.support_ticket_attachments (uuid, ticket_id, message_id, name, mime, size, path, created_at)
		select gen_random_uuid(), ticket_id, message_id, 's.png', 'image/png', 70, 'support/x/' || n || '.png', now() from public.support_ticket_attachments, generate_series(1, 48) n`)
	reply := func(id string, files ...string) *webtest.Response {
		return sendTicketForm(t, vik, ticket+"/messages", map[string]string{"client_id": id, "body": "More."}, files...)
	}
	if res := reply("00000000-0000-4000-8000-000000078011", "a.png", "b.png"); res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, `"files"`) {
		t.Errorf("a 51st file answers %d %s", res.Status, res.Body)
	}
	if res := reply("00000000-0000-4000-8000-000000078012", "a.png"); res.Status != http.StatusCreated {
		t.Errorf("the 50th file answers %d %s", res.Status, res.Body)
	}
	if got := value[string](t, client, `select (select count(*) from public.support_ticket_attachments) || ' ' || (select count(*) from public.support_ticket_messages)`); got != "50 2" {
		t.Errorf("the ticket holds %q files and messages", got)
	}
}

func Test_kept_support_ADeletedOrganizationsTicketsStayWithTheTeam(t *testing.T) {
	client := tests.New(t)
	queuetest.New(client)
	exec(t, client, recordedSQL(t, "platform-deletion.setup"))
	vik := tests.NewBrowser(t, client.Client)
	vik.SignIn("viewer@example.test")
	ticket, _ := ticketOf(t, client, vik, "0d0e0000-0000-4000-8000-000000000950")
	exec(t, client, `insert into public.support_ticket_participants (ticket_id, user_id, added_by, created_at) select id, (select id from public.users where email = 'admin@example.test'), reporter_id, now() from public.support_tickets`)
	mona := managerIn(t, client)
	mona.Replay("platform-deletion.destroy")

	if got := value[string](t, client, `select (organization_id is null) || ' ' || (select count(*) from public.support_ticket_participants) || ' ' || (select count(*) from public.support_ticket_messages) || ' ' ||
		(select count(*) from public.support_ticket_attachments) from public.support_tickets`); got != "true 0 1 1" {
		t.Errorf("the deletion left %q", got)
	}
	cara := tests.NewBrowser(t, client.Client)
	cara.SignIn("chief@example.test")
	cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil)
	for _, path := range []string{"/" + ticket[strings.LastIndex(ticket, "/")+1:], "?state=all"} {
		if res := cara.Send(http.MethodGet, "/api/v1/admin/tickets"+path, nil, nil); res.Status != http.StatusOK || !strings.Contains(res.Body, `"organization":null`) {
			t.Errorf("the team's %s answers %d %s", path, res.Status, res.Body)
		}
	}
}
