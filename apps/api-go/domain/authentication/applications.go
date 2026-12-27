package authentication

import (
	"slices"

	"go.laravel.com/web"

	"app/domain/signin/ending"
)

// signInsKey is where a session lists the sign-ins to other applications this browser
// made (spec 052), which end when it signs out.
const signInsKey = "signIns"

// SignInsOf are the ids of the sign-ins to other applications this browser made.
func SignInsOf(r *web.Request) []string {
	held, _ := r.Session().Value[[]string](signInsKey)

	return held
}

// HoldSignIn notes a sign-in to another application this browser made.
func HoldSignIn(r *web.Request, sid string) {
	if held := SignInsOf(r); !slices.Contains(held, sid) {
		r.Session().Put(signInsKey, append(held, sid))
	}
}

// endSignIns ends what this browser signed in to with the account here.
func endSignIns(r *web.Request) error {
	defer r.Session().Forget(signInsKey)

	return ending.Browser(r, SignInsOf(r), 0)
}
