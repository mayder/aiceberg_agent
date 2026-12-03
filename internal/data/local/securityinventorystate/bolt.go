package securityinventorystate

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/securityinventory"
	bolt "go.etcd.io/bbolt"
)

// One accepted inventory and one in-flight collection, plus framing overhead.
const maxStateBytes = 2*securityinventory.MaxPages*securityinventory.MaxPageBytes + 1024*1024

var (
	bucket     = []byte("security_inventory_producer_v1")
	slot       = []byte("surface")
	claimSlot  = []byte("claim")
	errNoWrite = errors.New("security inventory checkpoint unchanged")
)

type Store struct {
	db      *bolt.DB
	binding securityinventory.Binding
	writer  chan struct{}
	claimID string
}

// Create is for a newly authorized generation. It never replaces existing data.
func Create(path string, binding securityinventory.Binding) (*Store, error) {
	return open(path, binding, true)
}

// Open resumes an existing checkpoint. Losing it requires new authorization.
func Open(path string, binding securityinventory.Binding) (*Store, error) {
	return open(path, binding, false)
}

func open(path string, binding securityinventory.Binding, create bool) (*Store, error) {
	if !binding.Valid() {
		return nil, securityinventory.ErrProducerState
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: 150 * time.Millisecond,
		OpenFile: func(path string, flags int, mode os.FileMode) (*os.File, error) {
			return openFile(path, flags, mode, create)
		}})
	if err != nil {
		return nil, errors.New("security inventory checkpoint open failed")
	}
	store := &Store{db: db, binding: binding, writer: make(chan struct{}, 1)}
	if create {
		err = db.Update(store.initialize)
	} else {
		err = db.View(store.loadClaim)
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) initialize(tx *bolt.Tx) error {
	b, err := tx.CreateBucket(bucket)
	if err != nil {
		return err
	}
	var claim [16]byte
	if _, err := rand.Read(claim[:]); err != nil {
		return err
	}
	s.claimID = hex.EncodeToString(claim[:])
	if err := b.Put(claimSlot, []byte(s.claimID)); err != nil {
		return err
	}
	return write(b, securityinventory.ProducerState{Binding: s.binding})
}

func (s *Store) loadClaim(tx *bolt.Tx) error {
	if _, err := s.read(tx); err != nil {
		return err
	}
	claim := tx.Bucket(bucket).Get(claimSlot)
	if len(claim) != 32 {
		return securityinventory.ErrProducerState
	}
	var decoded [16]byte
	if _, err := hex.Decode(decoded[:], claim); err != nil {
		return securityinventory.ErrProducerState
	}
	s.claimID = string(claim)
	return nil
}

// ClaimID was persisted before any claim request can be sent.
func (s *Store) ClaimID() string {
	return s.claimID
}

func openFile(path string, flags int, mode os.FileMode, create bool) (*os.File, error) {
	if create {
		return os.OpenFile(path, flags|os.O_EXCL, mode)
	}
	f, err := os.OpenFile(path, flags&^os.O_CREATE, mode)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		_ = f.Close()
		return nil, securityinventory.ErrProducerState
	}
	return f, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Stage(ctx context.Context, capture securityinventory.Capture, refresh bool) ([]securityinventory.Page, error) {
	return s.update(ctx, func(state *securityinventory.ProducerState) (bool, error) {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return false, err
		}
		previous := state.LastObserved
		previousTimeouts := state.ConsecutiveCaptureTimeouts
		staged, err := state.Stage(capture, hex.EncodeToString(nonce[:]), refresh)
		return staged || !state.LastObserved.Equal(previous) || state.ConsecutiveCaptureTimeouts != previousTimeouts, err
	})
}

type Timing struct {
	LastObserved        time.Time
	LastAccepted        time.Time
	Pending             bool
	RetryCaptureTimeout bool
}

func (s *Store) Timing(ctx context.Context) (Timing, error) {
	var timing Timing
	err := s.db.View(func(tx *bolt.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := s.read(tx)
		if err != nil {
			return err
		}
		if state.Reconcile {
			return securityinventory.ErrReconcile
		}
		timing.LastObserved = state.LastObserved
		timing.Pending = len(state.Pending) != 0
		timing.RetryCaptureTimeout = state.ConsecutiveCaptureTimeouts == 1
		if state.Accepted != nil {
			timing.LastAccepted = state.Accepted.CapturedAt
		}
		return nil
	})
	return timing, err
}

func (s *Store) Pending(ctx context.Context) ([]securityinventory.Page, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var pages []securityinventory.Page
	err := s.db.View(func(tx *bolt.Tx) error {
		state, err := s.read(tx)
		if err != nil {
			return err
		}
		if state.Reconcile {
			return securityinventory.ErrReconcile
		}
		pages = state.Pending
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	return pages, nil
}

func (s *Store) Resolve(ctx context.Context, header securityinventory.Header, status string) error {
	_, err := s.update(ctx, func(state *securityinventory.ProducerState) (bool, error) {
		return true, state.Resolve(header, status)
	})
	return err
}

func (s *Store) update(ctx context.Context, apply func(*securityinventory.ProducerState) (bool, error)) ([]securityinventory.Page, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case s.writer <- struct{}{}:
		defer func() { <-s.writer }()
	}
	var pages []securityinventory.Page
	err := s.db.Update(func(tx *bolt.Tx) error {
		state, err := s.read(tx)
		if err != nil {
			return err
		}
		changed, err := apply(&state)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		pages = state.Pending
		if !changed {
			return errNoWrite
		}
		return write(tx.Bucket(bucket), state)
	})
	if err != nil && !errors.Is(err, errNoWrite) {
		return nil, err
	}
	return pages, nil
}

func (s *Store) read(tx *bolt.Tx) (securityinventory.ProducerState, error) {
	var state securityinventory.ProducerState
	b := tx.Bucket(bucket)
	if b == nil {
		return state, securityinventory.ErrProducerState
	}
	raw := b.Get(slot)
	if len(raw) <= sha256.Size || len(raw) > maxStateBytes+sha256.Size {
		return state, securityinventory.ErrProducerState
	}
	content := raw[sha256.Size:]
	sum := sha256.Sum256(content)
	if !bytes.Equal(raw[:sha256.Size], sum[:]) || json.Unmarshal(content, &state) != nil ||
		state.Binding != s.binding || !state.Valid() {
		return securityinventory.ProducerState{}, securityinventory.ErrProducerState
	}
	return state, nil
}

func write(b *bolt.Bucket, state securityinventory.ProducerState) error {
	if !state.Valid() {
		return securityinventory.ErrProducerState
	}
	content, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(content) > maxStateBytes {
		return securityinventory.ErrInventorySize
	}
	sum := sha256.Sum256(content)
	return b.Put(slot, append(sum[:], content...))
}
