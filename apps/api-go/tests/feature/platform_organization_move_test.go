package feature_test

import "testing"

func Test_v1_admin_organizations_billing_account_update(t *testing.T) {
	billingGroup(t, "platform-organization-move", true)
}
