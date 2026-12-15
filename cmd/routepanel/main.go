//go:build !routepanel_trial

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/dashboard"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/merlin"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/polling"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const usage = localUsage + `用法  routepanel snapshot -port <本机控制器端口> [-samples 1..30] [-active]
      routepanel dashboard [-port <本机控制器端口> [-samples 1..30] [-active] | -asus]
      routepanel snapshot|dashboard -local -active -port <本机控制器端口> [-samples 1..30]
-port 只读取 127.0.0.1。Linux 前台采集使用 -local，须以 ROUTEPANEL_CORE_PID 指定已授权且持有该端口的本机 Mihomo 进程。
认证通过 ROUTEPANEL_MIHOMO_TOKEN 环境变量提供。每轮请新建一个私有文件。
-active 统计内核当前连接的节点、来源与数量，不发起外部探测。
-local 连续采样可比较同一出口持续连接的收发，首帧没有差值。
dashboard 向标准输出写入独立 HTML。无参数时在浏览器打开采样文件，-asus 从标准输入读取脱敏的华硕观测摘要。`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv("ROUTEPANEL_MIHOMO_TOKEN"), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, token string, out, diagnostic io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "cold-start", "serve", "status", "preview", "apply", "rollback", "observe", "stop":
			return local(ctx, args, out, diagnostic)
		}
	}
	if len(args) == 1 {
		switch args[0] {
		case "init-viewer", "prepare-viewer", "check-viewer", "remove-viewer":
			return 1
		}
	}
	if len(args) == 1 && args[0] == "device-page" {
		if dashboard.TrialPage(out) != nil {
			return 1
		}
		return 0
	}
	if len(args) == 1 && args[0] == "device" {
		if _, err := io.WriteString(out, "rp1.locked"); err != nil {
			return 1
		}
		return 0
	}
	if len(args) == 1 && help(args[0]) || len(args) == 2 && (args[0] == "snapshot" || args[0] == "dashboard") && help(args[1]) {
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
	local := flags.Bool("local", false, "")
	active := flags.Bool("active", false, "")
	samples := flags.Int("samples", 1, "")
	if len(args) == 0 || (!report && args[0] != "snapshot") || flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *samples < 1 || *samples > 30 {
		fmt.Fprintln(diagnostic, usage)
		return 2
	}
	if ctx.Err() != nil {
		return 130
	}
	var read func(context.Context) domain.Snapshot
	if *local {
		rawPID := os.Getenv("ROUTEPANEL_CORE_PID")
		pid, err := strconv.Atoi(rawPID)
		if !*active || *port < 1 || *port > 65535 || err != nil || pid < 2 || strconv.Itoa(pid) != rawPID {
			fmt.Fprintln(diagnostic, usage)
			return 2
		}
		read, err = merlin.LocalCollector(pid, *port, token)
		if err != nil {
			fmt.Fprintln(diagnostic, "无法确认本机 Mihomo 的进程、控制器或授权参数。")
			return 2
		}
	} else {
		client, err := mihomo.New(*port, token)
		if err != nil {
			fmt.Fprintln(diagnostic, usage)
			return 2
		}
		read = client.Read
		if *active {
			read = client.ReadActive
		}
	}
	return collectSamples(ctx, read, *samples, report, *active, out, diagnostic)
}

func collectSamples(ctx context.Context, read func(context.Context) domain.Snapshot, samples int, report, active bool, out, diagnostic io.Writer) int {
	frames, stop := polling.New(read).Subscribe()
	defer stop()
	encoder := json.NewEncoder(out)
	code := 0
	var lastDashboardReason string
	for i := range samples {
		select {
		case <-ctx.Done():
			return 130
		case f, ok := <-frames:
			if ctx.Err() != nil {
				return 130
			}
			if !ok {
				if report {
					message := "采样提前停止，未生成仪表盘。"
					switch lastDashboardReason {
					case "denied":
						message = "控制器拒绝读取，采样已停止。未生成仪表盘。"
					case "unprotected":
						message = "无法确认控制器的认证保护，采样已停止。未生成仪表盘。"
					case "process_changed":
						message = "内核进程已变更，采样已停止。未生成仪表盘。"
					}
					fmt.Fprintln(diagnostic, message)
				}
				if ctx.Err() != nil {
					return 130
				}
				return 1
			}
			var err error
			if report {
				lastDashboardReason = f.Controller.Reason
				if i == samples-1 {
					err = dashboard.Kernel(out, f)
				}
			} else {
				err = encoder.Encode(f)
			}
			if ctx.Err() != nil {
				return 130
			}
			if err != nil {
				return 1
			}
			if !complete(f.Snapshot, active) {
				code = 1
			}
		}
	}
	return code
}

func help(arg string) bool { return arg == "-h" || arg == "--help" }

func complete(s domain.Snapshot, active bool) bool {
	if s.Controller.State != domain.Observed || s.Mode.State != domain.Observed || s.Groups.State != domain.Observed ||
		s.Providers.State != domain.Observed || s.Rules.State != domain.Observed || s.Traffic.State != domain.Observed {
		return false
	}
	for _, p := range *s.Providers.Value {
		if p.Nodes == nil {
			return false
		}
	}
	return !active || s.Active != nil && s.Active.State == domain.Observed
}
