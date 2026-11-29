package packageinventory

import "strings"

// parseContainerDPKG projects only installation metadata from the dpkg database.
// Other control fields, including descriptions and maintainer data, are not
// retained. The caller must verify the database was stable during collection.
func parseContainerDPKG(status []byte) (observation, error) {
	if len(status) == 0 || status[len(status)-1] != '\n' {
		return observation{}, errInvalidRow
	}
	var rows strings.Builder
	for stanza := range strings.SplitSeq(string(status), "\n\n") {
		if strings.TrimSpace(stanza) == "" {
			continue
		}
		fields, err := containerDPKGFields(stanza)
		if err != nil {
			return observation{}, err
		}
		rows.WriteString(strings.Join(fields[:], "\t") + "\n")
	}
	if rows.Len() == 0 {
		return observation{}, errInvalidRow
	}
	return parseDPKG(rows.String())
}

func containerDPKGFields(stanza string) ([6]string, error) {
	var row [6]string
	var seen [4]bool
	previousKnown := false
	for line := range strings.SplitSeq(stanza, "\n") {
		if line == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if previousKnown {
				return row, errInvalidRow
			}
			continue
		}
		field, value, ok := strings.Cut(line, ":")
		if !ok {
			return row, errInvalidRow
		}
		index := -1
		switch field {
		case "Package":
			index = 0
		case "Architecture":
			index = 1
		case "Version":
			index = 2
		case "Status":
			index = 3
		}
		previousKnown = index >= 0
		if !previousKnown {
			continue
		}
		if seen[index] || strings.ContainsAny(value, "\t\r\x00") {
			return row, errInvalidRow
		}
		seen[index] = true
		row[index] = strings.TrimSpace(value)
	}
	state := strings.Fields(row[3])
	if len(state) != 3 || (state[1] != "ok" && state[1] != "reinstreq") {
		return row, errInvalidRow
	}
	switch state[0] {
	case "unknown", "install", "hold", "deinstall", "purge":
	default:
		return row, errInvalidRow
	}
	switch state[2] {
	case "not-installed", "config-files", "unpacked", "half-installed", "half-configured", "triggers-awaited", "triggers-pending", "installed":
	default:
		return row, errInvalidRow
	}
	row[3] = state[2]
	if state[1] == "reinstreq" {
		row[3] = "half-configured"
	}
	return row, nil
}
