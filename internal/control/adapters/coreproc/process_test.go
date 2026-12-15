//go:build !linux

package coreproc

import (
	"context"
	"strings"
	"testing"
)

func TestUnsupportedPlatform(t *testing.T) {
	if err := Check(context.Background(), Spec{}); err == nil || !strings.Contains(err.Error(), "Linux") {
		t.Fatal("missing unsupported platform error from Check")
	}
	if p, err := Start(context.Background(), Spec{}); p != nil || err == nil || !strings.Contains(err.Error(), "Linux") {
		t.Fatal("missing unsupported platform error from Start")
	}
}
