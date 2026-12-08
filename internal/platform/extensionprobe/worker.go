package extensionprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

const WorkerArgument = "--extension-preview-worker-v1"

const (
	maxRequestBytes = 32 << 10
	maxReplyBytes   = 16 << 10
)

type workerReply struct {
	Output []byte `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Run executes just the sandbox in the installed Agent binary. The parent
// retains authorization, circuit state and validation of the emitted records.
func Run(ctx context.Context, request monitoring.ExtensionSandboxInput) ([]byte, error) {
	binary, err := os.Executable()
	if err != nil {
		return nil, monitoring.ErrExtensionWorker
	}
	return runWithCommand(ctx, request, exec.CommandContext(ctx, binary, WorkerArgument))
}

func runWithCommand(ctx context.Context, request monitoring.ExtensionSandboxInput, cmd *exec.Cmd) ([]byte, error) {
	raw, err := json.Marshal(request)
	if err != nil || len(raw) > maxRequestBytes {
		return nil, monitoring.ErrExtensionWorker
	}
	defer clear(raw)
	cmd.Env = []string{}
	cmd.Stdin = bytes.NewReader(raw)
	var output boundedReply
	cmd.Stdout = &output
	cmd.WaitDelay = 100 * time.Millisecond
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, monitoring.ExtensionSandboxError("timeout")
	}
	if err != nil {
		return nil, monitoring.ErrExtensionWorker
	}
	var reply workerReply
	decoder := json.NewDecoder(&output.body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&reply) != nil || decoder.Decode(new(any)) != io.EOF || (reply.Error == "") == (len(reply.Output) == 0) {
		return nil, monitoring.ErrExtensionWorker
	}
	if reply.Error != "" {
		return nil, monitoring.ExtensionSandboxError(reply.Error)
	}
	return reply.Output, nil
}

type boundedReply struct{ body bytes.Buffer }

func (r *boundedReply) Write(data []byte) (int, error) {
	if len(data) > maxReplyBytes-r.body.Len() {
		return 0, monitoring.ErrExtensionWorker
	}
	return r.body.Write(data)
}

// Serve consumes one request and exits before the Agent loads configuration.
func Serve(ctx context.Context, input io.Reader, output io.Writer) int {
	bounded := &io.LimitedReader{R: input, N: maxRequestBytes + 1}
	decoder := json.NewDecoder(bounded)
	decoder.DisallowUnknownFields()
	var request monitoring.ExtensionSandboxInput
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || bounded.N == 0 {
		return 2
	}
	defer clear(request.Input)
	result, err := monitoring.RunExtensionSandbox(ctx, request)
	reply := workerReply{Output: result}
	if err != nil {
		reply = workerReply{Error: monitoring.ExtensionSandboxErrorCode(err)}
	}
	if json.NewEncoder(output).Encode(reply) != nil {
		return 1
	}
	return 0
}
