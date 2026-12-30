package reports

import (
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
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

// Abilities are what a person may do with a report. Somebody who may do none of it is told
// there is no such report. Sharing adds people who may open one, and no more (step 5).
type Abilities struct {
	Edit   bool `json:"edit"`
	Delete bool `json:"delete"`
	view   bool
}

// abilitiesOf are the person's for a report by its author: their own while they may make
// reports, and everybody's with Report.manage (FR-035).
func abilitiesOf(in *access.Context, author *int64) Abilities {
	may := in.Can(authorization.ReportManage) || author != nil && *author == in.User.ID && in.Can(authorization.ReportCreate)

	return Abilities{Edit: may, Delete: may, view: may}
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
	can := abilitiesOf(in, found[0].CreatedBy)
	if !can.view {
		return nil, nil, can, api.Message(http.StatusNotFound, "")
	}

	return in, &found[0], can, nil
}
