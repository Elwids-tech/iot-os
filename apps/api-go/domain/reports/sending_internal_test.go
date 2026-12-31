package reports

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
)

func Test_an_email_may_have_gone_out_only_after_the_connection_opened(t *testing.T) {
	for _, one := range []struct {
		name string
		err  error
		want bool
	}{
		{"no answer in time", fmt.Errorf("send: %w", context.DeadlineExceeded), true},
		{"a read that timed out", &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, true},
		{"no connection in time", fmt.Errorf("send: %w", &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}), false},
		{"refused", errors.New("550 no such mailbox"), false},
	} {
		if got := maybeSent(one.err); got != one.want {
			t.Errorf("%s: %v", one.name, got)
		}
	}
}

func Test_a_file_has_a_name_every_computer_takes(t *testing.T) {
	content := Content{Title: `Line 1: hot/cold "review"?`}
	content.Period.Label = "November 2026"
	if got := content.fileName(2, false); got != "Line 1 - hot-cold 'review', November 2026, version 2.pdf" {
		t.Error(got)
	}
}
