package feature_test

import (
	"context"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
)

// interruption acts once, right after the next query holding `after`. Each test runs on
// one connection, so this is how one stands for another request or a failure that
// arrives between two steps of the code under test.
type interruption struct {
	after string
	do    func(context.Context)
}

// Install is a laraveltest.Option: the interruption listens to the application's queries.
func (i *interruption) Install(_ testing.TB, options *laravel.Options) {
	options.QueryListener = func(ctx context.Context, query db.ExecutedQuery) {
		if i.do != nil && strings.Contains(query.SQL, i.after) {
			do := i.do
			i.do = nil
			do(ctx)
		}
	}
}

// next arms the interruption.
func (i *interruption) next(after string, do func()) {
	i.within(after, func(context.Context) { do() })
}

// within arms it for a query inside a transaction: what it does runs in that one, with
// the context it is given.
func (i *interruption) within(after string, do func(context.Context)) { i.after, i.do = after, do }
