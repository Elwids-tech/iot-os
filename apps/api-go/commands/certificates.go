package commands

import (
	"context"
	"fmt"
	"time"

	"app/domain/adapters"
)

// CheckCertificates is the PHP application's `adapters:check-certificates`.
func CheckCertificates() *asOfTask {
	return &asOfTask{
		name:        "adapters:check-certificates",
		description: "Mark OPC UA connections whose certificates expire within 30 days and tell their managers once",
		nowUsage:    "Check as of this `time` instead of now",
		run: func(ctx context.Context, now time.Time) ([]string, error) {
			told, err := adapters.CheckCertificates(ctx, now)
			if err != nil {
				return nil, err
			}

			return []string{fmt.Sprintf("Told people about %d expiring connection certificates.", told)}, nil
		},
	}
}
