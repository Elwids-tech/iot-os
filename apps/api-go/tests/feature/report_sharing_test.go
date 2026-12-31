package feature_test

import (
	"net/http"
	"strings"
	"testing"

	"app/tests"
)

// Sharing a report (spec 046 US5): each row and column of the table of rights in data-model.md.

// memberRole is Acme's member role, which Vik has.
func (m *metering) memberRole() int64 {
	m.t.Helper()

	return value[int64](m.t, m.client, `select r.id from public.roles r join public.organizations o on o.id = r.organization_id where o.slug = 'acme-manufacturing' and r.name = 'member'`)
}

func person(t *testing.T, m *metering, email string) int64 {
	t.Helper()

	return value[int64](t, m.client, `select id from public.users where email = ?`, email)
}

func with(kind string, id int64, level string) map[string]any {
	return map[string]any{"type": kind, "id": id, "level": level}
}

// shares sets who may open a report, and answers with who can.
func (m *metering) shares(who *tests.Browser, report map[string]any, access string, want int, shares ...map[string]any) map[string]any {
	m.t.Helper()
	if shares == nil {
		shares = []map[string]any{}
	}
	answer := m.send(who, http.MethodPut, m.at(report)+"/access", map[string]any{"access": access, "shares": shares}, want)
	shown, _ := answer["data"].(map[string]any)

	return shown
}

func Test_v1_reports_the_table_of_rights(t *testing.T) {
	vik := func(m *metering, level string) map[string]any {
		return with("user", person(t, m, "viewer@example.test"), level)
	}
	type rights struct{ opens, edits, owns bool }
	for name, row := range map[string]struct {
		// may is all that Vik may do with reports; the figures of a draft need Device.view.
		may    []string
		share  func(*metering, map[string]any)
		rights rights
	}{
		"the author who may make reports": {[]string{"Report.view", "Report.create"}, func(m *metering, report map[string]any) {
			exec(t, m.client, `update public.reports set created_by = (select id from public.users where email = 'viewer@example.test') where uuid = ?::uuid`, report["uuid"])
		}, rights{true, true, true}},
		"the author who may no longer make reports": {[]string{"Report.view"}, func(m *metering, report map[string]any) {
			exec(t, m.client, `update public.reports set created_by = (select id from public.users where email = 'viewer@example.test') where uuid = ?::uuid`, report["uuid"])
		}, rights{}},
		"somebody who manages reports":   {[]string{"Report.manage"}, nil, rights{true, true, true}},
		"somebody it is not shared with": {[]string{"Report.view", "Report.create"}, nil, rights{}},
		"shared to edit": {[]string{"Report.view"}, func(m *metering, report map[string]any) {
			m.shares(m.asha, report, "restricted", http.StatusOK, vik(m, "edit"))
		}, rights{opens: true, edits: true}},
		"shared to edit with a role, and to view": {[]string{"Report.view"}, func(m *metering, report map[string]any) {
			m.shares(m.asha, report, "restricted", http.StatusOK, vik(m, "view"), with("role", m.memberRole(), "edit"))
		}, rights{opens: true, edits: true}},
		"shared to edit without Report.view": {nil, func(m *metering, report map[string]any) {
			m.shares(m.asha, report, "restricted", http.StatusOK, vik(m, "edit"))
		}, rights{}},
		"shared to view": {[]string{"Report.view"}, func(m *metering, report map[string]any) {
			m.shares(m.asha, report, "restricted", http.StatusOK, vik(m, "view"))
		}, rights{opens: true}},
		"shared to view with a role": {[]string{"Report.view"}, func(m *metering, report map[string]any) {
			m.shares(m.asha, report, "restricted", http.StatusOK, with("role", m.memberRole(), "view"))
		}, rights{opens: true}},
		"open to the organization": {[]string{"Report.view"}, func(m *metering, report map[string]any) {
			m.shares(m.asha, report, "organization", http.StatusOK)
		}, rights{opens: true}},
		"open to the organization without Report.view": {nil, func(m *metering, report map[string]any) {
			m.shares(m.asha, report, "organization", http.StatusOK)
		}, rights{}},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMetering(t, nil)
			october, issued := m.inOctober(nil)
			_, draft := m.prepares(m.asha, october, nil)
			if row.share != nil {
				row.share(m, october)
			}
			exec(t, m.client, `delete from public.role_has_permissions where role_id = ? and permission_id in (select id from public.permissions where name like 'Report.%')`, m.memberRole())
			m.vikMay(row.may...)
			status := func(may bool, good int) int {
				switch {
				case !row.rights.opens:
					return http.StatusNotFound
				case !may:
					return http.StatusForbidden
				}

				return good
			}
			// hidden is what somebody who may not change a report is not even told of.
			hidden := func(good int) int {
				if !row.rights.edits {
					return http.StatusNotFound
				}

				return good
			}
			at, first, second := m.at(october), m.edition(october, issued), m.edition(october, draft)

			// Issued editions, for everybody who may open it.
			for _, path := range []string{first, first + "/pdf", first + "/presentation"} {
				if got := m.vik.Send(http.MethodGet, path, nil, nil).Status; got != status(true, http.StatusOK) {
					t.Errorf("GET %s answers %d", strings.TrimPrefix(path, at), got)
				}
			}
			// Drafts, for who may change it.
			for _, path := range []string{second, second + "/pdf"} {
				if got := m.vik.Send(http.MethodGet, path, nil, nil).Status; got != hidden(http.StatusOK) {
					t.Errorf("the draft: GET %s answers %d", strings.TrimPrefix(path, at), got)
				}
			}
			if got := m.vik.Send(http.MethodGet, second+"/logo", nil, nil); got.Status != http.StatusNotFound {
				t.Errorf("the draft's logo answers %d", got.Status)
			}
			opened := m.send(m.vik, http.MethodGet, at, nil, status(true, http.StatusOK))
			if row.rights.opens {
				shown := opened["data"].(map[string]any)
				can, editions := shown["abilities"].(map[string]any), shown["editions"].([]any)
				if can["edit"] != row.rights.edits || can["share"] != row.rights.owns || can["delete"] != row.rights.owns {
					t.Errorf("it may %v", can)
				}
				if row.rights.edits && (len(editions) != 2 || shown["definition"] == nil || shown["next_period"] == nil) {
					t.Errorf("who may change it is shown %v", shown)
				}
				if !row.rights.edits && (len(editions) != 1 || editions[0].(map[string]any)["state"] != "issued" || shown["definition"] != nil || shown["next_period"] != nil) {
					t.Errorf("a reader is shown %v", shown)
				}
			}
			// The list says the same.
			if len(row.may) > 0 {
				listed := m.send(m.vik, http.MethodGet, m.path, nil, http.StatusOK)["data"].([]any)
				if row.rights.opens != (len(listed) == 1) {
					t.Fatalf("%d reports are listed", len(listed))
				}
				if row.rights.opens {
					one := listed[0].(map[string]any)
					if drafts := one["drafts"].([]any); row.rights.edits != (len(drafts) == 1) || one["latest_issued"] == nil || one["abilities"].(map[string]any)["edit"] != row.rights.edits {
						t.Errorf("it is listed as %v", one)
					}
				}
			}

			// Changing.
			full := m.send(m.asha, http.MethodGet, at, nil, http.StatusOK)["data"].(map[string]any)
			open := m.opened(m.asha, october, draft)
			m.send(m.vik, http.MethodGet, at+"/revisions", nil, status(row.rights.edits, http.StatusOK))
			m.send(m.vik, http.MethodPost, at+"/editions", map[string]any{}, status(row.rights.edits, http.StatusCreated))
			m.send(m.vik, http.MethodPost, first+"/correction", nil, status(row.rights.edits, http.StatusCreated))
			saved := m.send(m.vik, http.MethodPut, at, saving(full, open, nil), status(row.rights.edits, http.StatusOK))
			body := looked(open, "empty_page", "old_figures", "missing_message")
			if row.rights.edits {
				body = looked(m.opened(m.vik, saved["data"].(map[string]any)["report"].(map[string]any), draft), "empty_page", "old_figures", "missing_message")
			}
			done := m.send(m.vik, http.MethodPost, second+"/issue", body, hidden(http.StatusOK))
			if row.rights.edits {
				if by := done["data"].(map[string]any)["draft"].(map[string]any)["issued_by"].(map[string]any); by["name"] != "Vik Viewer" {
					t.Errorf("it was issued by %v", by)
				}
			}

			// Sharing and deleting, for its author and who manages reports.
			m.send(m.vik, http.MethodGet, at+"/access", nil, status(row.rights.owns, http.StatusOK))
			m.shares(m.vik, october, "organization", status(row.rights.owns, http.StatusOK))
			m.send(m.vik, http.MethodDelete, first, nil, status(row.rights.owns, http.StatusNoContent))
			m.send(m.vik, http.MethodDelete, at, nil, status(row.rights.owns, http.StatusNoContent))
		})
	}
}

func Test_v1_reports_are_shared(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.made(m.asha, nil)
	vik, role := person(t, m, "viewer@example.test"), m.memberRole()

	// Private at first.
	now := m.send(m.asha, http.MethodGet, m.at(report)+"/access", nil, http.StatusOK)["data"].(map[string]any)
	if now["access"] != "restricted" || len(now["shares"].([]any)) != 0 || now["owner"].(map[string]any)["name"] != "Asha Admin" || report["shared"] != false {
		t.Fatalf("a new report is open to %v", now)
	}
	// Itself and the second mention of somebody add nothing.
	shown := m.shares(m.asha, report, "restricted", http.StatusOK, with("user", vik, "view"), with("user", vik, "edit"), with("role", role, "edit"), with("user", person(t, m, "admin@example.test"), "view"))
	shares := shown["shares"].([]any)
	if len(shares) != 2 {
		t.Fatalf("it is shared with %v", shares)
	}
	if first, second := shares[0].(map[string]any), shares[1].(map[string]any); first["type"] != "role" || first["level"] != "edit" || first["detail"] != "Role" ||
		second["name"] != "Vik Viewer" || second["level"] != "view" || second["detail"] != "viewer@example.test" {
		t.Errorf("it is shared with %v", shares)
	}
	// The same again is no news.
	m.shares(m.asha, report, "restricted", http.StatusOK, with("role", role, "edit"), with("user", vik, "view"))
	if got := m.actions(); got != "report.created report.shared" {
		t.Errorf("recorded: %s", got)
	}
	if kept := value[string](t, m.client, `select l::text from public.activity_log l where event = 'report.shared'`); !strings.Contains(kept, "Member Vik Viewer (view)") || !strings.Contains(kept, "(edit)") {
		t.Errorf("recorded as %s", kept)
	}

	// Saving leaves the shares as they are, and the revision is not theirs.
	full := m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	if full["revision"] != report["revision"] || full["shared"] != true {
		t.Errorf("shared, it is %v", full)
	}
	m.saves(m.asha, full, m.opened(m.asha, report, full["editions"].([]any)[0].(map[string]any)), func(body map[string]any) {
		body["definition"].(map[string]any)["title"] = "Cold rooms, again"
	})
	if still := m.send(m.asha, http.MethodGet, m.at(report)+"/access", nil, http.StatusOK)["data"].(map[string]any); len(still["shares"].([]any)) != 2 {
		t.Errorf("after a save it is shared with %v", still)
	}

	// Nobody outside the organization, no unknown level, and not a hundred and one.
	outside := value[int64](t, m.client, `select r.id from public.roles r join public.organizations o on o.id = r.organization_id where o.slug = 'harbour-shop' limit 1`)
	m.refused(http.MethodPut, m.at(report)+"/access", map[string]any{"access": "restricted", "shares": []any{with("role", outside, "view")}}, "shares")
	m.refused(http.MethodPut, m.at(report)+"/access", map[string]any{"access": "restricted", "shares": []any{with("user", person(t, m, "nobody@example.test"), "view")}}, "shares")
	m.refused(http.MethodPut, m.at(report)+"/access", map[string]any{"access": "restricted", "shares": []any{with("user", vik, "own")}}, "shares.0.level")
	m.refused(http.MethodPut, m.at(report)+"/access", map[string]any{"access": "everybody", "shares": []any{}}, "access")
	m.refused(http.MethodPut, m.at(report)+"/access", map[string]any{"access": "restricted"}, "shares")

	// For another organization there is no such report (scenario 5).
	m.shares(m.asha, report, "organization", http.StatusOK)
	m.send(m.asha, http.MethodGet, m.harbourPath+"/"+report["uuid"].(string), nil, http.StatusNotFound)

	// The shares go with the report.
	m.shares(m.asha, report, "restricted", http.StatusOK, with("user", vik, "view"))
	m.send(m.asha, http.MethodDelete, m.at(report), nil, http.StatusNoContent)
	if left := value[int64](t, m.client, `select count(*) from public.report_shares`); left != 0 {
		t.Errorf("%d shares outlived their report", left)
	}
}

// Readers see the figures of devices they cannot open: an issued edition is a document (FR-037).
func Test_v1_reports_list_says_who_may_open_them(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.made(m.asha, nil)
	open := func() string {
		return asText(t, m.send(m.asha, http.MethodGet, m.path, nil, http.StatusOK)["data"].([]any)[0].(map[string]any)["open_to"])
	}
	for _, test := range []struct {
		access string
		shares []map[string]any
		want   string
	}{
		{"restricted", nil, `{"everyone":false,"people":0,"roles":0}`},
		{"restricted", []map[string]any{with("user", person(t, m, "viewer@example.test"), "view"), with("role", m.memberRole(), "edit")}, `{"everyone":false,"people":1,"roles":1}`},
		{"organization", nil, `{"everyone":true,"people":0,"roles":0}`},
	} {
		m.shares(m.asha, report, test.access, http.StatusOK, test.shares...)
		if got := open(); got != test.want {
			t.Errorf("it is open to %s, not %s", got, test.want)
		}
	}
}

func Test_v1_reports_readers_see_every_figure(t *testing.T) {
	m := newMetering(t, nil)
	report, issued := m.inOctober(nil)
	m.shares(m.asha, report, "restricted", http.StatusOK, with("user", person(t, m, "viewer@example.test"), "view"))
	exec(t, m.client, `delete from public.role_has_permissions where role_id = ? and permission_id in (select id from public.permissions where name = 'Device.view')`, m.memberRole())
	mine, theirs := m.opened(m.asha, report, issued), m.opened(m.vik, report, issued)
	if theirs["figures_hidden"] == true || asText(t, theirs["content"]) != asText(t, mine["content"]) {
		t.Errorf("a reader is shown %v", theirs)
	}
}

func Test_v1_reports_share_targets(t *testing.T) {
	m := newMetering(t, nil)
	path := strings.TrimSuffix(m.path, "/reports") + "/report-share-targets"
	found := m.send(m.asha, http.MethodGet, path+"?search=vik", nil, http.StatusOK)["data"].(map[string]any)
	users := found["users"].([]any)
	if len(users) != 1 || users[0].(map[string]any)["name"] != "Vik Viewer" || len(found["roles"].([]any)) != 0 {
		t.Errorf("it finds %v", found)
	}
	if all := m.send(m.asha, http.MethodGet, path, nil, http.StatusOK)["data"].(map[string]any); len(all["roles"].([]any)) < 3 {
		t.Errorf("without a search it offers %v", all["roles"])
	}
	m.send(m.vik, http.MethodGet, path, nil, http.StatusForbidden)
}
