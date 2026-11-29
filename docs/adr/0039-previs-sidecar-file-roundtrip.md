# ADR-0039 事件旁档真实浏览器文件往返（E10）

- 状态：已实施并隔离浏览器验证（旁档文件路径，非场景 v6/v7 存档）
- 日期：2026-11-28
- 关联：ADR-0024 E2、ADR-0034（旁档导入预览）、ADR-0035（可选 id/dependsOn）

## 背景

E2 已有“导出旁档 JSON → 文本域粘贴 → 预览 → 确认替换”的完整契约，但浏览器里没有真正的**文件**往返：
作者要先复制下载内容再粘贴；也没有覆盖 `File`/`Blob` 尺寸与读取失败路径。E 行“浏览器完整存档往返”因此只完成一半。

## 决策

1. `PrevisEventsPanel` 在旁档区域新增 `<input type="file" accept="application/json,.json" aria-label="旁档JSON文件">`：
   - 读取前先按 `file.size > 131072` 拒绝（128KiB，与解析上限一致），不读入内存；
   - 使用浏览器原生 `file.text()`，再走同一个 `parseEventSidecar(text, sidecarSource())`；
   - 成功仅设置**导入预览草稿**（与粘贴路径同一状态），不自动 `write`；
   - 失败（超限、读取异常、来源不一致、JSON 非法）清空草稿并显示错误；
   - 选择后清空 `input.value`，允许再次选择同一文件。
2. 下载路径不变：`serializeEventSidecar` → `Blob` → `<a download="previs-events.json">`，10 秒后撤销对象 URL。
3. 确认替换仍要求来源与当前事件快照同时未变（既有断言不变）。
4. 不改场景 v6/v7 存档 schema：旁档仍是独立 JSON；事件不随场景存档保存。

## 实际结果

- `PrevisFollowupPanels.spec.tsx` 23/23（新增 2 项）：真实 `File` 经 `input[type=file]` 只产生预览、不写；
  确认后 `write` 收到 1 个事件；来源不匹配与 131073 字节文件都被拒绝且不写。
- **隔离真实浏览器**（`frontend/.rscode-e-roundtrip.html`，Vite + 真实 React 面板，Chromium）：
  - 面板追加 1 个火事件（全片 0.5–1.5 秒）；
  - 点击“下载当前事件旁档JSON”，真实代码路径生成 Blob：**462 字节**、文件名 `previs-events.json`、含 `previs-event-sidecar` 头；
  - 用该 Blob 文本构造真实 `File`，经 `DataTransfer` 赋给文件输入并触发 `change`；
  - 面板显示“待确认整体替换：1事件”，确认后事件 JSON 与下载内容 `events` **逐字节相等**（`ROUNDTRIP_EQUAL=true`）；
  - 用另一个来源调用 `parseEventSidecar` 被拒绝：`事件旁档与当前场景/镜头表不一致，拒绝猜配`。
  - 证据：`.rscode/e-roundtrip-evidence.json`；夹具未入库。下载的 `anchor.click()` 在夹具中被拦截记录（未落盘），因此这**不是磁盘下载回读**。

## 未实现 / 不声称

- 不覆盖真实磁盘下载目录读取；不覆盖浏览器取消/网络中断（本地 Blob，无网络）。
- 不覆盖场景 v6/v7 存档整体往返（场景资产、机位、镜头表）；旁档独立于场景存档。
- 不覆盖多文件、恢复撤销、跨浏览器/移动端文件选择器差异。
- 没有音频、没有模型调用；未提交推送。