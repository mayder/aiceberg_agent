package app

import (
	"context"
	"strconv"
	"time"

	"github.com/you/aiceberg_agent/internal/common/config"
	"github.com/you/aiceberg_agent/internal/common/logger"
	"github.com/you/aiceberg_agent/internal/domain/channel"
	"github.com/you/aiceberg_agent/internal/domain/monitoring"
	"github.com/you/aiceberg_agent/internal/platform/extensionprobe"
)

type extensionPreviewChannelClient interface {
	Claim(context.Context, monitoring.ExtensionPreviewTicket) (monitoring.ExtensionPreviewClaim, bool, error)
	Report(context.Context, monitoring.ExtensionPreviewResult) error
}

// The channel returns to its caller without waiting on claim or result I/O.
// The Runtime can advertise a still-pending ticket on the next heartbeat.
func startExtensionPreviewWorker(parent context.Context, cfg config.Config, client extensionPreviewChannelClient, log logger.Logger) (submit func(channel.Envelope), stop func()) {
	ctx, cancel := context.WithCancel(parent)
	inbox := make(chan channel.Envelope, 1)
	done := make(chan struct{})
	executor := monitoring.NewExtensionExecutor(extensionprobe.Run)
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case envelope := <-inbox:
				if ctx.Err() != nil {
					return
				}
				if err := handleChannelExtensionPreview(ctx, cfg, client, envelope, executor.Run); err != nil && ctx.Err() == nil {
					log.Error("extension_preview_worker_failed")
				}
			}
		}
	}()
	return func(envelope channel.Envelope) {
			select {
			case inbox <- envelope:
			case <-ctx.Done():
			default:
			}
		}, func() {
			cancel()
			<-done
		}
}

func handleChannelExtensionPreview(ctx context.Context, cfg config.Config, client extensionPreviewChannelClient, envelope channel.Envelope,
	run func(context.Context, monitoring.ExtensionExecution) (monitoring.RecordsBatch, error)) error {
	if client == nil || cfg.Mode() != "hub" || envelope.Mode != channel.ModeHub || envelope.AgentID != strconv.Itoa(cfg.AgentID) ||
		len(envelope.Payload) != 2 {
		return nil
	}
	nonce, _ := envelope.Payload["ticket"].(string)
	ticket := monitoring.ExtensionPreviewTicket{CommandID: envelope.CommandID, Ticket: nonce}
	if !ticket.Valid() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	claim, ok, err := client.Claim(ctx, ticket)
	if err != nil || !ok {
		return err
	}
	request, err := claim.Execution(ticket, int64(cfg.AgentClientID), int64(cfg.AgentID), time.Now())
	if err != nil {
		return err
	}
	ctx, cancelExecution := context.WithDeadline(ctx, time.UnixMilli(claim.ExpiresAtMS))
	defer cancelExecution()
	result := monitoring.ExtensionPreviewResult{
		Contract: monitoring.ExtensionPreviewContract, CommandID: ticket.CommandID, Ticket: ticket.Ticket, Status: "rejected",
	}
	batch, err := run(ctx, request)
	if err == nil {
		raw, err := monitoring.EncodeRecords(batch, request.Definition, request.DefinitionScope, request.EvaluatedAtMS)
		if err == nil && len(raw) <= monitoring.MaxExtensionPreviewResult {
			result.Status, result.Records = "success", raw
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return client.Report(ctx, result)
}
