package packageinventory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
)

var (
	errInvalidRow    = errors.New("invalid native package inventory row")
	errTooManyRows   = errors.New("too many native package inventory rows")
	packageName      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+_.-]*$`)
	dpkgSourceName   = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,246}$`)
	dpkgVersion      = regexp.MustCompile(`^[0-9][A-Za-z0-9.+:~-]*$`)
	rpmEpoch         = regexp.MustCompile(`^[0-9]+$`)
	rpmVersionPart   = regexp.MustCompile(`^[A-Za-z0-9._+~^]+$`)
	phpPackageSAPI   = regexp.MustCompile(`^(?:php[0-9]+-)?php(?:[0-9]+(?:\.[0-9]+)?)?-(cli|fpm|cgi)$`)
	phpApachePackage = regexp.MustCompile(`^libapache2-mod-php(?:[0-9]+(?:\.[0-9]+)?)?$`)
)

type observation struct {
	items   []securityinventory.Item
	partial bool
}

func parseDPKG(output string) (observation, error) {
	return parseRows(output, func(fields []string) (securityinventory.Item, bool, error) {
		if len(fields) != 6 || !packageName.MatchString(fields[0]) {
			return securityinventory.Item{}, false, errInvalidRow
		}
		switch fields[3] {
		case "not-installed", "config-files":
			return securityinventory.Item{}, false, nil
		case "unpacked", "half-installed", "half-configured", "triggers-awaited", "triggers-pending":
			return securityinventory.Item{}, true, nil
		case "installed":
			if !dpkgVersion.MatchString(fields[2]) {
				return securityinventory.Item{}, false, errInvalidRow
			}
			item := installedItem("dpkg", fields[0], fields[1], fields[2], "", "")
			// A source-package advisory can only compare this native version
			// when dpkg reports that the source and binary versions are identical.
			if dpkgSourceName.MatchString(fields[4]) && fields[5] == item.NativeVersion {
				item.Product = "deb-src:" + fields[4]
			}
			return item, false, nil
		default:
			return securityinventory.Item{}, false, errInvalidRow
		}
	})
}

func parseRPM(output string) (observation, error) {
	return parseRows(output, func(fields []string) (securityinventory.Item, bool, error) {
		if len(fields) != 6 || !packageName.MatchString(fields[0]) {
			return securityinventory.Item{}, false, errInvalidRow
		}
		name, arch := fields[0], fields[4]
		if name == "gpg-pubkey" {
			return securityinventory.Item{}, false, nil
		}
		epoch, version, release, vendor := fields[1], fields[2], fields[3], fields[5]
		if !rpmEpoch.MatchString(epoch) || !rpmVersionPart.MatchString(version) || !rpmVersionPart.MatchString(release) {
			return securityinventory.Item{}, false, errInvalidRow
		}
		evr := epoch + ":" + version + "-" + release
		if vendor == "(none)" {
			vendor = ""
		}
		slot := ""
		switch name {
		case "kernel", "kernel-core", "kernel-modules", "kernel-modules-core", "kernel-modules-extra", "kernel-devel",
			"kernel-debug", "kernel-debug-core", "kernel-debug-modules", "kernel-debug-modules-core", "kernel-debug-modules-extra", "kernel-debug-devel",
			// Oracle Linux keeps these UEK kernels and modules installed in parallel.
			"kernel-uek", "kernel-uek-core", "kernel-uek-modules", "kernel-uek-modules-core",
			"kernel-uek-modules-desktop", "kernel-uek-modules-extra-netfilter", "kernel-uek-modules-usb", "kernel-uek-modules-wireless":
			slot = evr
		}
		return installedItem("rpm", name, arch, evr, vendor, slot), false, nil
	})
}

func parseRows(output string, parse func([]string) (securityinventory.Item, bool, error)) (observation, error) {
	records := make(map[string]securityinventory.Item)
	ambiguous := make(map[string]bool)
	partial := false
	count := 0
	if output != "" && !strings.HasSuffix(output, "\n") {
		return observation{}, errInvalidRow
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(output, "\n"), "\n") {
		if output == "" {
			break
		}
		count++
		if count > securityinventory.MaxPageItems*securityinventory.MaxPages {
			return observation{}, errTooManyRows
		}
		item, incomplete, err := parse(strings.Split(line, "\t"))
		if err != nil {
			return observation{}, err
		}
		partial = partial || incomplete
		if item.InstallationID == "" {
			continue
		}
		if !item.ValidForBaseline() {
			return observation{}, errInvalidRow
		}
		id := item.InstallationID
		if _, exists := records[id]; exists || ambiguous[id] {
			ambiguous[id] = true
			partial = true
			delete(records, id)
			continue
		}
		records[id] = item
	}
	items := make([]securityinventory.Item, 0, len(records))
	for _, item := range records {
		items = append(items, item)
	}
	return observation{items: items, partial: partial}, nil
}

func installedItem(source, name, arch, version, vendor, slot string) securityinventory.Item {
	key := sha256.Sum256([]byte(strings.Join([]string{source, name, arch, slot}, "\x00")))
	return securityinventory.Item{
		InstallationID: hex.EncodeToString(key[:]), Operation: "present", Ecosystem: source,
		NativeName: name, NativeVersion: version, Architecture: arch, Vendor: vendor, SAPI: installedSAPI(name),
	}
}

func installedSAPI(name string) string {
	if match := phpPackageSAPI.FindStringSubmatch(name); len(match) == 2 {
		return match[1]
	}
	if phpApachePackage.MatchString(name) {
		return "apache"
	}
	return ""
}
