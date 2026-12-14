//go:build !linux

package merlin

import "context"

func Reply(context.Context, string) string { return "rp1.version" }
