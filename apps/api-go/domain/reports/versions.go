package reports

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/support/api"
	"app/support/figures"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The versions of a report (FR-024): what each save left, whose it was, and an earlier one as the
// current one again.

// version is one of them, to be saved again.
type version struct {
	revision   int
	definition *Definition
	// texts are nil for a save that named no draft, or whose draft is no draft any more.
	texts Texts
}

// ShownVersion is a version in the list.
type ShownVersion struct {
	Revision int `json:"revision"`
	// Origin is agent or assistant, null for a person's own save.
	Origin *string `json:"origin"`
	Title  string  `json:"title"`
	Pages  int     `json:"pages"`
	// Edition is the draft whose words it has, null without one.
	Edition *ListedPeriod `json:"edition"`
	By      *Person       `json:"by"`
	At      string        `json:"at"`
	Current bool          `json:"current"`
}

// Revisions answers GET /v1/organizations/{organization}/reports/{report}/revisions.
func Revisions(r *web.Request) *web.Response {
	_, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	if !can.Edit {
		return api.Message(http.StatusForbidden, "")
	}
	kept, err := db.Select[struct {
		Revision  int
		Origin    *string
		Title     string
		Pages     int
		Edition   *string
		StartsOn  *time.Time
		EndsOn    *time.Time
		CreatedBy *int64
		Name      *string
		CreatedAt time.Time
	}](r.Context(), `select v.revision, v.origin, v.definition->>'title' as title, jsonb_array_length(v.definition->'pages') as pages,
			e.uuid::text as edition, e.starts_on, e.ends_on, v.created_by, u.name, v.created_at
		  from public.report_revisions v
		  left join public.report_editions e on e.id = v.edition_id
		  left join public.users u on u.id = v.created_by
		 where v.report_id = ? order by v.revision desc`, report.ID)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]ShownVersion, len(kept))
	for i, one := range kept {
		shown[i] = ShownVersion{Revision: one.Revision, Origin: one.Origin, Title: one.Title, Pages: one.Pages, By: person(one.CreatedBy, one.Name),
			At: api.Time(one.CreatedAt), Current: one.Revision == report.Revision}
		if one.Edition != nil {
			shown[i].Edition = &ListedPeriod{*one.Edition, one.StartsOn.Format(day), one.EndsOn.Format(day)}
		}
	}

	return web.JSON(map[string]any{"data": shown})
}

// Restore answers POST …/reports/{report}/revisions/{number}/restore: an earlier version is saved
// again as the newest. Its words come back where its draft still is one.
func Restore(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	if !can.Edit {
		return api.Message(http.StatusForbidden, "")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		return api.Message(http.StatusNotFound, "")
	}
	ctx := r.Context()
	var saved *int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		asked := change{revision: int(rules.Whole(fields.Values["revision"])), fields: php.NewObject()}
		// Another save may take the version away; the check of the revision comes first.
		locked, err := db.Select[int](ctx, `select revision from public.reports where id = ? for update`, report.ID)
		switch {
		case err != nil:
			return err
		case len(locked) == 0:
			return input.Refuse(api.Message(http.StatusNotFound, ""))
		case locked[0] != asked.revision:
			return input.Refuse(api.Message(http.StatusConflict, stale))
		}
		if err := asked.toVersion(ctx, report.ID, number); err != nil {
			return err
		}
		saved, err = save(ctx, in, report.ID, &asked)

		return err
	})

	return answered(ctx, in, report.ID, saved, err, http.StatusOK)
}

// toVersion makes the change one that brings a version back.
func (c *change) toVersion(ctx context.Context, report int64, number int) error {
	kept, err := db.Select[struct {
		Definition string
		Texts      *string
		Edition    *string
	}](ctx, `select v.definition::text as definition, v.texts::text as texts, e.uuid::text as edition
		  from public.report_revisions v
		  left join public.report_editions e on e.id = v.edition_id and e.state = 'draft'
		 where v.report_id = ? and v.revision = ?`, report, number)
	if err != nil {
		return err
	}
	if len(kept) == 0 {
		return input.Refuse(api.Message(http.StatusNotFound, ""))
	}
	back := &version{revision: number, definition: &Definition{}}
	if err := json.Unmarshal([]byte(kept[0].Definition), back.definition); err != nil {
		return err
	}
	c.edition = kept[0].Edition
	if c.edition != nil && kept[0].Texts != nil {
		if err := json.Unmarshal([]byte(*kept[0].Texts), &back.texts); err != nil {
			return err
		}
	}
	if c.edition == nil {
		// Its draft is gone or issued: the newest one takes the pages.
		if newest, err := edition(ctx, report, `e.state = 'draft'`+latestFirst); err != nil {
			return err
		} else if newest != nil {
			c.edition = &newest.UUID
		}
	}
	c.restores = back
	c.document, _ = php.Decode([]byte(kept[0].Definition))

	return nil
}

// ConfirmNumber answers POST …/reports/{report}/editions/{edition}/numbers: the person stands for
// a number of an agent's text that matches no figure.
func ConfirmNumber(r *web.Request) *web.Response {
	in, report, found, refused := draftToChange(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"page_id", "required|string"}, {"text", "required|string|max:200"}}); invalid.Any() {
		return invalid.Response()
	}
	page, number := rules.String(fields.Values["page_id"]), rules.String(fields.Values["text"])
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.reports where id = ? for update`, report.ID); err != nil {
			return err
		}
		now, err := edition(ctx, report.ID, `e.id = ? and e.state = 'draft'`, found.ID)
		if err != nil {
			return err
		}
		if now == nil {
			return input.Refuse(api.Message(http.StatusNotFound, ""))
		}
		texts, err := now.texts()
		if err != nil {
			return err
		}
		if !texts.confirm(page, number, in.User.ID) {
			return input.Refuse(api.Refused("text", "No text of an agent on this page has this number."))
		}
		written, err := json.Marshal(texts)
		if err != nil {
			return err
		}
		at := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.report_editions set texts = ?::jsonb, updated_at = ? where id = ?`, string(written), at, now.ID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.reports set revision = revision + 1, updated_by = ?, updated_at = ? where id = ?`, in.User.ID, at, report.ID); err != nil {
			return err
		}
		isNew, err := keep(ctx, in, report.ID, &now.ID, nil, true, at)
		if err != nil || !isNew {
			return err
		}

		return audit.Record(ctx, entry("report.updated", in, report.ID, report.UUID, report.Title, detailsOf(now.period(), now.Version, nil)))
	})

	return answered(r.Context(), in, report.ID, &found.ID, err, http.StatusOK)
}

// confirm notes who stands for a number of an AI's words on a page, and says whether there is
// one.
func (t Texts) confirm(page, number string, by int64) bool {
	confirmed := false
	for _, text := range []*Text{t[page].Message, t[page].Body} {
		if text == nil || text.By != AgentOrigin && text.By != AssistantOrigin || !strings.Contains(figures.Plain(text.Text), number) {
			continue
		}
		confirmed = true
		if !slices.ContainsFunc(text.Unmatched, func(one Unmatched) bool { return one.Text == number }) {
			text.Unmatched = append(text.Unmatched, Unmatched{number, &by})
		}
	}

	return confirmed
}
