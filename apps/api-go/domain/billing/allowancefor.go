package billing

import "context"

// AllowanceOf is Allowances::value for another domain: the account's override, else
// its open plan's allowance, else the deployment's default. Nil is no limit.
func AllowanceOf(ctx context.Context, account int64, kind string) (*int64, error) {
	return accountAllowance(ctx, account, kind)
}
