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

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/dashboard"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/merlin"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/polling"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const usage = `用法  routepanel snapshot -port <本机控制器端口> [-samples 1..30] [-active]
      routepanel dashboard [-port <本机控制器端口> [-samples 1..30] [-active] | -asus]
只读取 127.0.0.1，通过 ROUTEPANEL_MIHOMO_TOKEN 环境变量提供认证。
-active 只统计内核当前连接的实际节点、来源与数量，不发起外部探测。
dashboard 向标准输出写入独立 HTML。无参数时在浏览器打开采样文件，-asus 从标准输入读取脱敏的华硕观测摘要。`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv("ROUTEPANEL_MIHOMO_TOKEN"), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, token string, out, diagnostic io.Writer) int {
	if len(args) == 1 {
		switch args[0] {
		case "init-viewer", "prepare-viewer", "check-viewer":
			if args[0] == "init-viewer" && merlin.InitPage() ||
				args[0] == "prepare-viewer" && merlin.PrepareViewer() ||
				args[0] == "check-viewer" && merlin.CheckViewer() {
				return 0
			}
			return 1
		}
	}
	if len(args) == 1 && args[0] == "device-page" {
		if dashboard.DevicePage(out) != nil {
			return 1
		}
		return 0
	}
	if len(args) == 1 && args[0] == "device" {
		if _, err := io.WriteString(out, merlin.Reply(ctx, token)); err != nil {
			return 1
		}
		return 0
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(out, usage)
		return 0
	}
	report := len(args) > 0 && args[0] == "dashboard"
	if report && (len(args) == 1 || len(args) == 2 && args[1] == "-asus") {
		if ctx.Err() != nil {
			return 130
		}
		if len(args) == 2 {
			if dashboard.Router(out, os.Stdin) != nil {
				fmt.Fprintln(diagnostic, "未能生成仪表盘，请检查华硕摘要格式与输出位置。")
				return 1
			}
		} else if dashboard.Empty(out) != nil {
			return 1
		}
		return 0
	}
	flags := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	port := flags.Int("port", 0, "")
	active := flags.Bool("active", false, "")
	samples := flags.Int("samples", 1, "")
	if len(args) == 0 || (!report && args[0] != "snapshot") || flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *samples < 1 || *samples > 30 {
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
	read := client.Read
	if *active {
		read = client.ReadActive
	}
	frames, stop := polling.New(read).Subscribe()
	defer stop()
	encoder := json.NewEncoder(out)
	code := 0
	for i := range *samples {
		select {
		case <-ctx.Done():
			return 130
		case f, ok := <-frames:
			if ctx.Err() != nil {
				return 130
			}
			if !ok {
				return 1
			}
			if report {
				if i == *samples-1 && dashboard.Kernel(out, f) != nil {
					return 1
				}
			} else if err := encoder.Encode(f); err != nil {
				return 1
			}
			if *active && (f.Active == nil || f.Active.State != domain.Observed) || f.Controller.State != domain.Observed || f.Mode.State != domain.Observed || f.Groups.State != domain.Observed || f.Providers.State != domain.Observed || f.Rules.State != domain.Observed || f.Traffic.State != domain.Observed {
				code = 1
			}
		}
	}
	return code
}
