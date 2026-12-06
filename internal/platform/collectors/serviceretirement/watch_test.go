//go:build linux || windows

package serviceretirement

import (
	"errors"
	"testing"
	"time"
)

func TestServicePollBacksOffAndResumesAfterRecovery(t *testing.T) {
	retryable := errors.New("service inventory or outbox unavailable")
	delay := servicePollInterval
	for _, want := range []time.Duration{time.Minute, 2 * time.Minute, 2 * time.Minute} {
		delay = nextServicePollDelay(delay, retryable)
		if delay != want {
			t.Fatalf("retry delay = %v, want %v", delay, want)
		}
	}
	if delay+servicePollJitter >= freshnessSeconds*time.Second {
		t.Fatal("poll delay must leave time to retry before evidence expires")
	}
	if got := nextServicePollDelay(delay, nil); got != servicePollInterval {
		t.Fatalf("poll delay after recovery = %v, want %v", got, servicePollInterval)
	}
}
