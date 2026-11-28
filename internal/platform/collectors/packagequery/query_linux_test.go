package packagequery

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

func TestReadOutputEnforcesBudgetAndRejectsDiagnostics(t *testing.T) {
	tests := []struct {
		script   string
		limit    int
		want     string
		tooLarge bool
		fails    bool
	}{
		{script: "printf 1234", limit: 4, want: "1234"},
		{script: "printf 12345", limit: 4, tooLarge: true, fails: true},
		{script: "printf 1234; printf diagnostic >&2", limit: 4, fails: true},
	}
	for _, tc := range tests {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		got, err := ReadOutput(exec.CommandContext(ctx, "/bin/sh", "-c", tc.script), tc.limit)
		cancel()
		if got != tc.want || (err != nil) != tc.fails || errors.Is(err, ErrTooLarge) != tc.tooLarge {
			t.Fatalf("unexpected bounded output: %q %v", got, err)
		}
	}
}
