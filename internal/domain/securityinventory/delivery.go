package securityinventory

import (
	"context"
	"errors"
	"slices"
)

var (
	ErrDeliveryProtocol    = errors.New("invalid security inventory delivery receipt")
	ErrDeliveryUnavailable = errors.New("security inventory delivery unavailable")
	ErrInventoryDisabled   = errors.New("security inventory disabled by the server")
	ErrBaselineRequired    = errors.New("security inventory needs a new baseline")
	ErrCaptureWindow       = errors.New("security inventory capture is outside the server window")
)

type Receipt struct {
	Status       string `json:"status"`
	MissingPages []int  `json:"missing_pages"`
}

type DeliveryCheckpoint interface {
	Pending(context.Context) ([]Page, error)
	Stage(context.Context, Capture, bool) ([]Page, error)
	Resolve(context.Context, Header, string) error
}

type PageSender interface {
	SendPage(context.Context, Page) (Receipt, error)
}

// RunCycle resumes pending delivery before invoking the collector. Refresh asks
// the producer to send a timestamped delta even when presence is unchanged.
func RunCycle(ctx context.Context, store DeliveryCheckpoint, sender PageSender, refresh bool, collect func(context.Context) (Capture, error)) error {
	pages, err := store.Pending(ctx)
	if err != nil {
		return err
	}
	if len(pages) == 0 {
		capture, err := collect(ctx)
		if err != nil {
			return err
		}
		pages, err = store.Stage(ctx, capture, refresh)
		if err != nil || len(pages) == 0 {
			return err
		}
	}
	return deliverPages(ctx, store, sender, pages)
}

// An ambiguous or interrupted response leaves all pages intact for later retry.
func deliverPages(ctx context.Context, store DeliveryCheckpoint, sender PageSender, pages []Page) error {
	sent := make(map[int]bool, len(pages))
	number := 1
	for !sent[number] {
		sent[number] = true
		reply, err := sender.SendPage(ctx, pages[number-1])
		if err != nil {
			return err
		}
		if reply.Status != "page_stored" {
			if len(reply.MissingPages) != 0 {
				return ErrDeliveryProtocol
			}
			return resolveDelivery(ctx, store, pages[0].Header, reply.Status)
		}
		number, err = nextMissing(reply.MissingPages, len(pages), number, sent)
		if err != nil {
			return err
		}
	}
	return ErrDeliveryProtocol
}

func resolveDelivery(ctx context.Context, store DeliveryCheckpoint, header Header, status string) error {
	if err := store.Resolve(ctx, header, status); err != nil {
		return err
	}
	switch status {
	case "baseline_required":
		return ErrBaselineRequired
	case "outside_capture_window":
		return ErrCaptureWindow
	case "superseded", "inventory_revision_conflict", "inventory_page_conflict", "inventory_generation_not_authorized", "inventory_claim_required":
		return ErrReconcile
	default:
		return nil
	}
}

func nextMissing(missing []int, count, received int, sent map[int]bool) (int, error) {
	if len(missing) == 0 || len(missing) >= count {
		return 0, ErrDeliveryProtocol
	}
	ordered := slices.Clone(missing)
	slices.Sort(ordered)
	for index, n := range ordered {
		if n < 1 || n > count || n == received || (index > 0 && n == ordered[index-1]) {
			return 0, ErrDeliveryProtocol
		}
	}
	for _, n := range ordered {
		if !sent[n] {
			return n, nil
		}
	}
	return 0, ErrDeliveryProtocol
}
