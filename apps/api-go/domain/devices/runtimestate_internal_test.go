package devices

import "testing"

func TestAPageEndsAtItsDevicesOrItsSize(t *testing.T) {
	rows := func(count int, carried int64) []stateDevice {
		rows := make([]stateDevice, count)
		for i := range rows {
			rows[i].Carried = carried
		}

		return rows
	}
	for name, one := range map[string]struct {
		rows []stateDevice
		want int
	}{
		"none":                          {nil, 0},
		"a full page, nothing after it": {rows(statePageDevices, 0), statePageDevices},
		"one more than a page":          {rows(statePageDevices+1, 0), statePageDevices},
		"exactly the size":              {rows(4, statePageBytes/4), 4},
		"over the size":                 {rows(5, statePageBytes/4), 4},
		"one larger than a page":        {rows(2, statePageBytes+1), 1},
	} {
		if got := statePageOf(one.rows); got != one.want {
			t.Errorf("%s: a page of %d, want %d", name, got, one.want)
		}
	}
}
