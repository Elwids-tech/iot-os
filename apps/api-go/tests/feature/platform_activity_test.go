package feature_test

import "testing"

func Test_v1_admin_activity_index(t *testing.T) {
	billingGroup(t, "platform-activity", true)
}
