package feature_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/laraveltest"
	"go.laravel.com/storage"

	"app/domain/reports"
	"app/tests"
)

// A report as a PDF (spec 046, FR-025): the file an edition was issued with, and a draft as it
// would be issued.

// withoutDevices takes the devices from Acme's members.
const withoutDevices = `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')
	and role_id in (select r.id from public.roles r join public.organizations o on o.id = r.organization_id where o.slug = 'acme-manufacturing' and r.name = 'member')`

func Test_v1_reports_a_draft_as_pdf(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	path := m.edition(report, draft) + "/pdf"
	res := m.asha.Send(http.MethodGet, path, nil, nil)
	answers(t, res, http.StatusOK)
	for name, want := range map[string]string{"Content-Type": "application/pdf", "Cache-Control": "no-store, private", "X-Content-Type-Options": "nosniff",
		"Content-Disposition": `inline; filename="Cold rooms, November 2026, draft.pdf"`} {
		if got := res.Header.Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	text := tests.PDFText(t, []byte(res.Body))
	for _, want := range []string{"Cold rooms", "Energy was 4,500 kWh, 9.3% less than October", "4,500 kWh", "Cold room 1", "1 of "} {
		if !strings.Contains(text, want) {
			t.Errorf("the PDF does not say %q:\n%s", want, text)
		}
	}
	for i, page := range strings.Split(strings.TrimSuffix(text, "\f"), "\f") {
		if !strings.Contains(page, "Draft") {
			t.Errorf("page %d does not say it is a draft", i+1)
		}
	}
	if got := m.asha.Send(http.MethodGet, path+"?download=1", nil, nil).Header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
		t.Errorf("the download is %q", got)
	}
	// Without the devices there are no figures in a draft.
	answers(t, m.vik.Send(http.MethodGet, path, nil, nil), http.StatusNotFound)
	m.vikMay("Report.manage")
	answers(t, m.vik.Send(http.MethodGet, path, nil, nil), http.StatusOK)
	exec(t, m.client, withoutDevices)
	answers(t, m.vik.Send(http.MethodGet, path, nil, nil), http.StatusForbidden)
}

func Test_v1_reports_an_issued_pdf_is_the_same_every_time(t *testing.T) {
	m := newMetering(t, nil)
	report, edition := m.issued(nil, "empty_page")
	path := m.edition(report, edition) + "/pdf"
	want := value[string](t, m.client, `select pdf_sha256 from public.report_editions`)
	hash := func(who *tests.Browser) string {
		t.Helper()
		res := who.Send(http.MethodGet, path, nil, nil)
		answers(t, res, http.StatusOK)
		if strings.Contains(tests.PDFText(t, []byte(res.Body)), "Draft") {
			t.Error("an issued edition says it is a draft")
		}
		sum := sha256.Sum256([]byte(res.Body))

		return hex.EncodeToString(sum[:])
	}
	// Who may open the report reads it, without seeing the devices.
	m.vikMay("Report.manage")
	exec(t, m.client, withoutDevices)
	for _, who := range []*tests.Browser{m.asha, m.vik, m.asha} {
		if got := hash(who); got != want {
			t.Errorf("the file is %s, want %s", got, want)
		}
	}
	answers(t, m.asha.Send(http.MethodGet, strings.Replace(path, m.path, m.harbourPath, 1), nil, nil), http.StatusNotFound)
	// A file that is gone is drawn again, to the same bytes.
	if err := storage.Use("local").DeleteDirectory(m.client.Context(), "reports/"+edition["uuid"].(string)); err != nil {
		t.Fatal(err)
	}
	if got := hash(m.asha); got != want {
		t.Errorf("drawn again it is %s, want %s", got, want)
	}
}

// logoFile is a picture of a width.
func logoFile(t *testing.T, width int) []byte {
	t.Helper()
	var drawn bytes.Buffer
	if err := png.Encode(&drawn, image.NewNRGBA(image.Rect(0, 0, width, 40))); err != nil {
		t.Fatal(err)
	}

	return drawn.Bytes()
}

// brandLogo gives an organization or an account a logo of one size, and its file.
func brandLogo(t *testing.T, client *laraveltest.Client, owner, uuid string, width int) {
	t.Helper()
	file := "branding/" + uuid + "/logo.png"
	if err := storage.Use("local").Put(client.Context(), file, logoFile(t, width)); err != nil {
		t.Fatal(err)
	}
	column, from := "organization_id", `public.organizations where slug = 'acme-manufacturing'`
	if owner == "account" {
		column, from = "billing_account_id", `public.billing_accounts where id = 1`
	}
	exec(t, client, `insert into public.brand_assets (uuid, `+column+`, role, content_hash, variants, created_at, updated_at)
		select ?, id, 'logo', repeat('d', 64), json_build_object('logo', json_build_object('path', ?::text, 'type', 'image/png', 'size', 1)), now(), now() from `+from, uuid, file)
	if owner == "account" {
		exec(t, client, `update public.brands set logo_asset_id = (select id from public.brand_assets where uuid = ?) where billing_account_id = 1`, uuid)
	} else {
		exec(t, client, `update public.organizations set logo_asset_id = (select id from public.brand_assets where uuid = ?) where slug = 'acme-manufacturing'`, uuid)
	}
}

// An edition keeps the logo it was issued with: the organization's own, else its account's.
func Test_v1_reports_an_edition_keeps_its_logo(t *testing.T) {
	m := newMetering(t, nil)
	exec(t, m.client, recordedSQL(t, "firmware-starters.setup"))
	width := func(edition map[string]any) int {
		t.Helper()
		kept, err := storage.Use("local").Get(m.client.Context(), "reports/"+edition["uuid"].(string)+"/logo.png")
		if err != nil {
			t.Fatal(err)
		}
		size, err := png.DecodeConfig(bytes.NewReader(kept))
		if err != nil {
			t.Fatal(err)
		}

		return size.Width
	}
	// shown is how wide the logo on the pages is, 0 for none.
	shown := func(who *tests.Browser, report, edition map[string]any) int {
		t.Helper()
		answer := who.Send(http.MethodGet, m.edition(report, edition)+"/logo", nil, nil)
		if answer.Status == http.StatusNotFound {
			return 0
		}
		size, err := png.DecodeConfig(bytes.NewReader([]byte(answer.Body)))
		if err != nil || answer.Header.Get("Content-Type") != "image/png" {
			t.Fatalf("the logo is %s: %v", answer.Header.Get("Content-Type"), err)
		}

		return size.Width
	}
	brandLogo(t, m.client, "account", "00000000-0000-4000-8000-0000000e8201", 111)
	report, first := m.issued(nil, "empty_page")
	if first["content"].(map[string]any)["logo"] != true || width(first) != 111 {
		t.Errorf("the account's logo is not kept: %v", first["content"].(map[string]any)["logo"])
	}
	brandLogo(t, m.client, "organization", "00000000-0000-4000-8000-0000000e8202", 222)
	other, second := m.issued(nil, "empty_page")
	if shown(m.asha, report, first) != 111 || shown(m.asha, other, second) != 222 {
		t.Errorf("the pages show logos %d and %d wide", shown(m.asha, report, first), shown(m.asha, other, second))
	}
	if width(second) != 222 || width(first) != 111 {
		t.Errorf("the logos are %d and %d wide", width(first), width(second))
	}
	// A logo without its file keeps nobody from issuing.
	if err := storage.Use("local").DeleteDirectory(m.client.Context(), "branding"); err != nil {
		t.Fatal(err)
	}
	bare, third := m.issued(nil, "empty_page")
	if third["content"].(map[string]any)["logo"] != false || shown(m.asha, bare, third) != 0 {
		t.Error("an edition says it has a logo that was not there")
	}
}

func Test_report_files_without_an_edition_are_pruned(t *testing.T) {
	m := newMetering(t, nil)
	_, edition := m.issued(nil, "empty_page")
	ctx, disk := m.client.Context(), storage.Use("local")
	kept, gone, lately := "reports/"+edition["uuid"].(string)+"/report.pdf", "reports/00000000-0000-4000-8000-0000000e8301/report.pdf", "reports/00000000-0000-4000-8000-0000000e8302/report.pdf"
	for _, path := range []string{gone, lately} {
		if err := disk.Put(ctx, path, []byte("pdf")); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, path := range []string{kept, gone} {
		file, err := disk.Path(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, folders, err := reports.Prune(ctx); err != nil || folders != 1 {
		t.Errorf("%d folders were removed: %v", folders, err)
	}
	if !m.hasFile(kept) || m.hasFile(gone) || !m.hasFile(lately) {
		t.Errorf("left: the edition's %v, no edition's %v, a new one's %v", m.hasFile(kept), m.hasFile(gone), m.hasFile(lately))
	}
}

// An issued edition as slides (FR-033): for who may open it, and never a draft.
func Test_v1_reports_an_issued_edition_as_a_presentation(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	refused := m.asha.Send(http.MethodGet, m.edition(report, draft)+"/presentation", nil, nil)
	answers(t, refused, http.StatusConflict)
	if !strings.Contains(refused.Body, "Issue the report first") {
		t.Errorf("a draft is refused with %s", refused.Body)
	}
	edition := m.issue(m.asha, report, draft, looked(m.opened(m.asha, report, draft), "empty_page"), http.StatusOK)["data"].(map[string]any)["draft"].(map[string]any)
	path := m.edition(report, edition) + "/presentation"
	res := m.asha.Send(http.MethodGet, path, nil, nil)
	answers(t, res, http.StatusOK)
	for name, want := range map[string]string{"Content-Type": "application/vnd.openxmlformats-officedocument.presentationml.presentation", "Cache-Control": "no-store, private", "X-Content-Type-Options": "nosniff",
		"Content-Disposition": `attachment; filename="Cold rooms, November 2026.pptx"`} {
		if got := res.Header.Get(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	archive, err := zip.NewReader(strings.NewReader(res.Body), int64(len(res.Body)))
	if err != nil {
		t.Fatal(err)
	}
	first, err := archive.Open("ppt/slides/slide1.xml")
	if err != nil {
		t.Fatal(err)
	}
	slide, err := io.ReadAll(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Energy was 4,500 kWh, 9.3% less than October", "Cold rooms", "Issued on "} {
		if !strings.Contains(string(slide), want) {
			t.Errorf("the first slide does not say %q", want)
		}
	}
	// Who may not open the report does not find it. Who may needs no devices.
	answers(t, m.vik.Send(http.MethodGet, path, nil, nil), http.StatusNotFound)
	m.vikMay("Report.manage")
	exec(t, m.client, withoutDevices)
	answers(t, m.vik.Send(http.MethodGet, path, nil, nil), http.StatusOK)
	answers(t, m.asha.Send(http.MethodGet, strings.Replace(path, m.path, m.harbourPath, 1), nil, nil), http.StatusNotFound)
	// The PDF stays the record.
	if got := value[int64](t, m.client, `select count(*) from public.report_editions where state = 'issued' and pdf_sha256 is not null`); got != 1 {
		t.Errorf("%d issued editions have their PDF", got)
	}
}
