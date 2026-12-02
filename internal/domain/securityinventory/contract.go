package securityinventory

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Contract     = "agent.security-inventory.v1"
	MaxPageBytes = 512 * 1024
	MaxPageItems = 500
	MaxPages     = 64
	maxSequence  = 9007199254740991
	captureUTC   = "2006-01-02T15:04:05Z"
)

var (
	ErrInvalidHeader = errors.New("invalid security inventory header")
	ErrInvalidItem   = errors.New("invalid security inventory item")
	ErrInventorySize = errors.New("security inventory exceeds page limits")
	keyPattern       = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$")
	idPattern        = regexp.MustCompile("^[A-Za-z0-9_-]{16,64}$")
	digestPattern    = regexp.MustCompile("^[0-9a-f]{64}$")
)

type Scope struct {
	ClientID int64 `json:"client_id"`
	AgentID  int64 `json:"agent_id"`
	AssetID  int64 `json:"asset_id"`
}

type Surface struct {
	Source       string `json:"source"`
	Instance     string `json:"instance"`
	OS           string `json:"os"`
	Distribution string `json:"distribution,omitempty"`
	OSRelease    string `json:"os_release"`
	Architecture string `json:"architecture"`
}

// Capture is the local observation before generation, revision, and paging.
type Capture struct {
	Surface    Surface
	CapturedAt time.Time
	Coverage   string
	Reason     string
	Items      []Item
}

type Header struct {
	Contract     string  `json:"contract"`
	Kind         string  `json:"kind"`
	Scope        Scope   `json:"scope"`
	Surface      Surface `json:"surface"`
	Generation   int64   `json:"generation"`
	Revision     int64   `json:"revision"`
	BaseRevision int64   `json:"base_revision,omitempty"`
	CollectionID string  `json:"collection_id"`
	CapturedAt   string  `json:"captured_at"`
	Coverage     string  `json:"coverage"`
	Reason       string  `json:"reason,omitempty"`
}

type Item struct {
	InstallationID string `json:"installation_id"`
	Operation      string `json:"operation"`
	Ecosystem      string `json:"ecosystem,omitempty"`
	NativeName     string `json:"native_name,omitempty"`
	Vendor         string `json:"vendor,omitempty"`
	Product        string `json:"product,omitempty"`
	NativeVersion  string `json:"native_version,omitempty"`
	Architecture   string `json:"architecture,omitempty"`
	SAPI           string `json:"sapi,omitempty"`
}

type Page struct {
	Header
	Page            int    `json:"page"`
	PageCount       int    `json:"page_count"`
	PageSHA256      string `json:"page_sha256"`
	InventorySHA256 string `json:"inventory_sha256"`
	Items           []Item `json:"items"`
}

func (h Header) valid(itemCount int) bool {
	captured, err := time.Parse(captureUTC, h.CapturedAt)
	return h.Contract == Contract && validSequence(h.Generation) && validSequence(h.Revision) &&
		validSequence(h.Scope.ClientID) && validSequence(h.Scope.AgentID) && validSequence(h.Scope.AssetID) &&
		idPattern.MatchString(h.CollectionID) && err == nil && captured.Format(captureUTC) == h.CapturedAt &&
		h.Surface.valid() && h.validRevision() && h.validCoverage(itemCount)
}

func (h Header) validRevision() bool {
	switch h.Kind {
	case "baseline":
		return h.BaseRevision == 0
	case "delta":
		return validSequence(h.BaseRevision) && h.BaseRevision == h.Revision-1
	default:
		return false
	}
}

func (h Header) validCoverage(itemCount int) bool {
	if h.Coverage == "complete" {
		return h.Reason == ""
	}
	switch h.Reason {
	case "truncated", "timed_out", "permission_denied", "disabled_by_policy", "unsupported", "collector_error":
		return h.Coverage == "partial" || (h.Coverage == "unavailable" && itemCount == 0)
	default:
		return false
	}
}

func (s Surface) valid() bool {
	return validSource(s.Source) && (s.OS == "linux" || s.OS == "windows") && keyPattern.MatchString(s.Instance) &&
		keyPattern.MatchString(s.Architecture) && validLabel(s.OSRelease) && optionalLabel(s.Distribution)
}

func validSource(source string) bool {
	switch source {
	case "rpm", "dpkg", "windows_registry", "php_runtime", "container_inventory":
		return true
	default:
		return false
	}
}

func (i Item) valid(kind string) bool {
	if !digestPattern.MatchString(i.InstallationID) {
		return false
	}
	if i.Operation == "remove" {
		return kind == "delta" && i == (Item{InstallationID: i.InstallationID, Operation: "remove"})
	}
	validOperation := (kind == "baseline" && i.Operation == "present") ||
		(kind == "delta" && (i.Operation == "install" || i.Operation == "update"))
	return validOperation && i.validInstallation()
}

func (i Item) ValidForBaseline() bool {
	return i.valid("baseline")
}

func (i Item) validInstallation() bool {
	switch i.Ecosystem {
	case "rpm", "dpkg", "windows_registry", "php_runtime", "oci":
	default:
		return false
	}
	switch i.SAPI {
	case "", "cli", "fpm", "apache", "cgi", "embed", "other":
	default:
		return false
	}
	versionKnownOrAbsentInRegistry := validLabel(i.NativeVersion) || (i.Ecosystem == "windows_registry" && i.NativeVersion == "")
	return validLabel(i.NativeName) && versionKnownOrAbsentInRegistry && keyPattern.MatchString(i.Architecture) &&
		optionalLabel(i.Vendor) && optionalLabel(i.Product)
}

func validSequence(value int64) bool {
	return value >= 1 && value <= maxSequence
}

func validLabel(value string) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= 255 &&
		strings.IndexFunc(value, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func optionalLabel(value string) bool {
	return value == "" || validLabel(value)
}
