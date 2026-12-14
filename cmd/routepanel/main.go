package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/polling"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const usage = "用法  routepanel snapshot -port <本机控制器端口> [-samples 1..30]\n只读取 127.0.0.1，通过 ROUTEPANEL_MIHOMO_TOKEN 环境变量提供认证。"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv("ROUTEPANEL_MIHOMO_TOKEN"), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, token string, out, diagnostic io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(out, usage)
		return 0
	}
	flags := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	port := flags.Int("port", 0, "")
	samples := flags.Int("samples", 1, "")
	if len(args) == 0 || args[0] != "snapshot" || flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *samples < 1 || *samples > 30 {
		fmt.Fprintln(diagnostic, usage)
		return 2
	}
	client, err := mihomo.New(*port, token)
	if err != nil {
		fmt.Fprintln(diagnostic, usage)
		return 2
	}
	if ctx.Err() != nil {
		return 130
	}
	frames, stop := polling.New(client.Read).Subscribe()
	defer stop()
	encoder := json.NewEncoder(out)
	code := 0
	for range *samples {
		select {
		case <-ctx.Done():
			return 130
		case f, ok := <-frames:
			if !ok {
				return 1
			}
			if err := encoder.Encode(f); err != nil {
				return 1
			}
			if f.Controller.State != domain.Observed || f.Mode.State != domain.Observed || f.Groups.State != domain.Observed || f.Providers.State != domain.Observed || f.Rules.State != domain.Observed || f.Traffic.State != domain.Observed {
				code = 1
			}
		}
	}
	return code
}
