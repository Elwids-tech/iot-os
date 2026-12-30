package reports

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"

	"app/domain/branding"
)

// The files of issued editions, on the private disk: the PDF and the logo it was drawn with, in a
// folder of the edition's (research R4). They are written before the row says it is issued, and
// removed after the row's deletion is committed, so a row never lacks its files. The daily task
// removes a folder no row has.

const (
	filesDisk = "local"
	folder    = "reports"
	logoName  = "logo.png"
	pdfName   = "report.pdf"
)

func folderOf(edition string) string { return folder + "/" + edition }

// removeFiles removes the folders of editions that are gone. One that stays behind is found by the
// daily task, so it fails nothing.
func removeFiles(ctx context.Context, editions ...string) {
	for _, edition := range editions {
		if err := storage.Use(filesDisk).DeleteDirectory(ctx, folderOf(edition)); err != nil {
			slog.WarnContext(ctx, "The files of a report's edition are left behind.", "edition", edition, "error", err.Error())
		}
	}
}

// logoNow is the logo the organization shows now, nil for none. A picture whose file is gone does
// not keep a report from being issued.
func logoNow(ctx context.Context, organization int64) ([]byte, error) {
	asset, err := branding.LogoOf(ctx, organization)
	if err != nil || asset == nil {
		return nil, err
	}
	logo, err := branding.LogoFile(ctx, *asset)
	if errors.Is(err, fs.ErrNotExist) {
		slog.WarnContext(ctx, "A logo has no file.", "asset", *asset)

		return nil, nil
	}

	return logo, err
}

// pruneFiles removes the folders no edition has. One written lately may belong to an edition that
// is being issued now.
func pruneFiles(ctx context.Context) (int64, error) {
	disk, before := storage.Use(filesDisk), date.Now(ctx).Add(-keptFor)
	if exists, err := disk.DirectoryExists(ctx, folder); err != nil || !exists {
		return 0, err
	}
	stale := []string{}
	for directory, err := range disk.Directories(ctx, folder) {
		if err != nil {
			return 0, err
		}
		recent, err := changedSince(ctx, disk, directory, before)
		if err != nil {
			return 0, err
		}
		if !recent {
			stale = append(stale, path.Base(directory))
		}
	}
	kept, err := db.Select[string](ctx, `select uuid::text from public.report_editions where uuid::text = any(?) and state = 'issued'`, stale)
	if err != nil {
		return 0, err
	}
	has := map[string]bool{}
	for _, edition := range kept {
		has[edition] = true
	}
	removed := int64(0)
	for _, edition := range stale {
		if has[edition] {
			continue
		}
		if err := disk.DeleteDirectory(ctx, folderOf(edition)); err != nil {
			return removed, err
		}
		removed++
	}

	return removed, nil
}

func changedSince(ctx context.Context, disk *storage.Disk, directory string, since time.Time) (bool, error) {
	for file, err := range disk.Files(ctx, directory) {
		if err != nil {
			return false, err
		}
		modified, err := disk.LastModified(ctx, file)
		if err != nil {
			return false, err
		}
		if !modified.Before(since) {
			return true, nil
		}
	}

	return false, nil
}
