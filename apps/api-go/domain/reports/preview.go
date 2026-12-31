package reports

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The figures of a report that is not saved (spec 046 US2): the calculation of a draft, with the
// words beside the definition because there is no draft to hold them. Only the person who asked
// can read it, and it goes after a day.

// keptPreview is how long the readings of a preview serve the next one, and the draft that is
// saved from it. Each figure of a report is counted until one moment.
const keptPreview = time.Hour

// Previewed is a report that is not saved, with its figures as far as they are read.
type Previewed struct {
	Calculation ShownCalculation `json:"calculation"`
	Content     *Content         `json:"content"`
	// Blocks and Warnings are what a draft of it would have.
	Blocks   []Remark `json:"blocks"`
	Warnings []Remark `json:"warnings"`
}

// previewed is the person's latest calculation for the period of a report that was not saved.
func previewed(ctx context.Context, in *access.Context, period span, zone string, now time.Time) (*calculationRow, error) {
	found, err := db.Select[calculationRow](ctx, selectCalculations+` where c.organization_id = ? and c.user_id = ? and c.texts is not null and c.status <> 'failed'
		and c.starts_on = ?::date and c.ends_on = ?::date and c.timezone = ? and c.created_at > ? order by c.created_at desc, c.id desc limit 1`,
		in.OrganizationID, in.User.ID, period.first.Format(day), period.last.Format(day), zone, now.Add(-keptPreview))
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// preview asks for the figures of a report that is not saved, and is their calculation. The same
// report asked for again is the same calculation, and a changed one reads only what is new.
// before is the calculation of the draft it changes, null without one.
func preview(ctx context.Context, in *access.Context, definition *Definition, texts Texts, period span, zone string, before *string) (string, error) {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	written, err := json.Marshal(definition)
	if err != nil {
		return "", err
	}
	words, err := json.Marshal(texts)
	if err != nil {
		return "", err
	}
	same, err := db.Select[string](ctx, `select id::text from public.report_calculations where organization_id = ? and user_id = ? and definition = ?::jsonb and texts = ?::jsonb
		and starts_on = ?::date and ends_on = ?::date and timezone = ? and status <> 'failed' and created_at > ? order by created_at desc, id desc limit 1`,
		in.OrganizationID, in.User.ID, string(written), string(words), period.first.Format(day), period.last.Format(day), zone, now.Add(-keptPreview))
	if err != nil {
		return "", err
	}
	if len(same) > 0 {
		return same[0], nil
	}
	known, err := previewed(ctx, in, period, zone, now)
	if err != nil {
		return "", err
	}
	if known == nil && before != nil {
		if known, err = calculationOf(ctx, *before); err != nil {
			return "", err
		}
		if known != nil && (span{known.StartsOn, known.EndsOn} != period || known.Timezone != zone) {
			known = nil
		}
	}
	c, err := composerFor(definition, texts, period, zone, known, now)
	if err != nil {
		return "", err
	}
	c.compose()

	return c.begin(ctx, in, period, zone, known, &texts, now)
}

// previewOf is a calculation the person asked for, or nil.
func previewOf(ctx context.Context, in *access.Context, id string) (*calculationRow, error) {
	row, err := calculationOf(ctx, id)
	if err != nil || row == nil || row.OrganizationID != in.OrganizationID || row.UserID != in.User.ID || row.Texts == nil {
		return nil, err
	}

	return row, nil
}

// shown is what a preview shows now, with the composer that wrote it.
func (r *calculationRow) shown(ctx context.Context, in *access.Context) (*Previewed, *composer, error) {
	definition, texts := &Definition{}, Texts{}
	if err := json.Unmarshal([]byte(r.Definition), definition); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal([]byte(*r.Texts), &texts); err != nil {
		return nil, nil, err
	}
	now := date.Now(ctx)
	c, err := composerFor(definition, texts, span{r.StartsOn, r.EndsOn}, r.Timezone, r, now)
	if err != nil {
		return nil, nil, err
	}
	if err := c.aboutOrganization(ctx, in.OrganizationID); err != nil {
		return nil, nil, err
	}
	shown := &Previewed{Content: c.compose()}
	done, of := c.progress()
	shown.Calculation = ShownCalculation{UUID: r.ID, Status: r.Status, Done: done, Of: of, FinishedAt: api.TimeOrNull(r.FinishedAt)}
	shown.Blocks, shown.Warnings, err = c.remarks(shown.Content, r, now)

	return shown, c, err
}

// Preview answers POST /v1/organizations/{organization}/report-previews: it asks for the figures
// of a report that is not saved.
func Preview(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	in, fields := access.In(ctx), input.JSON(r)
	if may, err := MayChange(ctx, in); err != nil {
		return web.Fail(err)
	} else if !may {
		return api.Message(http.StatusForbidden, "")
	}
	if invalid := rules.Validate(fields, [][2]string{{"definition", "required|array"}, {"texts", "sometimes|nullable|array"}, {"starts_on", "required|string"},
		{"ends_on", "required|string"}}); invalid.Any() {
		return invalid.Response()
	}
	definition, refused, err := checked(ctx, in, fields.Values["definition"], nil)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	zone, err := zoneOf(ctx, in.OrganizationID, definition)
	if err != nil {
		return web.Fail(err)
	}
	period, refused := periodOf(ctx, fields, definition.Period.Unit, zone)
	if refused != nil {
		return refused
	}
	texts, invalid, err := textsSent(ctx, in, fields.Values["texts"], definition, period)
	if err != nil {
		return web.Fail(err)
	}
	if invalid.Any() {
		return invalid.Response()
	}
	var id string
	if err := db.Transaction(ctx, func(ctx context.Context) error {
		id, err = preview(ctx, in, definition, texts, period, zone, nil)

		return err
	}); err != nil {
		return web.Fail(err)
	}

	return previewAnswer(ctx, in, id, http.StatusAccepted)
}

// textsSent reads the words of a proposal, which say themselves who wrote them.
func textsSent(ctx context.Context, in *access.Context, sent php.Value, definition *Definition, period span) (Texts, *api.Invalid, error) {
	if sent == nil {
		return Texts{}, &api.Invalid{}, nil
	}
	texts, invalid := textsFrom(sent, definition, period, Texts{})
	if !invalid.Any() {
		if err := listedHere(ctx, in.OrganizationID, definition, texts, Texts{}, invalid); err != nil {
			return nil, nil, err
		}
	}
	// A preview keeps the marks of who wrote what, so that it shows what waits for the person.
	for id, page := range texts {
		for field, text := range map[string]*Text{"message": page.Message, "body": page.Body} {
			if by := rules.String(at(sent, id, field, "by")); text != nil && slices.Contains([]string{"agent", "assistant"}, by) {
				text.By = by
				// Their own numbers in it are theirs.
				for _, one := range listOf(at(sent, id, field, "unmatched")) {
					if at(one, "confirmed_by") != nil {
						text.Unmatched = append(text.Unmatched, Unmatched{Text: rules.String(at(one, "text")), ConfirmedBy: &in.User.ID})
					}
				}
			}
		}
	}

	return texts, invalid, nil
}

// at is the value at a path of objects, or nil.
func at(value php.Value, path ...string) php.Value {
	for _, key := range path {
		fields, isObject := php.ObjectOf(value)
		if !isObject {
			return nil
		}
		value = fields.Values[key]
	}

	return value
}

func listOf(value php.Value) php.List {
	items, _ := value.(php.List)

	return items
}

// ShowPreview answers GET /v1/organizations/{organization}/report-previews/{calculation}.
func ShowPreview(r *web.Request) *web.Response {
	ctx := r.Context()
	if refused := access.Authorize(ctx, authorization.DeviceView); refused != nil {
		return refused
	}
	id, valid := uuid(r.PathValue("calculation"))
	if !valid {
		return api.Message(http.StatusNotFound, "")
	}

	return previewAnswer(ctx, access.In(ctx), id, http.StatusOK)
}

func previewAnswer(ctx context.Context, in *access.Context, id string, status int) *web.Response {
	row, err := previewOf(ctx, in, id)
	if err != nil {
		return web.Fail(err)
	}
	if row == nil {
		return api.Message(http.StatusNotFound, "")
	}
	shown, _, err := row.shown(ctx, in)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": shown}).WithStatus(status)
}
