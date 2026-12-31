package reports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Issuing an edition (research R3, R4): what the author looked at is fixed, as a document and as a
// PDF. Nothing is calculated, so a late reading cannot change what somebody has checked.

const (
	figuresMoved = "The figures have changed since you looked at them. Read the pages again, then issue."
	notYet       = "This edition cannot be issued yet."
	readFirst    = "Read the warnings first."
)

// Issue answers POST …/reports/{report}/editions/{edition}/issue.
func Issue(r *web.Request) *web.Response {
	in, report, found, refused := draftToChange(r)
	if refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}, {"calculation_uuid", "required|uuid"},
		{"accept", "sometimes|array|max:20"}, {"accept.*", "required|string|max:64"}}); invalid.Any() {
		return invalid.Response()
	}
	calculation, _ := uuid(fields.Values["calculation_uuid"])
	accepted := []string{}
	if listed, isArray := php.ObjectOf(fields.Values["accept"]); isArray {
		for _, key := range listed.Keys {
			accepted = append(accepted, rules.String(listed.Values[key]))
		}
	}
	wrote := false
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		return issue(ctx, in, report.ID, found.ID, int(rules.Whole(fields.Values["revision"])), calculation, accepted, nil, &wrote)
	})
	if err != nil && wrote {
		removeFiles(context.WithoutCancel(r.Context()), found.UUID)
	}

	return answered(r.Context(), in, report.ID, &found.ID, err, http.StatusOK)
}

// issue fixes the draft. It sets wrote once there are files that a failure has to remove. origin is
// null for a person, else what issued it by itself, which the edition says.
func issue(ctx context.Context, in *access.Context, reportID, draftID int64, revision int, calculation string, accepted []string, origin *string, wrote *bool) error {
	// Two people at once: the second finds it issued.
	if _, err := db.Exec(ctx, `select id from public.reports where id = ? for update`, reportID); err != nil {
		return err
	}
	rows, err := db.Select[reportRow](ctx, selectReports+` where r.id = ?`, reportID)
	if err != nil {
		return err
	}
	one, err := edition(ctx, reportID, `e.id = ?`, draftID)
	if err != nil {
		return err
	}
	switch {
	case len(rows) == 0 || one == nil:
		return input.Refuse(api.Message(http.StatusNotFound, ""))
	case one.State != draft:
		return input.Refuse(api.Message(http.StatusConflict, alreadyIssued))
	case rows[0].Revision != revision:
		return input.Refuse(api.Message(http.StatusConflict, stale))
	case one.CalculationID == nil || *one.CalculationID != calculation:
		return input.Refuse(api.Message(http.StatusConflict, figuresMoved))
	}
	report := &rows[0]
	now := date.Now(ctx).UTC().Truncate(time.Second)
	c, row, err := one.composer(ctx, in, report, now)
	if err != nil {
		return err
	}
	if origin != nil {
		c.issuedFor = in.User.Name
	}
	content := c.compose()
	blocks, warnings, err := c.remarks(content, row, now)
	if err != nil {
		return err
	}
	if full, err := fullReport(ctx, reportID, c.at.unit); err != nil {
		return err
	} else if full != nil {
		blocks = append(blocks, *full)
	}
	if len(blocks) > 0 {
		return input.Refuse(web.JSON(map[string]any{"message": notYet, "blocks": blocks}).WithStatus(http.StatusUnprocessableEntity))
	}
	unread := slices.DeleteFunc(warnings, func(warning Remark) bool { return slices.Contains(accepted, warning.Code) })
	if len(unread) > 0 {
		return input.Refuse(web.JSON(map[string]any{"message": readFirst, "warnings": unread}).WithStatus(http.StatusUnprocessableEntity))
	}

	logo, err := logoNow(ctx, in.OrganizationID)
	if err != nil {
		return err
	}
	// Who issues it has read that a limit was an AI's choice, and stands for it.
	if len(c.doubted) > 0 {
		if c, _, err = one.composer(ctx, in, report, now); err != nil {
			return err
		}
		c.confirmed = true
		content = c.compose()
	}
	content = content.inPrint()
	content.Logo = logo != nil
	written, err := json.Marshal(content)
	if err != nil {
		return err
	}
	drawn, err := content.draw(printing{At: now, Version: one.Version, Logo: logo})
	if err != nil {
		return err
	}
	disk, at := storage.Use(filesDisk), folderOf(one.UUID)
	*wrote = true
	if logo != nil {
		if err := disk.Put(ctx, at+"/"+logoName, logo); err != nil {
			return err
		}
	}
	if err := disk.Put(ctx, at+"/"+pdfName, drawn); err != nil {
		return err
	}
	kept, err := json.Marshal(c.kept())
	if err != nil {
		return err
	}
	hash := sha256.Sum256(drawn)
	if _, err := db.Exec(ctx, `update public.report_editions set state = 'issued', content = ?::jsonb, calculation_id = null, pdf_path = ?, pdf_sha256 = ?, pdf_bytes = ?, answers = ?::jsonb,
			issued_by = ?, issued_at = ?, updated_at = ?, issued_automatically = ?, held_reason = null, held_message = null where id = ?`,
		string(written), at+"/"+pdfName, hex.EncodeToString(hash[:]), len(drawn), string(kept), in.User.ID, now, now, origin != nil, one.ID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.reports set updated_at = ? where id = ?`, now, reportID); err != nil {
		return err
	}

	return audit.Record(ctx, entry("report.edition.issued", in, report.ID, report.UUID, report.Title, detailsOf(one.period(), one.Version, origin)))
}

// fullReport is why a report takes no more issued editions, null while it does.
func fullReport(ctx context.Context, report int64, unit string) (*Remark, error) {
	held, err := db.SelectOne[int](ctx, `select count(*) from public.report_editions where report_id = ? and state = 'issued'`, report)
	if err != nil || held < mostIssued(unit) {
		return nil, err
	}

	return &Remark{Code: "too_many_editions", Message: "This report has " + strconv.Itoa(held) + " issued editions, the most it can keep. Delete one first."}, nil
}

// mostIssued is how many issued editions a report keeps: five years of weeks, or two of days.
func mostIssued(unit string) int {
	if unit == oneDay {
		return maxIssuedDays
	}

	return maxIssued
}

// issuedContent is the document an issued edition keeps.
func (e editionRow) issuedContent(ctx context.Context) (*Content, error) {
	stored, err := db.SelectOne[string](ctx, `select content::text from public.report_editions where id = ?`, e.ID)
	if err != nil {
		return nil, err
	}
	content := &Content{}

	return content, json.Unmarshal([]byte(stored), content)
}

// ShowPDF answers GET …/reports/{report}/editions/{edition}/pdf: the file an edition was issued
// with, or a draft as it would be issued now.
func ShowPDF(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	found, err := editionOf(r, report, can)
	if err != nil {
		return web.Fail(err)
	}
	if found == nil {
		return api.Message(http.StatusNotFound, "")
	}
	var file []byte
	var name string
	if found.State == draft {
		if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
			return refused
		}
		file, name, err = found.drawDraft(r.Context(), in, report)
	} else {
		file, name, err = found.issuedFile(r.Context())
	}
	if err != nil {
		return web.Fail(err)
	}
	disposition := "inline"
	if asked := api.Query(r)["download"]; asked == "1" {
		disposition = "attachment"
	}

	return web.Text(string(file)).
		WithHeader("Content-Type", "application/pdf").
		WithHeader("Content-Length", strconv.Itoa(len(file))).
		WithHeader("Content-Disposition", api.Disposition(disposition, name)).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Cache-Control", "no-store, private")
}

const notIssuedYet = "Issue the report first. A presentation is made from an issued edition."

// presentationType is the media type of a .pptx.
const presentationType = "application/vnd.openxmlformats-officedocument.presentationml.presentation"

// ShowPresentation answers GET …/reports/{report}/editions/{edition}/presentation: the pages of an
// issued edition as slides a person can edit. It is written from the kept content each time: the
// PDF is the record, and this is a copy to work with.
func ShowPresentation(r *web.Request) *web.Response {
	_, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	found, err := editionOf(r, report, can)
	if err != nil {
		return web.Fail(err)
	}
	if found == nil {
		return api.Message(http.StatusNotFound, "")
	}
	if found.State == draft {
		return api.Message(http.StatusConflict, notIssuedYet)
	}
	content, err := found.issuedContent(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	logo, err := storage.Use(filesDisk).Get(r.Context(), folderOf(found.UUID)+"/"+logoName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return web.Fail(err)
	}
	file, err := content.present(printing{At: *found.IssuedAt, Version: found.Version, Logo: logo})
	if err != nil {
		return web.Fail(err)
	}

	return web.Text(string(file)).
		WithHeader("Content-Type", presentationType).
		WithHeader("Content-Length", strconv.Itoa(len(file))).
		WithHeader("Content-Disposition", api.Disposition("attachment", strings.TrimSuffix(content.fileName(found.Version, false), ".pdf")+".pptx")).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Cache-Control", "no-store, private")
}

// ShowLogo answers GET …/reports/{report}/editions/{edition}/logo: the logo an edition was issued
// with, or the one a draft would be issued with now. Without one it is 404.
func ShowLogo(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	found, err := editionOf(r, report, can)
	if err != nil {
		return web.Fail(err)
	}
	if found == nil {
		return api.Message(http.StatusNotFound, "")
	}
	var logo []byte
	if found.State == draft {
		logo, err = logoNow(r.Context(), in.OrganizationID)
	} else {
		logo, err = storage.Use(filesDisk).Get(r.Context(), folderOf(found.UUID)+"/"+logoName)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return web.Fail(err)
	}
	if len(logo) == 0 {
		return api.Message(http.StatusNotFound, "")
	}

	return web.Text(string(logo)).
		WithHeader("Content-Type", "image/png").
		WithHeader("Content-Length", strconv.Itoa(len(logo))).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Cache-Control", "no-store, private")
}

// drawDraft is a draft's PDF, drawn now and marked as a draft.
func (e editionRow) drawDraft(ctx context.Context, in *access.Context, report *reportRow) ([]byte, string, error) {
	now := date.Now(ctx)
	c, _, err := e.composer(ctx, in, report, now)
	if err != nil {
		return nil, "", err
	}
	logo, err := logoNow(ctx, in.OrganizationID)
	if err != nil {
		return nil, "", err
	}
	content := c.compose().inPrint()
	drawn, err := content.draw(printing{At: now, Draft: true, Version: e.Version, Logo: logo})

	return drawn, content.fileName(e.Version, true), err
}

// issuedFile is the file as it was issued. When it is missing it is drawn again from the content.
func (e editionRow) issuedFile(ctx context.Context) ([]byte, string, error) {
	content, err := e.issuedContent(ctx)
	if err != nil {
		return nil, "", err
	}
	name := content.fileName(e.Version, false)
	disk := storage.Use(filesDisk)
	file, err := disk.Get(ctx, folderOf(e.UUID)+"/"+pdfName)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return file, name, err
	}
	slog.WarnContext(ctx, "The PDF of a report's edition is missing and was drawn again.", "edition", e.UUID)
	logo, err := disk.Get(ctx, folderOf(e.UUID)+"/"+logoName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	drawn, err := content.draw(printing{At: *e.IssuedAt, Version: e.Version, Logo: logo})

	return drawn, name, err
}

// notInNames are the signs that a file's name cannot have on every computer.
var notInNames = strings.NewReplacer(": ", " - ", "/", "-", "\\", "-", ":", "-", "*", "-", "?", "", `"`, "'", "<", "-", ">", "-", "|", "-")

// fileName is what a person's download, or the file in an email, is called.
func (c *Content) fileName(version int, draft bool) string {
	name := c.Title + ", " + c.Period.Label
	if version > 1 {
		name += ", version " + strconv.Itoa(version)
	}
	if draft {
		name += ", draft"
	}

	return notInNames.Replace(name) + ".pdf"
}
