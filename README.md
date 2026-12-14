# RoutePanel

管理多条订阅，用订阅池分流，在真实路径上测带宽。面向 ASUS RT-AX82U V2 的中文管理界面。

**A02 已有可执行的 [Mihomo 只读适配器](internal/telemetry/CONTRACT.md#只读命令)。** Figma 使用演示数据。尚未接入华硕管理会话、发布安装包或向设备写入。

[总体架构与约束](docs/architecture/BASELINE.md) · [桌面交互](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=5-2&starting-point-node-id=5%3A2&scaling=scale-down&content-scaling=fixed) · [手机交互](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=22-149&starting-point-node-id=22%3A149&scaling=scale-down&content-scaling=fixed) · [Figma 设计源文件](https://www.figma.com/design/nELfoiFKIoc7X8sO98kBVR/RoutePanel)

[![桌面总览，显示默认池出口、流量和切换记录](docs/design/previews/overview.png)](https://www.figma.com/proto/nELfoiFKIoc7X8sO98kBVR/RoutePanel?node-id=5-2&starting-point-node-id=5%3A2&scaling=scale-down&content-scaling=fixed)

## 在交互原型中试试

1. [订阅池](docs/design/previews/pool.png) 中取消家庭订阅，预览后只用旅行订阅。回到总览，查看节点数和来源。
2. [订阅管理](docs/design/previews/sources.png) 中添加第三条示例订阅。导入后有 9 个节点，默认池仍是 7 个。确认加入后再查池内清单。
3. [从链接添加规则](docs/design/previews/rule-source.png)，选择每天检查，预览并确认。模拟次日检查，查看[同一来源的更新](docs/design/previews/rule-update.png)。

[场景与设计参考](docs/design/PROTOTYPE.md) · [交互核对记录](docs/design/VALIDATION.md) · [测量样例](docs/design/previews/measurement.png)

## 开发入口

- [项目决策](docs/adr/0001-control-plane.md) · [一手依据](docs/references/PRIMARY.md) · [开发规范](docs/engineering/DEVELOPMENT.md)
- 在仓库根目录执行 `scripts/dev/verify`。使用 Go 1.26，零第三方模块。覆盖架构约束、领域样例、只读采集和导出交互关系。
- `go run ./cmd/routepanel --help` 查看用法。`go test -count=1 ./internal/telemetry/... ./cmd/routepanel` 只用本机合成数据，无需设备或真实凭据。
- 实机只读对照仍需单独确认。能力与资源要求见[交付门槛](docs/architecture/BASELINE.md#交付门槛)。
