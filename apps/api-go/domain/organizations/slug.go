package organizations

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/str"
)

// FreeSlug is OwnerOrganizations::freeSlug: the name's slug, or the first free `-2`,
// `-3`... after it. Trashed organizations count, because the unique index does.
func FreeSlug(ctx context.Context, name string) (string, error) {
	base := laravelSlug(name)
	if base == "" {
		base = "organization"
	}
	for suffix := 1; ; suffix++ {
		slug := base
		if suffix > 1 {
			slug = base + "-" + strconv.Itoa(suffix)
		}
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.organizations where slug = ?)`, slug)
		if err != nil || !taken {
			return slug, err
		}
	}
}

var (
	slugUnderscores = regexp.MustCompile(`_+`)
	slugOther       = regexp.MustCompile(`[^-\pL\pN\s]+`)
	slugSeparators  = regexp.MustCompile(`[-\s]+`)
)

// laravelSlug is Str::slug with its defaults: ASCII, `_` and `@` spelled out, then
// lowercase words joined by `-`.
func laravelSlug(title string) string {
	title = str.ASCII(title)
	title = slugUnderscores.ReplaceAllString(title, "-")
	title = strings.ReplaceAll(title, "@", "-at-")
	title = slugOther.ReplaceAllString(strings.ToLower(title), "")
	title = slugSeparators.ReplaceAllString(title, "-")

	return strings.Trim(title, "-")
}
