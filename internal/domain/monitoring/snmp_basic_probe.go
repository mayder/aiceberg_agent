package monitoring

import "regexp"

const SNMPTemperatureProbeOID = "1.3.6.1.3.2019.5.1.2"

var snmpTemperatureText = regexp.MustCompile(`^-?[0-9]{1,3}(\.[0-9]{1,3})?$`)

func ValidSNMPTemperatureText(value string) bool {
	return snmpTemperatureText.MatchString(value)
}

func AllowsSNMPBasicProbe(oid, version string) bool {
	switch oid {
	case "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.2.0", "1.3.6.1.2.1.1.3.0":
		return version == "v1" || version == "v2c"
	case SNMPTemperatureProbeOID:
		return version == "v1"
	default:
		return false
	}
}
