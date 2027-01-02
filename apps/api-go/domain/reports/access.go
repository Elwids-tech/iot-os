package reports

import (
	"context"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/sharing"
	"app/support/api"
)

// The class names the activity log and a missing row's 404 name, in the form the database has
// for every kind of row.
const (
	reportClass  = `App\Domain\Reports\Models\Report`
	editionClass = `App\Domain\Reports\Models\ReportEdition`
)

func init() {
	access.Bind(access.Binding{Parameter: "report", After: "reports", Table: "reports", Class: reportClass, Organization: "organization_id"})
	access.Bind(access.Binding{Parameter: "edition", After: "editions", Table: "report_editions", Class: editionClass, Organization: "organization_id"})
}

// shares are the members and roles a report is shared with.
var shares = sharing.Shares{Table: "public.report_shares", Column: "report_id"}

// Abilities are what a person may do with a report. Somebody who may do none of it is told
// there is no such report. Who may open one without changing it sees issued editions only.
type Abilities struct {
	Edit   bool `json:"edit"`
	Share  bool `json:"share"`
	Delete bool `json:"delete"`
	// Schedule is whether they may have it prepared by itself: that is done as them.
	Schedule bool `json:"schedule"`
	view     bool
}

// abilitiesOf are the person's for a report: everything for their own while they may make reports,
// and for everybody's with Report.manage. A share, or a report open to the organization, lets a
// person with Report.view open it, and a share to edit lets them change it too (FR-035, FR-036).
func abilitiesOf(ctx context.Context, in *access.Context, report *reportRow) (Abilities, error) {
	levels, err := shares.Levels(ctx, in, report.ID)

	return abilitiesWith(in, report, levels[report.ID]), err
}

// MayChange is whether there is a report the person may change: they may make or manage reports, or
// one is shared with them to edit.
func MayChange(ctx context.Context, in *access.Context) (bool, error) {
	if in.Can(authorization.ReportCreate) || in.Can(authorization.ReportManage) {
		return true, nil
	}
	if !in.Can(authorization.ReportView) {
		return false, nil
	}

	return db.SelectOne[bool](ctx, `select exists (select 1 from public.report_shares share join public.reports r on r.id = share.report_id
		 where r.organization_id = ? and share.level = 'edit' and `+sharing.Mine+`)`, append([]any{in.OrganizationID}, sharing.MineArgs(in)...)...)
}

func abilitiesWith(in *access.Context, report *reportRow, shared string) Abilities {
	if in.Can(authorization.ReportManage) || report.CreatedBy != nil && *report.CreatedBy == in.User.ID && in.Can(authorization.ReportCreate) {
		return Abilities{Edit: true, Share: true, Delete: true, Schedule: in.Can(authorization.DeviceView), view: true}
	}
	if !in.Can(authorization.ReportView) {
		return Abilities{}
	}

	return Abilities{Edit: shared == sharing.Edit, view: shared != "" || report.Access == sharing.Organization}
}

// opened is the path's report, when the person may open it.
func opened(r *web.Request) (*access.Context, *reportRow, Abilities, *web.Response) {
	in := access.In(r.Context())
	bound := in.BoundAt("report")
	if bound == nil || bound.OrganizationID != in.OrganizationID {
		return nil, nil, Abilities{}, api.Message(http.StatusNotFound, "")
	}
	found, err := db.Select[reportRow](r.Context(), selectReports+` where r.id = ?`, bound.ID)
	if err != nil {
		return nil, nil, Abilities{}, web.Fail(err)
	}
	if len(found) == 0 {
		return nil, nil, Abilities{}, api.Message(http.StatusNotFound, "")
	}
	can, err := abilitiesOf(r.Context(), in, &found[0])
	if err != nil {
		return nil, nil, Abilities{}, web.Fail(err)
	}
	if !can.view {
		return nil, nil, can, api.Message(http.StatusNotFound, "")
	}

	return in, &found[0], can, nil
}
