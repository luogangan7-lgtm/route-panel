//go:build !linux && !routepanel_trial

package main

import (
	"context"
	"fmt"
	"io"
)

const localUsage = ""

func local(_ context.Context, _ []string, _ io.Writer, diagnostic io.Writer) int {
	fmt.Fprintln(diagnostic, "独立内核管理需要 Linux。")
	return 2
}
