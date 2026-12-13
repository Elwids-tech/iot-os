package feature_test

import "testing"

func Test_v1_admin_organizations_store(t *testing.T) {
	billingGroup(t, "platform-organization-store", true)
}
