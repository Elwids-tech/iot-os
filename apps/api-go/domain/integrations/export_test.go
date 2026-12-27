package integrations

import "context"

// SendToSink is sendWebhook to the address itself, as to the local verification sink, for
// this package's outside test.
func SendToSink(ctx context.Context, address string) *int {
	return sendWebhook(ctx, address, target{local: true}, "{}", "1", "secret")
}
