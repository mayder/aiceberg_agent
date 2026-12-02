package securityinventory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// BuildPages validates the producer's capture and builds bounded pages without
// mutating the supplied inventory. Exceeding the limit never silently truncates.
func BuildPages(header Header, items []Item) ([]Page, error) {
	if len(items) > MaxPageItems*MaxPages {
		return nil, ErrInventorySize
	}
	if header.Contract != "" && header.Contract != Contract {
		return nil, ErrInvalidHeader
	}
	header.Contract = Contract
	if !header.valid(len(items)) {
		return nil, ErrInvalidHeader
	}
	ordered := slices.Clone(items)
	slices.SortFunc(ordered, func(left, right Item) int {
		return strings.Compare(left.InstallationID, right.InstallationID)
	})
	groups, err := paginate(header, ordered)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, len(groups))
	manifest := sha256.New()
	for index, group := range groups {
		digest := digestItems(group)
		pages[index] = Page{Header: header, Page: index + 1, PageCount: len(groups), PageSHA256: digest, Items: group}
		_, _ = manifest.Write([]byte(digest))
	}
	inventoryDigest := hex.EncodeToString(manifest.Sum(nil))
	for index := range pages {
		pages[index].InventorySHA256 = inventoryDigest
	}
	return pages, nil
}

func paginate(header Header, items []Item) ([][]Item, error) {
	empty := []Item{}
	placeholder := strings.Repeat("0", sha256.Size*2)
	maxHeader, err := json.Marshal(Page{Header: header, Page: MaxPages, PageCount: MaxPages,
		PageSHA256: placeholder, InventorySHA256: placeholder, Items: empty})
	if err != nil {
		return nil, err
	}
	overhead := len(maxHeader)
	groups := make([][]Item, 0, 1)
	start, bytesUsed := 0, overhead
	windowsRegistry := header.Surface.Source == "windows_registry" && header.Surface.Instance == "host" && header.Surface.OS == "windows"
	for index, item := range items {
		missingRequiredVersion := item.Operation != "remove" && item.NativeVersion == "" && !windowsRegistry
		if !item.valid(header.Kind) || missingRequiredVersion || (index > 0 && items[index-1].InstallationID == item.InstallationID) {
			return nil, ErrInvalidItem
		}
		encoded, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		if index-start == MaxPageItems || (index > start && bytesUsed+1+len(encoded) > MaxPageBytes) {
			groups = append(groups, items[start:index])
			start, bytesUsed = index, overhead
		}
		if index > start {
			bytesUsed++
		}
		bytesUsed += len(encoded)
		if len(groups) >= MaxPages || bytesUsed > MaxPageBytes {
			return nil, ErrInventorySize
		}
	}
	if len(items) == 0 {
		return [][]Item{empty}, nil
	}
	return append(groups, items[start:]), nil
}

func digestItems(items []Item) string {
	hash := sha256.New()
	var buffer bytes.Buffer
	for _, item := range items {
		buffer.Reset()
		for _, value := range []string{
			item.InstallationID, item.Operation, item.Ecosystem, item.NativeName, item.Vendor,
			item.Product, item.NativeVersion, item.Architecture, item.SAPI,
		} {
			buffer.WriteString(strconv.Itoa(len(value)))
			buffer.WriteByte(':')
			buffer.WriteString(value)
		}
		_, _ = hash.Write(buffer.Bytes())
	}
	return hex.EncodeToString(hash.Sum(nil))
}
