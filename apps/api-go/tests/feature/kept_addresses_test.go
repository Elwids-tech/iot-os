package feature_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"
	"golang.org/x/net/dns/dnsmessage"

	"app/domain/billing"
	"app/domain/brands"
	"app/tests"
)

// Portal addresses where only the PHP application's own tests checked them: the
// scheduled DNS and certificate checks, and who and what an address lets in.

const (
	acmeGroup = "/api/v1/billing-accounts/0f2aabb3-c16d-4730-b79f-d70ec67cf439"
	// monitorPath is the recorded custom domain, monitor.example.test.
	monitorPath = acmeGroup + "/addresses/00000000-0000-4000-8000-000000009601"
)

// zone is the DNS the address checks ask: CNAME records by host. Each target is itself
// a CNAME of the proxy's host, as under a wildcard record.
type zone struct {
	sync.Mutex
	records map[string]string
}

func (z *zone) set(host, target string) {
	z.Lock()
	defer z.Unlock()
	if target == "" {
		delete(z.records, host)
	} else {
		z.records[host] = target
	}
}

// fakeDNS answers every lookup of the test from the zone.
func fakeDNS(t *testing.T) *zone {
	t.Helper()
	z := &zone{records: map[string]string{}}
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	real := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", server.LocalAddr().String())
	}}
	t.Cleanup(func() {
		net.DefaultResolver = real
		server.Close()
	})
	go func() {
		packet := make([]byte, 1500)
		for {
			size, from, err := server.ReadFrom(packet)
			if err != nil {
				return
			}
			var message dnsmessage.Message
			if message.Unpack(packet[:size]) != nil || len(message.Questions) != 1 {
				continue
			}
			asked := message.Questions[0].Name
			z.Lock()
			target := z.records[strings.TrimSuffix(asked.String(), ".")]
			z.Unlock()
			message.Response, message.Additionals = true, nil
			if target == "" {
				message.RCode = dnsmessage.RCodeNameError
			} else {
				pointed, proxy := dnsmessage.MustNewName(target+"."), dnsmessage.MustNewName("proxy.example.test.")
				for _, link := range [][2]dnsmessage.Name{{asked, pointed}, {pointed, proxy}} {
					message.Answers = append(message.Answers, dnsmessage.Resource{
						Header: dnsmessage.ResourceHeader{Name: link[0], Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.CNAMEResource{CNAME: link[1]}})
				}
			}
			if answer, err := message.Pack(); err == nil {
				_, _ = server.WriteTo(answer, from)
			}
		}
	}()

	return z
}

// checkAddresses runs the scheduled check.
func checkAddresses(t *testing.T, client *laraveltest.Client) {
	t.Helper()
	if _, _, _, err := brands.CheckDue(client.Context()); err != nil {
		t.Fatal(err)
	}
}

func addressState(t *testing.T, client *laraveltest.Client, host, state string) {
	t.Helper()
	if got := value[string](t, client, `select state from public.portal_addresses where host = ? order by id desc limit 1`, host); got != state {
		t.Fatalf("%s is %s, not %s", host, got, state)
	}
}

// told is how many emails of a kind were queued about a host, all to the account's owner.
func told(t *testing.T, client *laraveltest.Client, jobs *queuetest.Fake, kind, host string) (count int, last billing.BillingMail) {
	t.Helper()
	owner := value[int64](t, client, `select id from public.users where email = 'admin@example.test'`)
	for _, queued := range jobs.Pushed[billing.DeliverBillingEmail]() {
		if queued.Job.Mail.Kind == kind && queued.Job.Mail.Host == host {
			if count++; queued.Job.User != owner {
				t.Errorf("%s told user %d of %s", kind, queued.Job.User, host)
			}
			last = queued.Job.Mail
		}
	}

	return count, last
}

// claimDomainAs asks for a custom domain, and gives the target its record must have.
func claimDomainAs(t *testing.T, browser *tests.Browser, host string) string {
	t.Helper()
	var claimed struct {
		Data struct {
			State  string
			Record struct{ Value string }
		}
	}
	res := browser.Send(http.MethodPut, acmeGroup+"/addresses/domain", map[string]any{"host": host}, nil)
	answers(t, res, http.StatusOK, `"state":"waiting_dns"`)
	if err := json.Unmarshal([]byte(res.Body), &claimed); err != nil || claimed.Data.Record.Value == "" {
		t.Fatalf("no record to add: %v %s", err, res.Body)
	}

	return claimed.Data.Record.Value
}

func activity(t *testing.T, client *laraveltest.Client, event string) int64 {
	t.Helper()

	return value[int64](t, client, `select count(*) from public.activity_log where event = ? and causer_id is null`, event)
}

func Test_branding_check_addresses_OnlyTheRightRecordActivatesADomain(t *testing.T) {
	client := addressClient(t, nil)
	records := fakeDNS(t)
	exec(t, client, `delete from public.portal_addresses where id = 9601`)
	target := claimDomainAs(t, signedInPerson(t, client, "admin@example.test"), "portal.example.org")

	checkAddresses(t, client)
	addressState(t, client, "portal.example.org", "waiting_dns")
	records.set("portal.example.org", "c-00000000000000000000.portal.example.test")
	checkAddresses(t, client)
	addressState(t, client, "portal.example.org", "waiting_dns")
	records.set("portal.example.org", target)
	checkAddresses(t, client)
	addressState(t, client, "portal.example.org", "active")
	if n := activity(t, client, "portal_address.activated"); n != 1 {
		t.Errorf("%d activations were recorded", n)
	}
}

func Test_branding_check_addresses_ARequestWithNoRecordLapsesAfterSevenDays(t *testing.T) {
	client := addressClient(t, nil)
	fakeDNS(t)
	jobs := queuetest.New(client)
	exec(t, client, `delete from public.portal_addresses where id = 9601`)
	client.TravelTo(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	claimDomainAs(t, signedInPerson(t, client, "admin@example.test"), "portal.example.org")

	client.Travel(6 * 24 * time.Hour)
	checkAddresses(t, client)
	addressState(t, client, "portal.example.org", "waiting_dns")
	client.Travel(24 * time.Hour)
	checkAddresses(t, client)
	checkAddresses(t, client)
	addressState(t, client, "portal.example.org", "lapsed")
	if n, mail := told(t, client, jobs, "address_lapsed", "portal.example.org"); n != 1 || mail.Days != 7 {
		t.Errorf("the owner was told %d times, of %d days", n, mail.Days)
	}
	owner := signedInPerson(t, client, "admin@example.test")
	answers(t, owner.Send(http.MethodGet, acmeGroup+"/branding", nil, nil), http.StatusOK, `"state":"lapsed"`, `"lapsed_at":"2026-12-08T10:00:00+00:00"`)

	// It never served, so another account may ask for it at once.
	beacon := value[string](t, client, `select uuid::text from public.billing_accounts where name = 'Beacon Holdings'`)
	staff := signedInPerson(t, client, "manager@example.test")
	answers(t, staff.Send(http.MethodPut, "/api/v1/admin/billing-accounts/"+beacon+"/addresses/domain", map[string]any{"host": "portal.example.org"}, nil),
		http.StatusOK, `"state":"waiting_dns"`)
}

// Three failed checks, 15 minutes apart, mark a domain unreachable. It still serves,
// links go back to the account's name, and one good check restores it. The owner hears
// of each loss once.
func Test_branding_check_addresses_ThreeFailedChecksMarkADomainUnreachable(t *testing.T) {
	client := addressClient(t, nil)
	records := fakeDNS(t)
	jobs := queuetest.New(client)
	exec(t, client, `delete from public.portal_addresses where id = 9601`)
	target := claimDomainAs(t, signedInPerson(t, client, "admin@example.test"), "portal.example.org")
	records.set("portal.example.org", target)
	checkAddresses(t, client)

	later := func() {
		client.Travel(16 * time.Minute)
		checkAddresses(t, client)
	}
	mainHost := func(want string) {
		t.Helper()
		// Signed in again: the time moved past the session's life.
		res := signedInPerson(t, client, "admin@example.test").Send(http.MethodGet, acmeGroup+"/branding", nil, nil)
		var view struct {
			Data struct {
				Addresses []struct {
					Host string
					Main bool
				}
			}
		}
		if err := json.Unmarshal([]byte(res.Body), &view); err != nil {
			t.Fatal(err)
		}
		for _, address := range view.Data.Addresses {
			if address.Main != (address.Host == want) {
				t.Errorf("%s is the main address: %t", address.Host, address.Main)
			}
		}
	}
	mainHost("portal.example.org")
	records.set("portal.example.org", "")
	later()
	later()
	addressState(t, client, "portal.example.org", "active")
	client.Travel(2 * time.Minute)
	checkAddresses(t, client)
	client.AssertDatabaseHas("public.portal_addresses", map[string]any{"host": "portal.example.org", "failed_checks": 2})
	client.Travel(14 * time.Minute)
	checkAddresses(t, client)
	addressState(t, client, "portal.example.org", "unreachable")
	mainHost("acme.portal.example.test")
	on := map[string]string{"Host": "portal.example.org", "Origin": "http://portal.example.org", "X-Portal-Address": "portal.example.org"}
	answers(t, tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/v1/me", nil, on), http.StatusUnauthorized)
	later()
	if n, mail := told(t, client, jobs, "address_unreachable", "portal.example.org"); n != 1 || mail.Record != target {
		t.Errorf("the owner was told %d times, of the record %q", n, mail.Record)
	}

	records.set("portal.example.org", target)
	later()
	addressState(t, client, "portal.example.org", "active")
	client.AssertDatabaseHas("public.portal_addresses", map[string]any{"host": "portal.example.org", "failed_checks": 0, "unreachable_since": nil})
	mainHost("portal.example.org")
	if lost, back := activity(t, client, "portal_address.unreachable"), activity(t, client, "portal_address.recovered"); lost != 1 || back != 1 {
		t.Errorf("recorded lost %d times, recovered %d", lost, back)
	}
	records.set("portal.example.org", "")
	later()
	later()
	later()
	if n, _ := told(t, client, jobs, "address_unreachable", "portal.example.org"); n != 2 {
		t.Errorf("the owner was told %d times of two losses", n)
	}
}

// An allowance that returns in time starts the 30 days again, and an account that loses
// only custom domains keeps its name.
func Test_branding_check_addresses_CountsEachAddressAgainstItsOwnAllowance(t *testing.T) {
	client := addressClient(t, map[string]string{"PORTAL_ADDRESSES_DNS_CHECK": "off"})
	jobs := queuetest.New(client)
	allow := func(domains int) {
		exec(t, client, `update public.billing_allowance_overrides set value = ? where kind = 'custom_domain' and billing_account_id = 1`, domains)
	}
	const days = 24 * time.Hour
	allow(0)
	checkAddresses(t, client)
	client.Travel(20 * days)
	allow(1)
	checkAddresses(t, client)
	client.AssertDatabaseHas("public.portal_addresses", map[string]any{"host": "monitor.example.test", "allowance_off_since": nil})
	allow(0)
	checkAddresses(t, client)
	client.Travel(20 * days)
	checkAddresses(t, client)
	addressState(t, client, "monitor.example.test", "active")

	client.Travel(10 * days)
	checkAddresses(t, client)
	addressState(t, client, "monitor.example.test", "released")
	client.AssertDatabaseHas("public.portal_addresses", map[string]any{"host": "acme.portal.example.test", "state": "active", "allowance_off_since": nil})
	if n, _ := told(t, client, jobs, "address_released", "monitor.example.test"); n != 1 {
		t.Errorf("the owner was told %d times", n)
	}
}

// An address given up is released and its owner told together: when the email cannot be
// queued the address stays, and the next check releases it and tells them.
func Test_branding_check_addresses_AFailedNoticeReleasesNothing(t *testing.T) {
	failure := &interruption{}
	client := addressClient(t, map[string]string{"PORTAL_ADDRESSES_DNS_CHECK": "off"}, failure)
	jobs := queuetest.New(client)
	exec(t, client, `update public.billing_allowance_overrides set value = 0 where kind = 'custom_domain' and billing_account_id = 1`)
	checkAddresses(t, client)
	client.Travel(31 * 24 * time.Hour)

	failure.next("insert into public.billing_notices", func() { panic("the notice fails") })
	func() {
		defer func() { _ = recover() }()
		_, _, _, _ = brands.CheckDue(client.Context())
	}()
	addressState(t, client, "monitor.example.test", "active")

	checkAddresses(t, client)
	addressState(t, client, "monitor.example.test", "released")
	if n, _ := told(t, client, jobs, "address_released", "monitor.example.test"); n != 1 {
		t.Errorf("the owner was told %d times", n)
	}
}

// One domain a run cannot check, or one address it cannot give up, does not keep the others
// from it: the run fails, and the next one does what was left and tells nobody twice.
func Test_branding_check_addresses_GoesOnPastAnAddressThatFails(t *testing.T) {
	failure := &interruption{}
	client := addressClient(t, map[string]string{"PORTAL_ADDRESSES_DNS_CHECK": "off"}, failure)
	jobs := queuetest.New(client)
	exec(t, client, `insert into public.billing_account_owners (billing_account_id, user_id) select `+beaconAccount+`, id from public.users where email = 'admin@example.test' on conflict do nothing`)
	exec(t, client, `delete from public.billing_allowance_overrides where billing_account_id = `+beaconAccount)
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note) values (`+beaconAccount+`, 'branding', 1, 'Tested.'), (`+beaconAccount+`, 'custom_domain', 1, 'Tested.')`)
	exec(t, client, `delete from public.portal_addresses where billing_account_id = `+beaconAccount)
	exec(t, client, `insert into public.portal_addresses (id, uuid, billing_account_id, kind, host, state, claimed_at, created_at, updated_at)
		values (9701, gen_random_uuid(), `+beaconAccount+`, 'domain', 'second.example.test', 'waiting_dns', now(), now(), now())`)
	// broken fails the first address that comes to the statement, and only that one.
	broken := func(statement string) {
		failure.within(statement, func(ctx context.Context) { _, _ = db.Exec(ctx, `select 1 / 0`) })
	}
	run := func(fails bool, checked, changed, released int) {
		t.Helper()
		gotChecked, gotChanged, gotReleased, err := brands.CheckDue(client.Context())
		if (err != nil) != fails || gotChecked != checked || gotChanged != changed || gotReleased != released {
			t.Errorf("the run checked %d, changed %d and released %d, not %d, %d and %d: %v", gotChecked, gotChanged, gotReleased, checked, changed, released, err)
		}
	}

	client.Travel(16 * time.Minute)
	broken("update public.portal_addresses set last_checked_at")
	run(true, 1, 1, 0)
	addressState(t, client, "second.example.test", "active")
	// What failed is still due, and the other is not.
	run(false, 1, 0, 0)

	exec(t, client, `update public.billing_allowance_overrides set value = 0 where kind = 'custom_domain'`)
	run(false, 0, 0, 0)
	client.Travel(31 * 24 * time.Hour)
	broken("insert into public.billing_notices")
	run(true, 2, 0, 1)
	addressState(t, client, "monitor.example.test", "active")
	addressState(t, client, "second.example.test", "released")
	run(false, 0, 0, 1)
	run(false, 0, 0, 0)
	for _, host := range []string{"monitor.example.test", "second.example.test"} {
		addressState(t, client, host, "released")
		if n, _ := told(t, client, jobs, "address_released", host); n != 1 {
			t.Errorf("the owner was told %d times of %s", n, host)
		}
	}
}

// A decision made while a check is looking the domain up is not undone by what the check
// finds.
func Test_branding_check_addresses_LeavesAnAddressSuspendedOrReleasedMidRun(t *testing.T) {
	for _, decided := range []string{"suspended", "released"} {
		t.Run(decided, func(t *testing.T) {
			meanwhile := &interruption{}
			client := addressClient(t, map[string]string{"PORTAL_ADDRESSES_DNS_CHECK": "off"}, meanwhile)
			client.Travel(16 * time.Minute)
			// The run has read what is due and not yet written what it found.
			meanwhile.next("state in ('active', 'unreachable')", func() {
				exec(t, client, `update public.portal_addresses set state = ? where id = 9601`, decided)
			})
			checkAddresses(t, client)
			addressState(t, client, "monitor.example.test", decided)
		})
	}
}

// certifying is a proxy that serves a certificate for each host it knows.
func certifying(t *testing.T, expires map[string]time.Time) (probe string, stop func()) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		until, known := expires[hello.ServerName]
		if !known {
			return nil, net.ErrClosed
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{hello.ServerName}, NotBefore: until.AddDate(0, -3, 0), NotAfter: until}
		signed, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)

		return &tls.Certificate{Certificate: [][]byte{signed}, PrivateKey: key}, err
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			_ = connection.(*tls.Conn).Handshake()
			connection.Close()
		}
	}()

	return listener.Addr().String(), func() { listener.Close() }
}

// certificateLines are the metrics about certificates.
func certificateLines(t *testing.T, client *laraveltest.Client) string {
	t.Helper()
	res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/internal/ops/metrics", nil, map[string]string{"Authorization": "Bearer " + metricsToken})
	answers(t, res, http.StatusOK)
	var lines []string
	for line := range strings.SplitSeq(res.Body, "\n") {
		if strings.Contains(line, "portal_address_certificate") && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}

	return strings.Join(lines, "\n")
}

// A serving domain's check reads its certificate's expiry from the proxy, a read that
// fails keeps the last one, and one never read reports zero, so the alert fires.
func Test_branding_check_addresses_WatchesACustomDomainsCertificate(t *testing.T) {
	until := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	probe, stop := certifying(t, map[string]time.Time{"monitor.example.test": until, "acme.portal.example.test": until})
	client := addressClient(t, map[string]string{"PORTAL_ADDRESSES_DNS_CHECK": "off", "PORTAL_ADDRESSES_CERTIFICATE_PROBE": probe,
		"IOT_OPS_ENABLED": "true", "IOT_METRICS_TOKEN": metricsToken})
	exec(t, client, `insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, activated_at, created_at, updated_at)
		select gen_random_uuid(), id, 'domain', 'unread.example.test', 'active', '2026-03-01 09:00:00', now(), now() from public.billing_accounts where name = 'Beacon Holdings'`)
	client.TravelTo(time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC))
	const metric = `iot_portal_address_certificate_expiry_timestamp_seconds{host="`
	if lines := certificateLines(t, client); lines != "" {
		t.Errorf("reported before any check: %s", lines)
	}
	owner := signedInPerson(t, client, "admin@example.test")
	checkAddresses(t, client)
	answers(t, owner.Send(http.MethodGet, acmeGroup+"/branding", nil, nil), http.StatusOK,
		`"certificate_expires_at":"2026-12-20T08:00:00+00:00"`, `"certificate_expiring":false`)
	want := metric + `monitor.example.test"} ` + strconv.FormatInt(until.Unix(), 10) + "\n" + metric + `unread.example.test"} 0`
	if lines := certificateLines(t, client); lines != want {
		t.Errorf("the metrics are\n%s\nwant\n%s", lines, want)
	}
	// A name's certificate is the platform's own.
	client.AssertDatabaseHas("public.portal_addresses", map[string]any{"host": "acme.portal.example.test", "certificate_checked_at": nil})

	stop()
	client.TravelTo(time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC))
	checkAddresses(t, client)
	owner = signedInPerson(t, client, "admin@example.test")
	answers(t, owner.Send(http.MethodGet, acmeGroup+"/branding", nil, nil), http.StatusOK,
		`"certificate_expires_at":"2026-12-20T08:00:00+00:00"`, `"certificate_expiring":true`)
	if checked := value[string](t, client, `select to_char(certificate_checked_at at time zone 'utc', 'YYYY-MM-DD') from public.portal_addresses where id = 9601`); checked != "2026-12-07" {
		t.Errorf("last looked at on %s", checked)
	}
}

// An invitation opens only at an address of its organization's account; elsewhere no
// person is made and it stays open.
func Test_v1_invitations_accept_OnlyAtAnAddressOfItsAccount(t *testing.T) {
	client := addressClient(t, nil)
	exec(t, client, `insert into public.organization_invitations (uuid, organization_id, email, role_ids, token_hash, expires_at, created_at, updated_at)
		select gen_random_uuid(), organization.id, invited.email, json_build_array(role.id), encode(sha256(invited.token::bytea), 'hex'), '2099-01-01', now(), now()
		from (values ('beacon-labs', 'dee@example.test', 'theirs'), ('acme-manufacturing', 'eve@example.test', 'ours')) invited (slug, email, token)
			join public.organizations organization on organization.slug = invited.slug
			join lateral (select id from public.roles where organization_id = organization.id order by id desc limit 1) role on true`)
	person := map[string]any{"name": "New Person", "password": newPassword, "password_confirmation": newPassword}
	for _, at := range []map[string]string{onDomain, {"Origin": "http://acme.portal.example.test:5173"}} {
		browser := tests.NewBrowser(t, client.Client)
		browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, at)
		answers(t, browser.Send(http.MethodPost, "/api/v1/invitations/theirs/accept", person, at), http.StatusForbidden, `"code":"not_available_here"`)
		answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, at), http.StatusUnauthorized)
	}
	client.AssertDatabaseMissing("public.users", map[string]any{"email": "dee@example.test"})
	client.AssertDatabaseHas("public.organization_invitations", map[string]any{"email": "dee@example.test", "accepted_at": nil})

	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	answers(t, browser.Send(http.MethodPost, "/api/v1/invitations/ours/accept", person, onDomain), http.StatusOK, `"acme-manufacturing"`)
}

// Someone who belongs to two accounts reaches only the address's own through the
// administration routes too, whatever their permissions in the other. (The platform's
// staff still do: address.manager.overview.)
func Test_v1_organizations_administration_AMemberOnlyAtAnAddressOfItsAccount(t *testing.T) {
	client := addressClient(t, nil)
	// An administrator of Acme's organization is made one of Beacon's too.
	exec(t, client, `insert into public.organization_user (organization_id, user_id)
		select organization.id, person.id from public.organizations organization, public.users person
		where organization.slug = 'beacon-labs' and person.email = 'admin@example.test'`)
	exec(t, client, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id)
		select theirs.id, held.model_type, held.model_id, theirs.organization_id from public.model_has_roles held
		join public.users person on person.id = held.model_id and person.email = 'admin@example.test'
		join public.roles mine on mine.id = held.role_id
		join public.organizations acme on acme.id = mine.organization_id and acme.slug = 'acme-manufacturing'
		join public.organizations beacon on beacon.slug = 'beacon-labs'
		join public.roles theirs on theirs.organization_id = beacon.id and theirs.name = mine.name`)
	organization := func(slug string) string {
		return "/api/v1/organizations/" + value[string](t, client, `select uuid::text from public.organizations where slug = ?`, slug)
	}
	paths := []string{"/administration", "/members", "/roles", "/security", "/invitations", "/role-permissions"}

	platform := signedInPerson(t, client, "admin@example.test")
	for _, path := range paths {
		answers(t, platform.Send(http.MethodGet, organization("beacon-labs")+path, nil, nil), http.StatusOK)
	}
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	answers(t, browser.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": tests.CastPassword}, onDomain), http.StatusOK)
	for _, path := range paths {
		answers(t, browser.Send(http.MethodGet, organization("beacon-labs")+path, nil, onDomain), http.StatusNotFound, `"code":"not_available_here"`)
		answers(t, browser.Send(http.MethodGet, organization("acme-manufacturing")+path, nil, onDomain), http.StatusOK)
	}
	answers(t, browser.Send(http.MethodPut, organization("beacon-labs")+"/name", map[string]any{"name": "Renamed"}, onDomain),
		http.StatusNotFound, `"code":"not_available_here"`)
	client.AssertDatabaseMissing("public.organizations", map[string]any{"name": "Renamed"})
}

// Someone who owns two accounts sees at one's address that account alone, and its
// organizations with it.
func Test_v1_billing_accounts_AtAnAddressListsItsAccountAlone(t *testing.T) {
	client := addressClient(t, nil)
	exec(t, client, `insert into public.billing_account_owners (billing_account_id, user_id, created_at)
		select `+beaconAccount+`, id, now() from public.users where email = 'admin@example.test'`)
	listed := func(browser *tests.Browser, headers map[string]string) string {
		t.Helper()
		res := browser.Send(http.MethodGet, "/api/v1/billing-accounts", nil, headers)
		answers(t, res, http.StatusOK)
		var accounts struct {
			Data []struct{ Organizations []struct{ Name string } }
		}
		if err := json.Unmarshal([]byte(res.Body), &accounts); err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, account := range accounts.Data {
			for _, organization := range account.Organizations {
				names = append(names, organization.Name)
			}
		}

		return strings.Join(names, ", ")
	}
	if got := listed(signedInPerson(t, client, "admin@example.test"), nil); !strings.Contains(got, "Beacon Labs") || !strings.Contains(got, "Acme Manufacturing") {
		t.Errorf("the platform's address lists %s", got)
	}
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	answers(t, browser.Send(http.MethodPost, login, map[string]any{"email": "admin@example.test", "password": tests.CastPassword}, onDomain), http.StatusOK)
	if got := listed(browser, onDomain); strings.Contains(got, "Beacon Labs") || !strings.Contains(got, "Acme Manufacturing") {
		t.Errorf("Acme's address lists %s", got)
	}
	theirs := "/api/v1/billing-accounts/" + value[string](t, client, `select uuid::text from public.billing_accounts where id = `+beaconAccount)
	for _, path := range []string{"/usage", "/invoices", "/branding"} {
		answers(t, browser.Send(http.MethodGet, theirs+path, nil, onDomain), http.StatusNotFound)
		answers(t, browser.Send(http.MethodGet, acmeGroup+path, nil, onDomain), http.StatusOK)
	}
	answers(t, browser.Send(http.MethodPost, theirs+"/organizations", map[string]any{"name": "Beacon Two", "slug": "beacon-two"}, onDomain), http.StatusNotFound)
	client.AssertDatabaseMissing("public.organizations", map[string]any{"slug": "beacon-two"})
	answers(t, browser.Send(http.MethodPut, theirs+"/brand", map[string]any{"product_name": "Changed here", "short_name": nil, "support_url": nil, "revision": 1}, onDomain), http.StatusNotFound)

	// Owning only the other account, they are not offered billing accounts here.
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusOK, `"billing_accounts":true`)
	exec(t, client, `delete from public.billing_account_owners where user_id = (select id from public.users where email = 'admin@example.test') and billing_account_id <> `+beaconAccount)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusOK, `"billing_accounts":false`)
}

// The password step answers an outsider with a second step as it does anyone: they are
// refused only after the code.
func Test_v1_auth_two_step_AnOutsiderIsRefusedAfterTheCode(t *testing.T) {
	client := addressClient(t, nil)
	exec(t, client, `delete from public.organization_user where user_id = (select id from public.users where email = 'twostep@example.test')`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	answers(t, browser.Send(http.MethodPost, login, map[string]any{"email": "twostep@example.test", "password": tests.CastPassword}, onDomain), http.StatusAccepted, `"two_step_required":true`)
	answers(t, browser.Send(http.MethodPost, twoStepPath, map[string]any{"code": currentCode(t, client)}, onDomain), http.StatusForbidden, `"code":"not_available_here"`)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusUnauthorized)
}

// Platform administration, agents and applications stay on the platform's domain.
func Test_a_custom_domain_serves_nothing_of_the_platforms_own(t *testing.T) {
	client := addressClient(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_PARTNER_CONNECTIONS_ENABLED": "true"})
	for _, asked := range [][2]string{{http.MethodGet, "/api/v1/admin/billing-accounts"}, {http.MethodGet, "/api/v1/agent-authorizations"}, {http.MethodPost, "/mcp"},
		{http.MethodGet, "/oauth/authorize"}, {http.MethodPost, "/oauth/token"}, {http.MethodGet, "/.well-known/oauth-authorization-server"}, {http.MethodPost, "/api/stripe/webhook"}} {
		if res := tests.NewBrowser(t, client.Client).Send(asked[0], asked[1], nil, onDomain); res.Status != http.StatusNotFound {
			t.Errorf("%s %s answered %d", asked[0], asked[1], res.Status)
		}
	}
	res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/internal/portal-addresses/ask?domain=monitor.example.test", nil, onDomain)
	answers(t, res, http.StatusUnauthorized)
}

// What was signed in on a domain ends with it: claimed and proven again, neither the
// session nor the kept sign-in comes back.
func Test_v1_me_ADomainClaimedAgainDoesNotBringSignInsBack(t *testing.T) {
	client := addressClient(t, map[string]string{"PORTAL_ADDRESSES_DNS_CHECK": "off"})
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	kept := keptCookieOf(t, browser.Send(http.MethodPost, login, map[string]any{"email": "viewer@example.test", "password": tests.CastPassword, "remember": true}, onDomain))
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusOK)

	owner := signedInPerson(t, client, "admin@example.test")
	answers(t, owner.Send(http.MethodDelete, monitorPath, nil, nil), http.StatusNoContent)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusMisdirectedRequest, `"code":"address_not_in_use"`)
	client.Travel(5 * time.Minute)
	claimDomainAs(t, owner, "monitor.example.test")
	checkAddresses(t, client)
	addressState(t, client, "monitor.example.test", "active")
	answers(t, holding(t, client, kept).Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusUnauthorized)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusUnauthorized)
}

// One account's custom domain is another site than another's, for someone who belongs
// to both: neither the session nor the kept sign-in carries over.
func Test_v1_me_OneAccountsDomainDoesNotOpenAnothers(t *testing.T) {
	client := addressClient(t, nil)
	exec(t, client, `insert into public.billing_allowance_overrides (billing_account_id, kind, value, note, set_by, created_at, updated_at)
		select account.id, kind, 1, 'test', 1, now(), now() from public.billing_accounts account, (values ('branding'), ('custom_domain')) allowed (kind) where account.name = 'Beacon Holdings'`)
	exec(t, client, `insert into public.portal_addresses (uuid, billing_account_id, kind, host, state, activated_at, created_at, updated_at)
		select gen_random_uuid(), id, 'domain', 'portal.example.org', 'active', '2026-03-01 09:00:00', now(), now() from public.billing_accounts where name = 'Beacon Holdings'`)
	onBeacon := map[string]string{"Host": "portal.example.org", "Origin": "http://portal.example.org", "X-Portal-Address": "portal.example.org"}
	signIn := func(at map[string]string) (*tests.Browser, string) {
		browser := tests.NewBrowser(t, client.Client)
		browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, at)
		res := browser.Send(http.MethodPost, login, map[string]any{"email": "viewer@example.test", "password": tests.CastPassword, "remember": true}, at)
		answers(t, res, http.StatusOK)

		return browser, keptCookieOf(t, res)
	}
	browser, kept := signIn(onDomain)
	answers(t, holding(t, client, kept).Send(http.MethodGet, "/api/v1/me", nil, onBeacon), http.StatusUnauthorized)
	browser.Hold("iot_kept", "")
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onBeacon), http.StatusUnauthorized)

	beacon, _ := signIn(onBeacon)
	res := beacon.Send(http.MethodGet, "/api/v1/me", nil, onBeacon)
	answers(t, res, http.StatusOK, `"beacon-labs"`)
	if strings.Contains(res.Body, "acme-manufacturing") {
		t.Errorf("Beacon's domain shows Acme's organization: %s", res.Body)
	}
}

// With addresses off, the ones that were claimed mean nothing: their origin is one more
// the deployment does not know.
func Test_v1_me_WithAddressesOffNothingIsNarrowed(t *testing.T) {
	client := addressClient(t, map[string]string{"PORTAL_ADDRESSES": "off"})
	at := map[string]string{"Origin": "http://acme.portal.example.test:5173"}
	for _, origin := range []string{at["Origin"], "http://paused.portal.example.test", "http://nobody.portal.example.test"} {
		res := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/v1/sign-up", nil, map[string]string{"Origin": origin})
		answers(t, res, http.StatusOK)
		if allowed := res.Header.Get("Access-Control-Allow-Origin"); allowed != "" {
			t.Errorf("%s may read the answer: %s", origin, allowed)
		}
	}
	browser := signedInPerson(t, client, "viewer@example.test")
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, nil), http.StatusOK, `"address":null`, `"acme-manufacturing"`, `"beacon-labs"`)
}

// Only names directly under the platform's domain pass the cross-origin check.
func Test_a_preflight_passes_only_from_a_name_under_the_portal_domain(t *testing.T) {
	client := addressClient(t, nil)
	for origin, allowed := range map[string]bool{
		"https://acme.portal.example.test": true, "http://acme.portal.example.test:5173": true, "https://a.b.portal.example.test": false,
		"https://portal.example.test": false, "https://acme.portal.example.test.evil.test": false, "https://acmeportal.example.test": false,
	} {
		res := tests.NewBrowser(t, client.Client).Send(http.MethodOptions, login, nil, map[string]string{"Origin": origin, "Access-Control-Request-Method": "POST"})
		if got := res.Header.Get("Access-Control-Allow-Origin"); (got == origin) != allowed {
			t.Errorf("%s was answered %q", origin, got)
		}
	}
}

// A restored custom domain is checked again: with its record in place it serves as a new
// activation, without the sign-ins of before; without it, it waits seven fresh days.
func Test_v1_admin_portal_addresses_restore_ChecksADomainsRecordAgain(t *testing.T) {
	client := addressClient(t, nil)
	records := fakeDNS(t)
	exec(t, client, `delete from public.portal_addresses where id = 9601`)
	target := claimDomainAs(t, signedInPerson(t, client, "admin@example.test"), "monitor.example.test")
	records.set("monitor.example.test", target)
	checkAddresses(t, client)
	platform := "/api/v1/admin/portal-addresses/" + value[string](t, client, `select uuid::text from public.portal_addresses where host = 'monitor.example.test'`)
	browser := tests.NewBrowser(t, client.Client)
	browser.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, onDomain)
	kept := keptCookieOf(t, browser.Send(http.MethodPost, login, map[string]any{"email": "viewer@example.test", "password": tests.CastPassword, "remember": true}, onDomain))

	staff := signedInPerson(t, client, "manager@example.test")
	answers(t, staff.Send(http.MethodPost, platform+"/suspend", nil, nil), http.StatusOK, `"state":"suspended"`)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusMisdirectedRequest, `"code":"address_not_in_use"`)
	client.Travel(5 * time.Minute)
	answers(t, staff.Send(http.MethodPost, platform+"/restore", nil, nil), http.StatusOK, `"state":"active"`)
	answers(t, holding(t, client, kept).Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusUnauthorized)
	answers(t, browser.Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusUnauthorized)

	answers(t, staff.Send(http.MethodPost, platform+"/suspend", nil, nil), http.StatusOK)
	records.set("monitor.example.test", "")
	client.Travel(10 * 24 * time.Hour)
	staff = signedInPerson(t, client, "manager@example.test")
	answers(t, staff.Send(http.MethodPost, platform+"/restore", nil, nil), http.StatusOK, `"state":"waiting_dns"`)
	checkAddresses(t, client)
	addressState(t, client, "monitor.example.test", "waiting_dns")
	answers(t, tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/v1/me", nil, onDomain), http.StatusMisdirectedRequest)
}
