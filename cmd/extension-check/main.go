// Command extension-check validates a signed SDK bundle in the local Agent sandbox.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: extension-check [-target-platform os/arch] < execution.json")
		flag.PrintDefaults()
	}
	target := flag.String("target-platform", "", "validate a signed WASM module for an explicit target in an offline SDK check")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := checkExtension(ctx, os.Stdin, os.Stdout, *target); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func checkExtension(ctx context.Context, input io.Reader, output io.Writer, target string) error {
	bounded := &io.LimitedReader{R: input, N: monitoring.MaxExtensionPreviewClaim + 1}
	decoder := json.NewDecoder(bounded)
	decoder.DisallowUnknownFields()
	var request monitoring.ExtensionExecution
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || bounded.N == 0 {
		return errors.New("monitoring_extension_check_request_invalid")
	}
	batch, err := runCheck(ctx, request, target)
	if err != nil {
		return err
	}
	wire, err := monitoring.EncodeRecords(batch, request.Definition, request.DefinitionScope, request.EvaluatedAtMS)
	if err != nil {
		return err
	}
	_, err = output.Write(wire)
	return err
}

func runCheck(ctx context.Context, request monitoring.ExtensionExecution, target string) (monitoring.RecordsBatch, error) {
	if target == "" {
		return monitoring.RunSignedExtension(ctx, request)
	}
	os, arch, ok := strings.Cut(target, "/")
	if !ok || os == "" || arch == "" || strings.Contains(arch, "/") {
		return monitoring.RecordsBatch{}, errors.New("monitoring_extension_check_target_invalid")
	}
	return monitoring.CheckSignedExtensionForTarget(ctx, request, os, arch)
}
