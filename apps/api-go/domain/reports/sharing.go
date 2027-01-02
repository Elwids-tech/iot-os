package reports

import (
	"context"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/sharing"
	"app/support/api"
	"app/support/php"
	"app/support/runtime"
)

// ShowAccess answers GET …/reports/{report}/access: who can open the report, for somebody who may
// share it.
func ShowAccess(r *web.Request) *web.Response {
	_, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	if !can.Share {
		return api.Message(http.StatusForbidden, "")
	}

	return report.sharedWith(r.Context(), report.Access)
}

// UpdateAccess answers PUT …/reports/{report}/access: the access and the shares replaced in one
// step, never with anyone outside the organization. Readers see issued editions with their figures,
// also those of devices they could not open.
func UpdateAccess(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	if !can.Share {
		return api.Message(http.StatusForbidden, "")
	}
	asked, refused := sharing.Read(r, report.CreatedBy)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// One change of the shares at a time, so that each entry of the log says what it changed.
		found, err := db.Select[string](ctx, `select access from public.reports where id = ? for update`, report.ID)
		if err != nil || len(found) == 0 {
			return err
		}
		before, err := shares.Summary(ctx, report.ID, found[0])
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.reports set access = ? where id = ? and access <> ?`, asked.Access, report.ID, asked.Access); err != nil {
			return err
		}
		if err := shares.Replace(ctx, report.ID, asked); err != nil {
			return err
		}
		after, err := shares.Summary(ctx, report.ID, asked.Access)
		if err != nil {
			return err
		}
		changed, old := before.Changes(after)
		if len(changed) == 0 {
			return nil
		}
		one := entry("report.shared", in, report.ID, report.UUID, report.Title, nil)
		one.Changed, one.Old = changed, old

		return audit.Record(ctx, one)
	})
	if err != nil {
		return web.Fail(err)
	}

	return report.sharedWith(ctx, asked.Access)
}

func (r *reportRow) sharedWith(ctx context.Context, accessValue string) *web.Response {
	shown, err := shares.Shown(ctx, r.ID, accessValue, sharing.Author{ID: r.CreatedBy, Name: r.AuthorName})
	if err != nil {
		return web.Fail(err)
	}
	answer := php.NewObject()
	answer.Set("data", shown)

	return runtime.JSON(answer)
}

// ShareTargets answers GET …/report-share-targets: the first roles and members of the organization
// matching a search, for somebody who may make or manage reports.
func ShareTargets(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if !in.Can(authorization.ReportCreate) && !in.Can(authorization.ReportManage) {
		return api.Message(http.StatusForbidden, "")
	}

	return sharing.Targets(r)
}
