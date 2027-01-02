package reports

import "testing"

func Test_a_file_has_a_name_every_computer_takes(t *testing.T) {
	content := Content{Title: `Line 1: hot/cold "review"?`}
	content.Period.Label = "November 2026"
	if got := content.fileName(2, false); got != "Line 1 - hot-cold 'review', November 2026, version 2.pdf" {
		t.Error(got)
	}
}
