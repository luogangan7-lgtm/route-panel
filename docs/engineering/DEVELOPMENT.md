# 开发约束与验收

采用 Lauren Tan（土豆姐，poteto）的倒金字塔。按影响力把可验证的要求尽量放到代码和确定性检查中。依据为[原帖](https://x.com/poteto/status/2111133080526495985)与[可读收录](https://poteto.fyi/en/prompts/the-inverse-pyramid-of-trusting-agents/)，核对于 2026-12-14 UTC。

| 优先级 | 应放在哪里 | 项目中的实例 |
|---|---|---|
| 1 | 代码结构、类型和不变量 | 来源与节点有不同类型，池清单不丢失来源，格式与行为受组合限制，速率计算拒绝无效区间和溢出 |
| 2 | 静态分析、测试和持续集成 | 架构反例、纯领域算例、Figma 跳转关系、令牌与导出图指纹、gofmt 和 go vet |
| 3 | 简短文字 | [基线](../architecture/BASELINE.md) 管范围与边界，每个上下文有一份 CONTRACT.md，ADR 记录为何取舍。根目录只做导航 |
| 4 | 人的判断与有针对性的独立复核 | 需求是否贴近日常使用、风险是否可接受、设备授权和上线决策。测试通过不能替人决定 |

## 目录与依赖

- `internal/<context>/domain` 存聚合、业务值和纯函数。规则中使用不透明标识。测量接受已计算出的单调时差，不自行读取时钟。
- `internal/<context>/application` 拥有用例和按需要声明的端口。入站与出站代码放在该上下文的 `adapters`。无用例不创建空目录或通用框架。
- 跨上下文在组装处通过消费方的类型翻译。仅 `cmd/routepanel` 可以组装不同上下文。[A02 入口](../../cmd/routepanel/main.go) 组装同进程的观测用例、回环采集器和只读仪表盘，无对外监听、设备写入或数据库。
- 每项改动标明 RP 编号、上下文、准许修改的文件、依赖方向、受影响调用方和测试。改契约先更新所有直接相关方。禁止把生成产物、订阅、密钥、设备备份和日志当作测试数据。

## 可执行检查

在仓库根运行 [scripts/dev/verify](../../scripts/dev/verify)。Go 1.26，关闭外部工作区与隐式工具链下载。工作区内只保留项目文件。构建缓存配置到仓库外或 Git 元数据目录。日常修改先运行受影响包测试。完整检查由 [GitHub Actions](../../.github/workflows/verify.yml) 在推送和 PR 运行，分别记录分支提交与合成树。

| 检查 | 真正覆盖的范围 | 当前边界 |
|---|---|---|
| HEX-LAYER | 解析 Go 导入和别名。内层仅允许受控标准库和向内依赖。时间库仅用作时长类型和单位 | 约束源码依赖，不证明进程运行时权限 |
| HEX-CONTEXT | 上下文间直接依赖白名单为空。组装入口不能被内层反向导入 | 空边集合不成环。将来首条跨域边必须先规定端口和环检测 |
| HEX-WRITER | 当前无应用表。禁止引入数据库标识文件、database/sql 和 SQLite 导入 | 禁止引入未登记存储的起步约束。正式引入表前另加基于迁移与实际写路径的唯一写主检查，不能据此宣称已验证持久化 |
| HEX-COVERAGE | 扫描仓库文件及五个契约，解析含 build tag 的 Go，未登记路径失败 | 逐个登记观测适配器的 HTML、CSS、JS、测试与 Mac 读数脚本。新增资源仍需显式归属 |
| [仪表盘](../../internal/telemetry/adapters/dashboard/) | Node.js 内置测试检查文件输入、计数器、来源归属和 41 个设计令牌。Go 测试检查数据与页面组装 | Node.js 只用于开发、测试和 Mac 可选采样。CI 不操作浏览器文件选择框、访问管理页或运行真实内核 |
| 原型证据 | 验证固定版本的跳转图、双端可达与返回、14 条路径、85 项可见文本、受限画面及其必需出口、文本对比度、令牌文件和 8 个图片指纹 | 只读快照，CI 不连 Figma。原型变更须重新导出和读取 |
| [只读观测](../../internal/telemetry/CONTRACT.md#只读命令) | 回环 HTTP 服务核查独立速率、连接归属、来源缺值、脱敏和取消。虚拟时钟覆盖失败退避，Linux 临时进程覆盖采集中途退出 | CI 不访问华硕、用户凭据或真实订阅。原版内核隔离测试与实机分别留证 |
| [华硕安装](../../scripts/merlin/verify.py) | 用一次性凭证构建 ARMv7 验证包，检查密钥隔离、锁定入口、5 MiB 预算和文件集合。对五个文件分别模拟暂存写入 17 字节后中断，以及建立正式硬链接后立即收到 TERM。另测临时目录刚创建时的中断、注册读回与撤回同时失败、同名冲突、固定拒绝及卸载续跑。Go 测试另行核对文件身份、延迟请求、签名绑定和帧降级 | 需要 Go、Node.js、Python 3、POSIX shell 和 OpenSSL。CI 不接触真实设备，逐请求会话和来源校验未证实时禁止私有采样 |
| 领域样例 | 池成员资格、来源隔离、规则声明兼容性、接收端整 bit/s 换算 | 仅验证选定的纯函数。未推断下载可信、实际延迟、连接恢复和实机带宽 |

Go 测试入口为 [架构](../../architecture/boundaries_test.go)、[原型](../../architecture/prototype_test.go)、[池](../../internal/subscriptions/domain/pool_test.go)和[规则](../../internal/routing/domain/artifact_test.go)。

在仓库根运行 `go test -count=1 ./internal/measurement/...`，可同时检查应用层的[延迟对照用例](../../internal/measurement/application/latency.go)（[测试](../../internal/measurement/application/latency_test.go)）与[传输窗口核算测试](../../internal/measurement/application/window_test.go)，以及领域层的[速率换算测试](../../internal/measurement/domain/rate_test.go)。速率算法使用 128 位中间乘积，最终取整到 bit/s。前端再按展示单位格式化。

### 独立运行

- 定向验证使用 `go test -count=1 ./internal/control/adapters/coreconfig ./internal/control/adapters/coreproc ./cmd/routepanel ./internal/telemetry/adapters/merlin ./internal/telemetry/adapters/mihomo ./architecture`。Linux 还要运行 `go test -count=1 ./internal/control/adapters/standalone`。进程身份测试需要 procfs 和非零父 PID，容器内请用 `--init`。
- 门禁构建不附内核的 ARMv7 包，检查指纹拒绝、清单、文件模式和旧依赖缺席。访问验证包单独在没有第三方插件的目录安装和撤回，另验无关程序未改变。没有下载或写入设备的步骤。
- [冷启动](../adr/0003-cold-start.md)定向检查用 Linux 上的 `go test -count=1 -run 'TestCold|TestPending' ./internal/control/adapters/standalone ./cmd/routepanel`。ARMv7 独立包关闭 Go 内联，采样常用的 `encoding/json` 保留默认优化。管理程序省去未使用的 HTTP/2，直连下载仍用 HTTPS，转发内核不变。`python3 -B scripts/merlin/verify.py` 核对脚本、双重指纹、内核版本、5 MiB 文件预算和[升级余量](STANDALONE.md#怎样核对占用)。Linux 上另用受限工具目录检验冷启动、重复调用和拒绝路径。实际断电演练须独立核对可执行临时区、同盘重启、恢复前后的接收端、异常退出及运行占用。
- 实际转发以[独立包复验](STANDALONE.md#无外网复验)为准。保留归档摘要、内核与程序各自的摘要、收端和逐窗的交叉核对、故障与重启结果。CI 中的替身不代替实际内核测试。
- [软件中心配对版](CENTER.md)另验 `go test -count=1 ./internal/control/adapters/center`，Linux 上运行 `go test -count=1 -tags=routepanel_center -run '^TestPanel' ./cmd/routepanel`。安装包检查由 `scripts/merlin/verify.py` 执行。实机前在无外网的临时环境以合成订阅、独立收端和真实 ARMv7 产物按 [ADR 0004](../adr/0004-paired-center.md) 复验。此包不得替换旧访问验证版的鉴权结论。

## 工作顺序

1. 对照唯一基线和该上下文契约。新增功能先写能观察到的行为和反例，修复先复现失败。外部输入在适配器验证，业务不变量由领域保持。
2. 在独立分支实现最小变更，检查差异与触达范围。新检查用临时副本注入对应错误，记录失败位置，恢复原件后再验证通过。禁止弱化断言、吞掉失败或用成功假数据代替真实回执。
3. PR 说明改动、验证、风险和撤回方式。在当前 head 与拟合并树检查成功后，默认由不同模型家族独立复核。确认跨家族无可用额度时，自动改派未参与本次开发的 Codex 新会话。记录改派原因和实际复核者。复核者独立检查代码和证据，不重复评判格式偏好。没有合格复核者或复核中断时保持待审。阻断问题先修复，提交变化后重跑受影响检查并重新独审。
4. 代码合并不授予实机权限。设备凭据、付费、删除用户数据、改动家庭设备和正式发布须按各自授权执行。

## A01 离线反例

在隔离副本加入越层网络依赖、跨域别名导入、未授权 SQL、未归属代码、断线后可再提交、手机取消缺返回、隐式加入第三条订阅、MRS 接受经典规则、把 8 倍换算误写为 1 倍。测试命令退出 1，九类失败均出现。恢复原始输入后四个包通过，退出 0。另在临时副本删除待核对画面和一个必需出口，加入不安全跳转、状态正文互换、错误候选数及白字白底，七项诊断均触发。恢复后通过。此项为作者对照，独立复核和真实设备状态另计。
