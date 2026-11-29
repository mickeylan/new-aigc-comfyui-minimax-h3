# ADR-0041 已下载交付 ZIP 的磁盘回读校验（G4）

- 状态：已实施（产品文件选择 + 可测校验模块）
- 日期：2026-11-28
- 关联：ADR-0024 G1–G3、`zip.ts` STORE 打包

## 背景

G3 在隔离夹具里验证了总 ZIP 的结构与内嵌 WebM，但产品里没有“把下载到磁盘的 ZIP 再读回来”的路径；
用户只知道点击了下载，无法在应用内确认文件完整、成员齐全、CRC 正确。G 行的“Stage 完整点击下载与磁盘回读”缺后半段。

## 决策

1. `zip.ts` 新增 `readStoreZip(bytes, limits)`：只读自家 STORE ZIP。
   - 校验 EOCD（允许尾部注释窗口 65557 字节）、分卷标志、条目数（1–4096）、中央目录边界；
   - 每条校验本地头、非加密、`method===0`、压缩大小=原始大小（拒绝 zip64）、名称非空且不重复、数据不越界；
   - 逐条重算 CRC32，必须与中央目录一致，否则抛 `ZIP条目校验失败：<name>`；
   - 总大小上限 256MiB；任何失败都不返回部分条目。
2. `deliveryZipVerify.ts`：要求成员 `reference-pack.zip`、`video-delivery.zip`、`delivery.json`；
   `delivery.json` 必须是 JSON 对象；返回字节数、条目名与 manifest，不解释镜头内容。
3. Stage 在导出按钮旁新增文件输入 `校验交付ZIP文件`：本地选择下载的 ZIP（≤256MiB），
   经 `verifyDeliveryZip` 后显示“校验通过：N 项/字节；含三成员；**未解码内层 PNG/WebM，无音频**”，失败显示具体原因；
   只读，不上传、不入库、不写存档。

## 实际结果

- `zipRead.spec.ts` 4/4：自家 STORE ZIP 往返（名称/内容）；篡改数据字节触发 CRC 失败；截断/缺 EOCD/压缩/加密拒绝；
  条目数上限与总大小上限拒绝。
- `deliveryZipVerify.spec.ts` 4/4：三成员校验与 manifest；缺成员指名拒绝；manifest 非法 JSON 拒绝；CRC 篡改拒绝且不声称解码内层媒体。
- 首轮 2 处失败均为我写错断言：截断末尾 10 字节会先命中“缺 EOCD”而非“数据越界”；10 字节输入才命中“过短”。改正用例，实现未改。
- `vite build frontend` exit 0（`.rscode/g-verify-build.log`）。
- README 级边界：本项实现的是“用户选中已下载文件后的读回校验”，**不是自动读取浏览器下载目录**。

## 未实现 / 不声称

- 不自动定位下载目录、不监听下载完成；必须由用户选择文件。
- 不解码内层 PNG/WebM、不逐帧校验、不验证画面或剧情；不提供音频（无音轨）。
- 不支持压缩 ZIP / zip64 / 加密 ZIP；其他工具重打包的非 STORE ZIP 会被明确拒绝。
- 未在真实浏览器对真实下载文件执行端到端点击→选择→校验；隔离真实 Chromium 仅验证 `File.arrayBuffer()` + 校验模块：
  377 字节的三成员 ZIP 经真实 File 读回得到 3 项与 `{"version":1,"shots":2}`；篡改 `reference-pack.zip` 数据字节被拒为
  `ZIP条目校验失败：reference-pack.zip`（`.rscode-g-verify.html`，未入库）。