package monitoring

import (
	"errors"
	"sync"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/monitoring/internal/scriptsandbox"
)

const (
	extensionCircuitFailures = 3
	extensionCircuitWindow   = 30 * time.Second
	maxExtensionCircuits     = 128
)

var ErrExtensionCircuitOpen = errors.New("monitoring_extension_circuit_open")

// ExtensionExecutor retains execution failures for a long-lived worker.
// Its zero value is ready to use and has no persisted state.
type ExtensionExecutor struct {
	mu       sync.Mutex
	circuits map[extensionCircuitKey]extensionCircuit
	sandbox  ExtensionSandbox
}

type extensionCircuitKey struct {
	manifest string
	asset    int64
}

type extensionCircuit struct {
	failures int
	expires  time.Time
}

func (e *ExtensionExecutor) open(key extensionCircuitKey, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.circuits[key]
	if !now.Before(c.expires) {
		delete(e.circuits, key)
		return false
	}
	return c.failures >= extensionCircuitFailures
}

func (e *ExtensionExecutor) record(key extensionCircuitKey, now time.Time, err error) {
	if err != nil && !errors.Is(err, scriptsandbox.ErrTrap) && !errors.Is(err, scriptsandbox.ErrTimeout) &&
		!errors.Is(err, scriptsandbox.ErrInvalid) && !errors.Is(err, scriptsandbox.ErrValueLimit) &&
		!errors.Is(err, ErrExtensionOutputInvalid) && !errors.Is(err, ErrExtensionWorker) {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err == nil {
		delete(e.circuits, key)
		return
	}
	c := e.circuits[key]
	if !now.Before(c.expires) {
		c = extensionCircuit{expires: now.Add(extensionCircuitWindow)}
	}
	if c.failures >= extensionCircuitFailures || !e.hasCircuitCapacity(key, now) {
		return
	}
	c.failures++
	if c.failures == extensionCircuitFailures {
		c.expires = now.Add(extensionCircuitWindow)
	}
	e.circuits[key] = c
}

func (e *ExtensionExecutor) hasCircuitCapacity(key extensionCircuitKey, now time.Time) bool {
	if e.circuits == nil {
		e.circuits = make(map[extensionCircuitKey]extensionCircuit)
	}
	if _, exists := e.circuits[key]; exists {
		return true
	}
	if len(e.circuits) == maxExtensionCircuits {
		for k, c := range e.circuits {
			if !now.Before(c.expires) {
				delete(e.circuits, k)
			}
		}
	}
	return len(e.circuits) < maxExtensionCircuits
}
