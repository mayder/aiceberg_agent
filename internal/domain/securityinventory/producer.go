package securityinventory

import (
	"errors"
	"slices"
	"strings"
	"time"
)

var (
	ErrProducerState = errors.New("invalid security inventory producer state")
	ErrStaleReceipt  = errors.New("security inventory receipt is for another collection")
	ErrReconcile     = errors.New("security inventory generation requires reconciliation")
	ErrCaptureTime   = errors.New("security inventory capture precedes the accepted observation")
)

// Binding is the scope and generation provisioned by the inventory control plane.
type Binding struct {
	Scope      Scope  `json:"scope"`
	Source     string `json:"source"`
	Instance   string `json:"instance"`
	Generation int64  `json:"generation"`
}

type AcceptedView struct {
	Surface    Surface
	CapturedAt time.Time
	Revision   int64
	Items      []Item
}

// ProducerState is the single durable checkpoint for one binding. Pending pages
// are retained as a unit until the server confirms the collection.
type ProducerState struct {
	Binding                    Binding
	LastIssued                 int64
	LastObserved               time.Time
	ConsecutiveCaptureTimeouts uint8 `json:",omitempty"`
	Accepted                   *AcceptedView
	Pending                    []Page
	Reconcile                  bool
}

func (b Binding) Valid() bool {
	return validSequence(b.Scope.ClientID) && validSequence(b.Scope.AgentID) && validSequence(b.Scope.AssetID) &&
		validSequence(b.Generation) && validSource(b.Source) && keyPattern.MatchString(b.Instance)
}

func (s *ProducerState) Stage(capture Capture, collectionID string, refresh bool) (bool, error) {
	if s.Reconcile {
		return false, ErrReconcile
	}
	if len(s.Pending) != 0 {
		return false, nil
	}
	surface := capture.Surface
	if !s.Binding.Valid() || surface.Source != s.Binding.Source || surface.Instance != s.Binding.Instance ||
		s.LastIssued < 0 || s.LastIssued >= maxSequence || capture.CapturedAt.IsZero() {
		return false, ErrProducerState
	}
	capturedAt := capture.CapturedAt.UTC().Truncate(time.Second)
	if s.Accepted != nil && capturedAt.Before(s.Accepted.CapturedAt) {
		return false, ErrCaptureTime
	}
	header := Header{Kind: "baseline", Scope: s.Binding.Scope, Surface: surface, Generation: s.Binding.Generation,
		Revision: s.LastIssued + 1, CollectionID: collectionID, CapturedAt: capturedAt.Format(captureUTC),
		Coverage: capture.Coverage, Reason: capture.Reason, Contract: Contract}
	if !header.valid(len(capture.Items)) {
		return false, ErrInvalidHeader
	}
	items := capture.Items
	if len(items) <= MaxPageItems*MaxPages && capture.Coverage == "complete" && s.Accepted != nil && s.Accepted.Surface == surface &&
		s.Accepted.Revision == s.LastIssued {
		delta, err := inventoryDelta(s.Accepted.Items, items)
		if err != nil {
			return false, err
		}
		if len(delta) == 0 && !refresh {
			s.recordObservation(capturedAt, "")
			return false, nil
		}
		if len(delta) <= MaxPageItems*MaxPages {
			header.Kind, header.BaseRevision, items = "delta", s.Accepted.Revision, delta
		}
	}
	pages, err := capturePages(header, items, capture.Items)
	if err != nil {
		return false, err
	}
	s.LastIssued, s.Pending = header.Revision, pages
	s.recordObservation(capturedAt, pages[0].Reason)
	return true, nil
}

func (s *ProducerState) recordObservation(at time.Time, reason string) {
	s.LastObserved = at
	if reason != "timed_out" {
		s.ConsecutiveCaptureTimeouts = 0
		return
	}
	// Only distinguish the first timeout from subsequent timeouts in an outage.
	if s.ConsecutiveCaptureTimeouts < 2 {
		s.ConsecutiveCaptureTimeouts++
	}
}

func capturePages(header Header, items, baseline []Item) ([]Page, error) {
	pages, err := BuildPages(header, items)
	if errors.Is(err, ErrInventorySize) && header.Kind == "delta" {
		header.Kind, header.BaseRevision = "baseline", 0
		pages, err = BuildPages(header, baseline)
	}
	if errors.Is(err, ErrInventorySize) {
		header.Coverage, header.Reason = "unavailable", "truncated"
		pages, err = BuildPages(header, nil)
	}
	return pages, err
}

func (s ProducerState) Valid() bool {
	if !s.Binding.Valid() || s.LastIssued < 0 || s.LastIssued > maxSequence || len(s.Pending) > MaxPages {
		return false
	}
	if s.Accepted != nil {
		accepted := s.Accepted
		if !accepted.Surface.valid() || accepted.Surface.Source != s.Binding.Source || accepted.Surface.Instance != s.Binding.Instance ||
			accepted.CapturedAt.IsZero() || !validSequence(accepted.Revision) || accepted.Revision > s.LastIssued ||
			len(accepted.Items) > MaxPageItems*MaxPages {
			return false
		}
	}
	if len(s.Pending) == 0 {
		return !s.Reconcile
	}
	first := s.Pending[0]
	if first.Contract != Contract || first.Scope != s.Binding.Scope || first.Surface.Source != s.Binding.Source ||
		first.Surface.Instance != s.Binding.Instance || first.Generation != s.Binding.Generation ||
		first.Revision != s.LastIssued || first.Revision < 1 ||
		(s.Accepted != nil && first.Revision <= s.Accepted.Revision) {
		return false
	}
	for index, page := range s.Pending {
		if page.Header != first.Header || page.Page != index+1 || page.PageCount != len(s.Pending) ||
			page.InventorySHA256 != first.InventorySHA256 || len(page.Items) > MaxPageItems {
			return false
		}
	}
	return true
}

// Resolve clears only the receipt's collection. A higher remote revision or a
// conflicting receipt cannot safely be repaired by guessing a local revision.
func (s *ProducerState) Resolve(receipt Header, status string) error {
	if len(s.Pending) == 0 || s.Pending[0].Header != receipt {
		return ErrStaleReceipt
	}
	switch status {
	case "apply", "duplicate", "coverage_only":
		if (status == "apply" && receipt.Coverage != "complete") ||
			(status == "coverage_only" && receipt.Coverage == "complete") {
			return ErrProducerState
		}
		if receipt.Coverage == "complete" {
			view, err := s.confirmedView(receipt)
			if err != nil {
				return err
			}
			s.Accepted = view
		}
	case "baseline_required", "outside_capture_window":
		s.recordObservation(time.Time{}, "")
	case "superseded", "inventory_revision_conflict", "inventory_page_conflict", "inventory_generation_not_authorized", "inventory_claim_required":
		s.Reconcile = true
		return nil
	default:
		return ErrProducerState
	}
	s.Pending = nil
	return nil
}

func (s *ProducerState) confirmedView(header Header) (*AcceptedView, error) {
	capturedAt, err := time.Parse(captureUTC, header.CapturedAt)
	if err != nil {
		return nil, ErrProducerState
	}
	items := make(map[string]Item)
	if header.Kind == "delta" {
		if s.Accepted == nil || s.Accepted.Revision != header.BaseRevision || s.Accepted.Surface != header.Surface {
			return nil, ErrProducerState
		}
		items = indexItems(s.Accepted.Items)
	}
	for _, page := range s.Pending {
		for _, item := range page.Items {
			if item.Operation == "remove" {
				delete(items, item.InstallationID)
				continue
			}
			item.Operation = "present"
			items[item.InstallationID] = item
		}
	}
	current := make([]Item, 0, len(items))
	for _, item := range items {
		current = append(current, item)
	}
	slices.SortFunc(current, func(a, b Item) int { return strings.Compare(a.InstallationID, b.InstallationID) })
	return &AcceptedView{Surface: header.Surface, CapturedAt: capturedAt, Revision: header.Revision, Items: current}, nil
}

func inventoryDelta(previous, current []Item) ([]Item, error) {
	if len(current) > MaxPageItems*MaxPages {
		return nil, ErrInventorySize
	}
	old := indexItems(previous)
	seen := make(map[string]bool, len(current))
	var changes []Item
	for _, item := range current {
		id := item.InstallationID
		if seen[id] || !item.ValidForBaseline() {
			return nil, ErrInvalidItem
		}
		seen[id] = true
		existing, exists := old[id]
		switch {
		case !exists:
			item.Operation = "install"
		case existing != item:
			item.Operation = "update"
		default:
			continue
		}
		changes = append(changes, item)
	}
	for id := range old {
		if !seen[id] {
			changes = append(changes, Item{InstallationID: id, Operation: "remove"})
		}
	}
	return changes, nil
}

func indexItems(items []Item) map[string]Item {
	index := make(map[string]Item, len(items))
	for _, item := range items {
		index[item.InstallationID] = item
	}
	return index
}
