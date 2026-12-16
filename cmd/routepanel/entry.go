//go:build !routepanel_trial && !routepanel_center

package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv("ROUTEPANEL_MIHOMO_TOKEN"), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
