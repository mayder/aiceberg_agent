package app

import "testing"

func TestManagedInventoryPolicyPreservesLocalSettings(t *testing.T) {
	const key = "fixture-secret"
	if got := inventoryPolicyFor("windows", key, "", ""); got != (securityInventoryPolicy{managedSecret: key}) {
		t.Fatal("Windows should be able to discover a signed binding")
	}
	if got := inventoryPolicyFor("windows", key, "true", "true"); !got.local || got.managedSecret != "" {
		t.Fatal("manual opt-in behavior changed")
	}
	for _, values := range [][4]string{
		{"linux", key, "", ""}, {"windows", "", "", ""}, {"windows", key, "false", ""},
		{"windows", key, "", "false"}, {"windows", key, "true", "invalid"},
	} {
		if got := inventoryPolicyFor(values[0], values[1], values[2], values[3]); got != (securityInventoryPolicy{}) {
			t.Fatal("managed inventory ignored a platform restriction, local opt-out, or missing key")
		}
	}
}
