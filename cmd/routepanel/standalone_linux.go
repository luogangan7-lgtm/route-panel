//go:build !routepanel_trial

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/coreproc"
	"github.com/luogangan7-lgtm/route-panel/internal/control/adapters/standalone"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/merlin"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/adapters/mihomo"
	"github.com/luogangan7-lgtm/route-panel/internal/telemetry/domain"
)

const localUsage = `独立运行  routepanel serve -state <私有目录> (-core <内核绝对路径> | -core-gzip <压缩内核绝对路径>) -sha256 <解压后可信摘要> [-work <临时工作目录绝对路径>] [-resume <核对编号>]
          routepanel cold-start -state <已确认目录> -work <私有内存盘目录> 仅 Linux ARMv7，联网取回固定内核
          routepanel preview -state <目录> -profile <私有 JSON 文件>
          routepanel apply -state <目录> -profile <同一文件> -confirm <预览编号>
          routepanel rollback -state <目录> [-confirm <回退预览编号>]
          routepanel status -state <目录> [-sha256 <停机核对用的可信摘要>]
          routepanel stop -state <目录>
          routepanel observe -state <目录> [-samples 1..30] [-html]
本机 Linux 前台运行，目录权限 0700，文件 0600 或 0400。仅监听回环，不接管局域网。
`

func local(ctx context.Context, args []string, out, diagnostic io.Writer) int {
	if len(args) == 2 && help(args[1]) {
		fmt.Fprint(out, localUsage)
		return 0
	}
	action := args[0]
	f := flag.NewFlagSet(action, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	dir := f.String("state", "", "")
	var source coreproc.Source
	var pin, path, resume, work string
	r := standalone.Request{Action: action}
	switch action {
	case "cold-start":
		f.StringVar(&work, "work", "", "")
	case "serve":
		for _, name := range []string{"core", "core-gzip"} {
			f.Func(name, "", func(v string) error {
				if source.Binary != "" || !filepath.IsAbs(v) {
					return flag.ErrHelp
				}
				source.Binary = v
				if name == "core-gzip" {
					source.Gzip = new(coreproc.GzipImage)
				}
				return nil
			})
		}
		f.StringVar(&resume, "resume", "", "")
		f.Func("work", "", func(v string) error {
			if !filepath.IsAbs(v) {
				return flag.ErrHelp
			}
			work = v
			return nil
		})
		fallthrough
	case "status":
		f.StringVar(&pin, "sha256", "", "")
	case "preview", "apply":
		f.StringVar(&path, "profile", "", "")
		if action == "apply" {
			f.StringVar(&r.Confirm, "confirm", "", "")
		}
	case "rollback":
		f.StringVar(&r.Confirm, "confirm", "", "")
	case "observe":
		f.IntVar(&r.Samples, "samples", 1, "")
		f.BoolVar(&r.HTML, "html", false, "")
	}
	parsed := f.Parse(args[1:])
	digest, err := hex.DecodeString(pin)
	if parsed != nil || f.NArg() != 0 || *dir == "" ||
		action == "cold-start" && !filepath.IsAbs(work) ||
		action == "serve" && source.Binary == "" ||
		(action == "serve" || pin != "") && (err != nil || len(digest) != 32 || [32]byte(digest) == [32]byte{}) ||
		(action == "preview" || action == "apply") && path == "" ||
		action == "apply" && r.Confirm == "" ||
		action == "observe" && (r.Samples < 1 || r.Samples > 30) {
		fmt.Fprint(diagnostic, localUsage)
		return 2
	}
	home, err := filepath.Abs(*dir)
	if err != nil {
		return 2
	}
	if action == "cold-start" {
		err := standalone.ColdStart(ctx, home, work, observeChild)
		if ctx.Err() != nil {
			return 130
		}
		if err != nil {
			fmt.Fprintln(diagnostic, "自动恢复停止。请核对上次确认状态、内存盘、网络、时间与固定内核。勿自动重发或清除待核对标记。")
			return 1
		}
		return 0
	}
	if action == "serve" {
		source.SHA256 = [32]byte(digest)
		if source.Gzip != nil {
			defer source.Gzip.Close()
		}
		if standalone.Serve(ctx, home, work, source, resume, observeChild) != nil {
			fmt.Fprintln(diagnostic, "独立运行失败，请核对私有目录、占用情况、内核与已保存配置。")
			return 1
		}
		return 0
	}
	var reply standalone.Reply
	if action == "status" && pin != "" {
		reply, err = standalone.SavedStatus(home, [32]byte(digest))
		if err != nil {
			fmt.Fprintln(diagnostic, "停机核对失败。请确认托管已退出，并检查状态文件和内核摘要。不要重发变更。")
			return 1
		}
	} else {
		reply, err = standalone.Call(ctx, home, r, path, out)
	}
	if ctx.Err() != nil {
		return 130
	}
	if err != nil {
		fmt.Fprintln(diagnostic, "未取得本机回执。请核对目录与文件权限，通过 status 读回当前版本，停机时附加 -sha256。勿自动重发。")
		return 1
	}
	if action != "observe" {
		if json.NewEncoder(out).Encode(reply) != nil {
			return 1
		}
	} else if reply.Status != "observed" {
		fmt.Fprintln(diagnostic, "未取得完整读数，请检查运行状态。")
	}
	switch reply.Status {
	case "ok", "saved", "applied", "preview", "observed", "stopped":
		return 0
	}
	return 1
}

func observeChild(ctx context.Context, p *coreproc.Process, port int, token string, n int, html bool, out io.Writer) int {
	read, err := merlin.ManagedCollector(p.PID(), port, token, p.Image())
	if err != nil {
		return 1
	}
	return collectSamples(ctx, func(ctx context.Context) domain.Snapshot {
		select {
		case <-p.Done():
			return mihomo.ProcessChanged()
		default:
		}
		s := read(ctx)
		select {
		case <-p.Done():
			return mihomo.ProcessChanged()
		default:
			return s
		}
	}, n, html, true, out, io.Discard)
}
