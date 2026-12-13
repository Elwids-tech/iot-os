package feature_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mailtest"

	"app/tests"
)

// Self sign-up (spec 035; spec 041 Part 13a, T080), replayed against what the PHP
// application answered, in the order it was asked: the settings and the list for the
// platform's staff, then guests' forms, links, waiting pages and the daily ceiling.
// What the recorder changed in the database between requests, the test changes too.

const (
	longAgo  = "2026-01-10 09:00:00+00"
	farAhead = "2099-01-01 00:00:00+00"
)

// signUpBrowsers are the browsers of the recording, by the address each came from, and
// the examples each sent.
var signUpBrowsers = map[string][]string{
	"203.0.113.20": {"sign-up.show.closed", "sign-up.store.closed", "sign-up.show", "sign-up.status.none", "sign-up.resend.none"},
	"203.0.113.21": {"sign-up.store.check.empty", "sign-up.store.check.types", "sign-up.store.check.invalid", "sign-up.store.check.links",
		"sign-up.store.check.long", "sign-up.store.too-many"},
	"203.0.113.22": {"sign-up.store.honeypot", "sign-up.store.too-fast", "sign-up.store.no-token", "sign-up.store.forged", "sign-up.store.stale"},
	"203.0.113.23": {"sign-up.store", "sign-up.resend.too-soon", "sign-up.resend.limited", "sign-up.status.waiting"},
	"203.0.113.24": {"sign-up.store.quinn", "sign-up.resend", "sign-up.status.completed", "sign-up.status.me", "sign-up.status.again"},
	"203.0.113.25": {"sign-up.confirm.check.empty", "sign-up.confirm.check.type", "sign-up.confirm.check.long", "sign-up.confirm.unknown",
		"sign-up.confirm", "sign-up.confirm.me", "sign-up.confirm.used", "sign-up.confirm.account-exists", "sign-up.confirm.refused",
		"sign-up.confirm.expired"},
	"203.0.113.26": {"sign-up.store.ida", "sign-up.confirm.same-browser", "sign-up.confirm.same-browser.again"},
	"203.0.113.27": {"sign-up.store.account", "sign-up.store.again", "sign-up.status.again-waiting", "sign-up.store.jo", "sign-up.store.kim"},
	"203.0.113.28": {"sign-up.login.unconfirmed", "sign-up.status.claimed"},
	"203.0.113.29": {"sign-up.store.lee", "sign-up.store.paused"},
}

// formAges are how long before it was sent each form was shown; sixty seconds unless
// named here.
var formAges = map[string]int64{"sign-up.store.too-fast": 0, "sign-up.store.stale": 7300}

func Test_v1_sign_up_store_TakesSignUpsAndTheirLinksAsThePHPApplicationDoes(t *testing.T) {
	client := tests.New(t)
	mails := mailtest.New(client)
	// Pat's sign-up from the cast was made long ago, with a link that works.
	exec(t, client, `update public.sign_ups set created_at = ?, updated_at = ?, last_sent_at = ?, token_expires_at = ? where email = 'pending@example.test'`,
		longAgo, longAgo, longAgo, farAhead)

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "sign-up.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}

	guest := tests.NewBrowser(t, client.Client)
	guest.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)

	mona := tests.NewBrowser(t, client.Client)
	mona.Replay("sign-ups.login.manager.csrf-cookie")
	mona.Replay("sign-ups.login.manager")
	tests.Matches(t, "sign-ups.login.manager.two-step", mona.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, managerSecret, 0)}, nil))
	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("sign-ups.login.admin.csrf-cookie")
	asha.Replay("sign-ups.login.admin")
	cara := tests.NewBrowser(t, client.Client)
	cara.Replay("sign-up-settings.login.chief.csrf-cookie")
	cara.Replay("sign-up-settings.login.chief")
	tests.Matches(t, "sign-up-settings.login.chief.two-step", cara.Send(http.MethodPost, twoStepPath, map[string]any{"code": codeFor(t, client, chiefSecret, 0)}, nil))

	from := map[string]*tests.Browser{}
	for address, names := range signUpBrowsers {
		browser := tests.NewBrowser(t, client.Client)
		browser.Address = address
		browser.Replay("sign-up." + address + ".csrf-cookie")
		for _, name := range names {
			from[name] = browser
		}
	}
	browserOf := func(name string) *tests.Browser {
		switch {
		case from[name] != nil:
			return from[name]
		case strings.HasSuffix(name, ".guest"):
			return guest
		case strings.HasSuffix(name, ".admin"):
			return asha
		case strings.HasSuffix(name, ".manager"), strings.HasPrefix(name, "sign-ups.index") && name != "sign-ups.index.chief":
			return mona
		case strings.HasPrefix(name, "sign-up-settings."), name == "sign-ups.index.chief":
			return cara
		}
		t.Fatalf("no browser sent %s", name)

		return nil
	}

	link := func(email, token string) {
		exec(t, client, `update public.sign_ups set token_hash = encode(sha256(convert_to(?, 'UTF8')), 'hex') where email = ? and state = 'waiting'`, token, email)
	}
	sentLongAgo := func(email string) {
		exec(t, client, `update public.sign_ups set last_sent_at = ? where email = ? and state = 'waiting'`, longAgo, email)
	}
	sentNow := func(email string) {
		exec(t, client, `update public.sign_ups set last_sent_at = ? where email = ? and state = 'waiting'`, client.Now().UTC().Format(time.DateTime), email)
	}
	before := map[string]func(){
		"sign-up.resend.too-soon":      func() { sentNow("wren@example.test") },
		"sign-up.resend.limited":       func() { sentNow("wren@example.test") },
		"sign-up.show.closed":          func() { exec(t, client, `update public.sign_up_settings set open = false where id = 1`) },
		"sign-up.show":                 func() { exec(t, client, `update public.sign_up_settings set open = true where id = 1`) },
		"sign-up.status.waiting":       func() { sentLongAgo("wren@example.test") },
		"sign-up.resend":               func() { sentLongAgo("quinn@example.test") },
		"sign-up.confirm.check.empty":  func() { link("quinn@example.test", "quinn-link-0123456789") },
		"sign-up.confirm.same-browser": func() { link("ida@example.test", "ida-link-0123456789") },
		"sign-up.status.again-waiting": func() { sentLongAgo("pending@example.test") },
		"sign-up.confirm.account-exists": func() {
			link("jo@example.test", "jo-link-0123456789")
			exec(t, client, `insert into public.users (name, email, password, email_verified_at, created_at, updated_at)
				select 'Jo Jetty', 'jo@example.test', password, '2026-01-05 08:30:00', now(), now() from public.users where email = 'admin@example.test'`)
		},
		"sign-up.confirm.expired": func() {
			link("kim@example.test", "kim-link-0123456789")
			exec(t, client, `update public.sign_ups set token_expires_at = ? where email = 'kim@example.test'`, longAgo)
		},
	}

	for _, name := range order {
		if step := before[name]; step != nil {
			step()
		}
		browser := browserOf(name)
		freshForm(t, client, browser, name)
		browser.Replay(name)
	}

	// What the sign-ups left is what they left on PHP, read by the same query.
	effects := tests.Recorded(t, "sign-up.effects")
	var query string
	if err := json.Unmarshal(effects.Request.Body, &query); err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(effects.Response.Body, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(value[string](t, client, query)), &got); err != nil {
		t.Fatal(err)
	}
	// Part by part, so a difference is readable.
	gotParts, _ := got.(map[string]any)
	for part, wanted := range want.(map[string]any) {
		if !reflect.DeepEqual(gotParts[part], wanted) {
			left, _ := json.Marshal(gotParts[part])
			theirs, _ := json.Marshal(wanted)
			t.Errorf("the sign-ups left these %s:\n%s\nPHP's left:\n%s", part, left, theirs)
		}
	}

	// The mails, as the PHP application queued them: a link for each sign-up sent, again
	// for each resend, a note to Asha, and a welcome for each organization made.
	subjects := map[string][]string{}
	for _, queued := range mails.QueuedEmails() {
		if queued.Queue != "alerts" {
			t.Errorf("a mail queued on %q", queued.Queue)
		}
		for _, to := range queued.Email.To {
			subjects[to.Email] = append(subjects[to.Email], queued.Email.Subject)
		}
	}
	confirm := "Confirm your email to finish signing up"
	wantMails := map[string][]string{
		"wren@example.test":    {confirm},
		"quinn@example.test":   {confirm, confirm, "Quay Labs is ready"},
		"ida@example.test":     {confirm, "Quay Labs is ready"},
		"admin@example.test":   {"You already have an account"},
		"pending@example.test": {confirm},
		"jo@example.test":      {confirm},
		"kim@example.test":     {confirm},
		"lee@example.test":     {confirm},
	}
	if !reflect.DeepEqual(subjects, wantMails) {
		t.Errorf("mailed %v, not %v", subjects, wantMails)
	}
}

// freshForm gives a recorded form a token made now, as old as the recorded one was when
// it was sent: what the form carried has aged since.
func freshForm(t *testing.T, client *laraveltest.Client, browser *tests.Browser, name string) {
	t.Helper()
	if !strings.HasPrefix(name, "sign-up.store") {
		return
	}
	var form map[string]any
	if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &form); err != nil {
		return
	}
	recorded, _ := form["form_token"].(string)
	if recorded == "" {
		return
	}
	encrypter, err := crypt.New(tests.AppKey, crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encrypter.DecryptString(recorded); err != nil {
		return
	}
	age, named := formAges[name]
	if !named {
		age = 60
	}
	fresh := encrypter.EncryptString("sign-up|" + strconv.FormatInt(client.Now().Unix()-age, 10))
	if browser.Rewrite == nil {
		browser.Rewrite = map[string]string{}
	}
	browser.Rewrite[recorded] = fresh
}
