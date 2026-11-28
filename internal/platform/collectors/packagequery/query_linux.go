package packagequery

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"time"
)

var (
	ErrTooLarge = errors.New("oversized package inventory")
	ErrUnstable = errors.New("package database changed during the inventory read")
)

type commandOutput struct {
	buffer bytes.Buffer
	limit  int
	kill   func()
}

func (b *commandOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buffer.Len() {
		b.kill()
		return 0, ErrTooLarge
	}
	return b.buffer.Write(p)
}

type diagnostics struct{ written bool }

func (d *diagnostics) Write(data []byte) (int, error) {
	d.written = d.written || len(data) != 0
	return len(data), nil
}

// ReadOutput bounds native output and treats diagnostics as incomplete inventory.
func ReadOutput(cmd *exec.Cmd, limit int) (string, error) {
	oversized := false
	out := commandOutput{limit: limit, kill: func() {
		oversized = true
		_ = cmd.Process.Kill()
	}}
	var stderr diagnostics
	cmd.Stdout, cmd.Stderr = &out, &stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if oversized {
		return "", ErrTooLarge
	}
	if err != nil {
		return "", err
	}
	if stderr.written {
		return "", errors.New("package manager reported an inventory diagnostic")
	}
	return out.buffer.String(), nil
}

func VerifyDatabase(path string, before os.FileInfo) error {
	after, err := os.Stat(path)
	if before == nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if before == nil || err != nil || !os.SameFile(before, after) ||
		before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return ErrUnstable
	}
	return nil
}
