package figures_test

import (
	"fmt"
	"testing"
	"time"

	"app/support/figures"
)

func TestFiguresOfAText(t *testing.T) {
	for text, want := range map[string]string{
		"The rooms used 4,500 kWh, 3% less":   "[4,500 kWh 3%]",
		"In 2026 there were 12 rooms":         "[]",
		"Hall 3 ran for 2 h 30 min on Monday": "[2 h 30 min]",
		"Nothing to say":                      "[]",
	} {
		found := []string{}
		for _, one := range figures.In(text, figures.CommonUnits, true) {
			found = append(found, one.Text)
		}
		if got := fmt.Sprint(found); got != want {
			t.Errorf("%q has %s, not %s", text, got, want)
		}
	}
}

// A figure is held when it is a known number as it is written, rounded to the places it is written with.
func TestKnownFigures(t *testing.T) {
	known := &figures.Known{Numbers: []float64{4512.4, 0.031}, Seconds: []float64{9000}, Now: time.Now()}
	known.Unit("kWh")
	for text, want := range map[string]bool{"4,512.4 kWh": true, "4,512 kWh": true, "4,500 kWh": true, "4,600 kWh": false, "2 h 30 min": true, "4 h": false} {
		found := figures.In(text, known.Units, true)
		if len(found) != 1 {
			t.Errorf("%q has %d figures", text, len(found))

			continue
		}
		if got := known.Holds(found[0]); got != want {
			t.Errorf("%q held: %v", text, got)
		}
	}
}
