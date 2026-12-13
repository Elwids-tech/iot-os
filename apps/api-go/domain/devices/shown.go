package devices

import (
	"context"

	"go.laravel.com/db"

	"app/domain/access"
)

// Shown are devices as a list shows them (DeviceView::device), by id, for another
// domain's answer that names them: an adapter's sources name their devices.
func Shown(ctx context.Context, in *access.Context, ids []int64) (map[int64]Device, error) {
	shown := map[int64]Device{}
	if len(ids) == 0 {
		return shown, nil
	}
	found, err := db.Select[row](ctx, `select `+columns+` from public.devices d where d.id in (?) order by d.id`, many(ids))
	if err != nil {
		return nil, err
	}
	views, err := views(ctx, in, found)
	if err != nil {
		return nil, err
	}
	for i, device := range found {
		shown[device.ID] = views[i]
	}

	return shown, nil
}
