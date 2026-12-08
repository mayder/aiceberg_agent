package scriptsandbox

import (
	"context"
	"time"
)

const GuestMemoryBytes = 64 << 10

var extensionSlots = make(chan struct{}, 2)

// RunExtension shares the same non-importing instruction profile as the
// pipeline, but uses separate admission slots. The timeout covers compilation
// and execution in a single disposable interpreter.
func RunExtension(parent context.Context, module, input []byte, budget time.Duration, maxOutput uint32) ([]byte, error) {
	if parent.Err() != nil || budget <= 0 {
		return nil, ErrTimeout
	}
	if len(input) == 0 || len(input) > MaxValueBytes || maxOutput == 0 {
		return nil, ErrValueLimit
	}
	select {
	case extensionSlots <- struct{}{}:
		defer func() { <-extensionSlots }()
	default:
		return nil, ErrBusy
	}
	ctx, cancel := context.WithTimeout(parent, min(budget, invocationLimit))
	defer cancel()
	if _, ok := profile(module); !ok {
		return nil, ErrInvalid
	}
	runtime := newRuntime(ctx)
	defer runtime.Close(context.Background())
	guest, err := instantiate(ctx, runtime, module)
	if err != nil {
		return nil, err
	}
	return transform(ctx, guest, input, min(maxOutput, MaxValueBytes))
}
