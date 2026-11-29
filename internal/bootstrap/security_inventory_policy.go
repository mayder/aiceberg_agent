package app

import "strings"

type securityInventoryPolicy struct {
	local         bool
	managedSecret string
}

func inventoryPolicyFor(platform, secret, schedulerOptIn, packagesOptIn string) securityInventoryPolicy {
	schedulerOptIn, packagesOptIn = strings.TrimSpace(schedulerOptIn), strings.TrimSpace(packagesOptIn)
	if schedulerOptIn == "true" && packagesOptIn == "true" {
		return securityInventoryPolicy{local: true}
	}
	if platform != "windows" || blockedInventoryPreference(schedulerOptIn) || blockedInventoryPreference(packagesOptIn) {
		return securityInventoryPolicy{}
	}
	return securityInventoryPolicy{managedSecret: strings.TrimSpace(secret)}
}

func blockedInventoryPreference(value string) bool {
	return value != "" && value != "true"
}
