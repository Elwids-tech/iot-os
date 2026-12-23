package firmware

import (
	"context"
	"slices"
	"strings"

	"app/support/php"
	"app/support/settings"
)

// Offered is a firmware target as the assistants name it.
type Offered struct{ target }

// Role reports whether a device in this role can run the target.
func (o Offered) Role(role string) bool { return slices.Contains(o.roles(), role) }

// View is the target's id, name, kind and roles.
func (o Offered) View() *php.Object {
	view := php.NewObject()
	for _, key := range []string{"id", "name", "kind", "roles"} {
		view.Set(key, o.entry.Values[key])
	}

	return view
}

// Offers are the targets a starter can be built for (TargetRegistry::available).
func Offers(ctx context.Context) ([]Offered, error) {
	available, err := registry{strings.TrimRight(settings.From(ctx).FirmwarePath, "/")}.available()
	if err != nil {
		return nil, err
	}
	offered := make([]Offered, len(available))
	for i, t := range available {
		offered[i] = Offered{t}
	}

	return offered, nil
}
