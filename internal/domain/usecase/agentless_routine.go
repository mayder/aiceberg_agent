package usecase

import (
	"context"
	"time"
)

// RunRoutine owns the ticker's reservation until both collection and delivery finish.
func (uc *AgentlessHub) RunRoutine(ctx context.Context, poll, flush bool) (collectErr, flushErr error) {
	if poll && flush && uc.cfg.AgentlessRespectDueAt && uc.cfg.AgentlessFlushDuringPoll {
		interval := time.Duration(max(1, uc.getSettings().FlushSec)) * time.Second
		return uc.pollAndFlush(ctx, interval)
	}
	if poll {
		collectErr = uc.PollAndRun(ctx)
	}
	if flush {
		flushErr = uc.Flush(ctx)
	}
	return collectErr, flushErr
}

// One sender shares the attempt budget across partial drains and the final drain.
// Join the collector even on failure so the next tick cannot overlap this lease.
func (uc *AgentlessHub) pollAndFlush(ctx context.Context, interval time.Duration) (error, error) {
	done := make(chan error, 1)
	go func() { done <- uc.PollAndRun(ctx) }()
	timer := time.NewTimer(interval)
	defer timer.Stop()
	remaining := agentlessFlushBatches
	for {
		select {
		case err := <-done:
			return err, uc.flushLimited(ctx, &remaining)
		case <-ctx.Done():
			return <-done, ctx.Err()
		case <-timer.C:
			err := uc.flushLimited(ctx, &remaining)
			if err != nil || remaining == 0 {
				return <-done, err
			}
			timer.Reset(interval)
		}
	}
}
