//go:build linux || windows

package serviceretirement

import (
	"context"
	"math/rand/v2"
	"time"
)

const (
	servicePollInterval = 30 * time.Second
	servicePollMaxDelay = 2 * time.Minute
	servicePollJitter   = 5 * time.Second
)

func (r *retirementTracker) watch(ctx context.Context) error {
	delay := servicePollInterval
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			// Poll revalidates pending removals before retrying the outbox.
			err := r.poll(ctx, time.Now())
			delay = nextServicePollDelay(delay, err)
			timer.Reset(delay + rand.N(servicePollJitter))
		}
	}
}

func nextServicePollDelay(previous time.Duration, err error) time.Duration {
	if err == nil {
		return servicePollInterval
	}
	return min(previous*2, servicePollMaxDelay)
}
