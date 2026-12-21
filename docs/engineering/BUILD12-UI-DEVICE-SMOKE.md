# build12 真机烟测（2026-12-21 08:50–09:05 PST）— 部分

基准 main `e4ee5e5`；build12 `2668288` B，sha256 `2a74cb29d4cd3d6c105065c3e3226654e08f998abcecfbe3adf8401f9ef50aaf`。

## 结果

1. 卸载 build11（新代码保留 /tmp engine）→ syslow → 上传 build12 → `ks_tar_install` 0:50:21 成功（0.4.0 已安装）。
2. 页面 `textContent` 验证新 UI：`默认 DNS`/`上游 DNS`/`尊重规则` 存在（build12 中文 DNS 标签生效）；订阅池页 `来源 sub · 订阅 池 pool` 出现（A7 成员）；六导航正常。
3. **未完成**：点「启动服务」多次（page.click/evaluate toggle/重新核对后重试）后页面进入 `待核对`，再「重新核对状态」回 `已配对 / 内核已停止`。events 自 08:16:51 后无新条目，未观察到 `engine_memory` 或其它结果码；未能源因在 build12 复验 engine_memory 新文案。
   - 不是 JS 语法/单测回归：build12 的 center.test / verify 均通过；build11 同一路径已证。可能属于安装后的启动请求/等待状态异常，**未查明**。
4. 收尾：`r7restore` → overcommit=2、user_reserve=15459、nvram 原值；页面停回 内核已停止 / 版本 6。

## 待办（下一轮）

- 排查 build12 上「启动服务」多次返回待核对（build11 相同操作可成功）：看 `/_api/` 结果体/操作回报、旧「working」状态是否卡住、或安装后的首次 start 是否要等更久。
- 暂不把 engine_memory 新文案列为真机已证。
