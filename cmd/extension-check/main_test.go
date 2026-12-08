package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/you/aiceberg_agent/internal/domain/monitoring"
)

func TestCheckExtensionRejectsInvalidExecutionDocuments(t *testing.T) {
	for name, input := range map[string]string{
		"unknown field":  `{"unexpected":true}`,
		"trailing value": `{} {}`,
		"truncated JSON": `{"Input":`,
		"oversize input": `{}` + strings.Repeat(" ", monitoring.MaxExtensionPreviewClaim),
	} {
		t.Run(name, func(t *testing.T) {
			var receipt bytes.Buffer
			err := checkExtension(t.Context(), strings.NewReader(input), &receipt, "")
			if err == nil || err.Error() != "monitoring_extension_check_request_invalid" || receipt.Len() != 0 {
				t.Fatalf("invalid input emitted a receipt or the wrong error: %v", err)
			}
		})
	}
}

func TestCheckExtensionRejectsInvalidTarget(t *testing.T) {
	for _, target := range []string{"linux", "/amd64", "linux/", "linux/amd64/extra"} {
		var receipt bytes.Buffer
		err := checkExtension(t.Context(), strings.NewReader("{}"), &receipt, target)
		if err == nil || err.Error() != "monitoring_extension_check_target_invalid" || receipt.Len() != 0 {
			t.Fatalf("invalid target %q emitted a receipt or the wrong error: %v", target, err)
		}
	}
}
