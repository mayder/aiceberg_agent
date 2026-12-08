package agentless

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/domain/entities"
	bolt "go.etcd.io/bbolt"
)

func TestFencedDelegationRetainsExactResultOutsideTheOutbox(t *testing.T) {
	store, err := NewBoltStore(filepath.Join(t.TempDir(), "assignment.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	observation := entities.AgentlessObservation{ID: "fixture-1", DedupeKey: "fixture-key", Status: "ok"}
	if err := store.Push(observation); err != nil {
		t.Fatal(err)
	}
	var before []byte
	if err := store.db.View(func(tx *bolt.Tx) error {
		before = bytes.Clone(tx.Bucket(store.bucket).Get([]byte(observation.ID)))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RetainFencedDelegatedSNMP(observation.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := store.Len(); n != 0 {
		t.Fatal("fenced result remained scheduled")
	}
	if err := store.db.View(func(tx *bolt.Tx) error {
		got := tx.Bucket([]byte("relay_assignment_fenced_v1")).Get([]byte(observation.ID))
		if !bytes.Equal(before, got) || len(got) == 0 {
			t.Fatal("original result was lost or modified")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestFencedDelegationPreservesOriginalWhenSameIDIsRequeued(t *testing.T) {
	store, err := NewBoltStore(filepath.Join(t.TempDir(), "assignment.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	original := entities.AgentlessObservation{ID: "fixture-replayed", DedupeKey: "fixture-key", Status: "ok"}
	for range 2 {
		if err := store.Push(original); err != nil {
			t.Fatal(err)
		}
		if err := store.RetainFencedDelegatedSNMP(original.ID); err != nil {
			t.Fatal(err)
		}
	}
	retained, err := store.RelayAssignmentUsage()
	if err != nil || retained.FencedItems != 1 || retained.PendingItems != 0 {
		t.Fatalf("identical replay changed retention: %+v, %v", retained, err)
	}
	conflict := original
	conflict.Status = "fail"
	if err := store.Push(conflict); err != nil {
		t.Fatal(err)
	}
	if err := store.RetainFencedDelegatedSNMP(original.ID); !errors.Is(err, entities.ErrRelayAssignmentRetentionConflict) {
		t.Fatalf("conflicting pending result was not rejected: %v", err)
	}
	usage, err := store.RelayAssignmentUsage()
	if err != nil || usage.PendingItems != 1 || usage.FencedItems != 1 || usage.FencedBytes != retained.FencedBytes {
		t.Fatalf("retention conflict did not preserve both records: %+v, %v", usage, err)
	}
}

func TestFencedDelegationAtRetentionLimitPreservesPendingResult(t *testing.T) {
	store, err := NewBoltStore(filepath.Join(t.TempDir(), "assignment.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := "pending-result"
	if err := store.Push(entities.AgentlessObservation{ID: id, DedupeKey: "fixture-key", Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	var original []byte
	if err := store.db.Update(func(tx *bolt.Tx) error {
		original = bytes.Clone(tx.Bucket(store.bucket).Get([]byte(id)))
		history, err := tx.CreateBucket([]byte("relay_assignment_fenced_v1"))
		if err != nil {
			return err
		}
		return history.Put([]byte("retained-fixture"), make([]byte, maxFencedAssignmentBytes))
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RetainFencedDelegatedSNMP(id); !errors.Is(err, entities.ErrRelayAssignmentRetentionFull) {
		t.Fatalf("expected retention limit, got %v", err)
	}
	if n, size := store.Len(); n != 1 || size != int64(len(original)) {
		t.Fatalf("pending result accounting changed: count=%d bytes=%d", n, size)
	}
	if err := store.db.View(func(tx *bolt.Tx) error {
		got := tx.Bucket(store.bucket).Get([]byte(id))
		if len(got) == 0 || !bytes.Equal(got, original) {
			t.Fatal("pending result bytes were lost or modified")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDelegatedReservationRemovesAdjacentExpiredEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assignment.db")
	store, err := NewBoltStore(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const now = int64(1800000000000)
	bucketName := []byte("relay_assignment_reservations_v1")
	if err := store.db.Update(func(tx *bolt.Tx) error {
		bucket, err := tx.CreateBucket(bucketName)
		if err != nil {
			return err
		}
		for _, suffix := range []byte{1, 2, 3, 4, 5} {
			key := make([]byte, 32)
			key[31] = suffix
			expires := now - 1
			if suffix == 5 {
				expires = now + 1000
			}
			if err := bucket.Put(key, binary.BigEndian.AppendUint64(nil, uint64(expires))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	if reserved, err := store.ReserveDelegatedSNMP(digest, now+1000, now); err != nil || !reserved {
		t.Fatalf("new reservation failed: %t, %v", reserved, err)
	}
	if err := store.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketName).ForEach(func(key, raw []byte) error {
			if binary.BigEndian.Uint64(raw) <= uint64(now) {
				t.Fatalf("expired reservation remained after cleanup: %d", key[31])
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	previous := make([]byte, 32)
	previous[31] = 5
	for _, id := range []string{digest, hex.EncodeToString(previous)} {
		if reserved, err := store.ReserveDelegatedSNMP(id, now+1000, now); err != nil || reserved {
			t.Fatalf("unexpired reservation admitted again: %t, %v", reserved, err)
		}
	}
}
