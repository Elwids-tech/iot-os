package branding

import (
	"context"
	"path"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/storage"
)

// ImagesKeep is how long a replaced brand image is kept (PruneBrandAssets::KEEP_HOURS):
// a page that loaded the old one still finds it for a day.
const ImagesKeep = 24 * time.Hour

// PruneImages is BrandImages::prune, for `branding:prune-assets`: it deletes the images
// replaced before `before`, files and row, and the directories no row names whose files
// are all older than that. An upload writes its files just before its row, so anything
// recent is left alone. It returns how many it deleted.
func PruneImages(ctx context.Context, before time.Time) (int, error) {
	disk := storage.Use(imagesDisk)
	deleted := 0
	replaced, err := db.Select[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `select id, uuid::text as uuid from public.brand_assets where replaced_at is not null and replaced_at < ? order by id`, before.UTC())
	if err != nil {
		return 0, err
	}
	for _, asset := range replaced {
		if err := disk.DeleteDirectory(ctx, "branding/"+asset.UUID); err != nil {
			return deleted, err
		}
		if _, err := db.Exec(ctx, `delete from public.brand_assets where id = ?`, asset.ID); err != nil {
			return deleted, err
		}
		deleted++
	}

	if exists, err := disk.DirectoryExists(ctx, "branding"); err != nil || !exists {
		return deleted, err
	}
	for directory, err := range disk.Directories(ctx, "branding") {
		if err != nil {
			return deleted, err
		}
		recent, any := false, false
		for file, err := range disk.Files(ctx, directory) {
			if err != nil {
				return deleted, err
			}
			any = true
			modified, err := disk.LastModified(ctx, file)
			if err != nil {
				return deleted, err
			}
			if modified.Unix() >= before.Unix() {
				recent = true
			}
		}
		if !any || recent {
			continue
		}
		kept, err := db.Select[int](ctx, `select 1 from public.brand_assets where uuid::text = ?`, path.Base(directory))
		if err != nil {
			return deleted, err
		}
		if len(kept) == 0 {
			if err := disk.DeleteDirectory(ctx, directory); err != nil {
				return deleted, err
			}
			deleted++
		}
	}

	return deleted, nil
}
