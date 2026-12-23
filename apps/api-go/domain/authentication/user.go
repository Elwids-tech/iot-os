// Package authentication signs people in and out and answers who is signed in
// (spec 041, research R12). The PHP application owns every table it reads; the session
// itself is this application's own, so a switch of build signs everyone out.
package authentication

import (
	"context"
	"errors"
	"strconv"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/stateful"
)

// User is a row of `users`, as far as signing in reads it.
type User struct {
	ID                   int64
	Name                 string
	Email                string
	EmailVerifiedAt      *time.Time
	Password             string
	IsSuperAdmin         bool
	TwoFactorSecret      *string
	TwoFactorConfirmedAt *time.Time
	// RememberToken is always empty: this application never issues the framework's
	// remember cookie, and an empty token matches none.
	RememberToken string
}

const userColumns = `id, name, email, email_verified_at, password, is_super_admin,
	two_factor_secret, two_factor_confirmed_at, '' as remember_token`

// Users finds people for the session's sign-in. It writes nothing: the PHP
// application's remember token is not this application's to rotate, and a password is
// changed by an operation that says so.
type Users struct{}

func (Users) Find(ctx context.Context, id string) (*User, error) {
	key, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil, nil
	}

	return one(ctx, `select `+userColumns+` from public.users where id = ?`, key)
}

// FindForLogin matches the address as it is stored: the PHP application lower-cases
// an address when it is saved and compares it as typed when it is used.
func (Users) FindForLogin(ctx context.Context, login string) (*User, error) {
	return one(ctx, `select `+userColumns+` from public.users where email = ?`, login)
}

// FindByEmail finds the person a framework password reset is for, by the same match
// as sign-in.
func (u Users) FindByEmail(ctx context.Context, email string) (*User, error) {
	return u.FindForLogin(ctx, email)
}

// UpdatePassword is for the framework's own password reset, which nothing here uses: a
// person's password changes in their account settings and by the reset link's operation.
func (Users) UpdatePassword(context.Context, *User, string) error {
	return errors.New("authentication: passwords do not change through the framework")
}

func (Users) UpdateRememberToken(context.Context, *User, string) error { return nil }

func one(ctx context.Context, query string, args ...any) (*User, error) {
	found, err := db.Select[User](ctx, query, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// Current is the signed-in person, or nil. Only a request from one of the
// application's own pages has a session to be signed in to.
func Current(r *web.Request) *User {
	if !stateful.Is(r.Context()) {
		return nil
	}

	return auth.User[User](r.Context())
}

// SignedIn reports whether someone is signed in, for the middleware that keeps their
// responses out of the browser's cache.
func SignedIn(r *web.Request) bool { return Current(r) != nil }

// AuthIdentifier, AuthPassword and AuthRememberToken make User the framework's
// auth.Authenticatable. The identifier is the text of the id the framework wrote
// before, so sessions it signed keep matching their people.
func (u User) AuthIdentifier() string { return strconv.FormatInt(u.ID, 10) }

func (u User) AuthPassword() string { return u.Password }

func (u User) AuthRememberToken() string { return u.RememberToken }
