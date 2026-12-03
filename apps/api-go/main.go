package main

import (
	"context"
	"errors"
	"os"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/web"

	"app/bootstrap"
	"app/support/build"
)

// main is laravel.Run with one step added: a command that serves requests or does
// background work first checks that the database is this application's (spec 041).
func main() {
	app, err := laravel.New(bootstrap.Options())
	if err == nil {
		err = build.Starting(app.Context(context.Background()), build.Command(os.Args[1:]))
		if err == nil {
			err = app.Run(context.Background())
		}
		_ = app.Close()
	}
	if err == nil {
		return
	}

	code := 1
	if exit, ok := errors.AsType[*console.ExitError](err); ok {
		code, err = exit.Code, exit.Err
	}
	if err != nil {
		console.New(nil, os.Stdout, os.Stderr).Error(err.Error())
	}
	if panicked, ok := errors.AsType[*web.PanicError](err); ok {
		_, _ = os.Stderr.Write(panicked.Stack)
	}
	os.Exit(code)
}
