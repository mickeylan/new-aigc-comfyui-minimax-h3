# ADR-0052 读取下载目录 + 交付视频帧解码（G6/G7）

- 日期：2026-11-28
- 状态：已修复目录层级与媒体生命周期；真实 Chromium WebM 解码及 OPFS 目录句柄验证通过，原生下载目录对话框未验收

## G6 下载目录

`deliveryDirectoryScan.ts`：`scanDeliveryDirectory(picker)` 只在用户手势后通过 `showDirectoryPicker({mode:'read'})` 拿到目录句柄，只读 `reference-pack.zip / video-delivery.zip / delivery.json` 三个成员（≤64 文件、≤256MiB），再交给既有 `verifyDeliveryZip` 做 STORE/CRC/成员/manifest 校验。缺成员、`delivery.json` 非法、伪造 ZIP 一律记为失败，不按文件名推断。不支持该 API 的浏览器给出明确提示并引导用手动选文件。

## G7 交付视频帧

`webmFrameDecode.ts`：`decodeWebmFrames(blob, seconds, deps)` 用 `<video>` 跳到指定秒、`seeked` 后画到 160px 宽画布，读 `ImageData` 统计平均亮度与非黑像素比；1–8 个去重的有限非负时刻、单事件 4 秒超时（最多160×160画布、输入≤64MiB），失败回报 `decoded:false` 与原因，**不把失败说成通过**。视频超出时长记 0 尺寸样本。没有任何音频通路，报告固定不提音轨。

## 补充契约（本轮用户确认）

- 解压后三成员目录与总 ZIP 是不同输入：目录必须验证两个子 ZIP 的 STORE/CRC 和 manifest，不能拿任一子包当总 ZIP。只有 `verified` 存在且 `failures` 为空才可显示结构校验通过；结构、媒体解码、视觉批准分别报告。
- 目录遍历预算按实际访问的条目计数；超预算明确拒绝，不静默截断。文件大小在读取前检查。
- WebM 必须先注册元数据/错误监听再设置 src；同时间点不等待不会触发的 seeked，而等待可用视频数据。所有请求时刻都成功才置 `decoded:true`，越界/零尺寸/超时不计通过。
- 释放媒体 src、监听器和 Blob URL；帧采样有尺寸/像素预算。亮度检查不是视觉批准，也不代表音频已验证。

## 验证

`deliveryDirectoryScan.spec.ts` 4 项：目录扫描/缺失成员、篡改 ZIP 判失败、视频帧亮度统计与 `seeked` 流程、超时与无画布判未解码。Stage 里新增两个按钮（选择下载目录；解码交付视频帧），标签明确写"会读取你选择的目录/文件"。

## 未完成

目录选择器的原生系统对话框仍需人工选择；已在真实 Chromium 用 OPFS `FileSystemDirectoryHandle` 创建三个隔离交付成员，正常结构通过、损坏 manifest 拒绝，最后递归移除隔离目录。这不是下载目录原生选择器验收。

真实 MediaRecorder VP8 WebM 4132字节、时长1.46775秒：0/0.5/1秒全部解码，平均亮度54/182.38/19.13，红/绿/蓝时序断言成立。截图 `screenshot-1795859078433.png`。新增 `deliveryDirectoryRegression.spec.ts` 7项、`webmFrameDecode.spec.ts` 11项，连原4项通过。旧用例曾对4秒视频第9秒仍期待整体成功，这一错误预期按补充契约改为部分失败，未削弱合法帧与亮度断言。

目录结构校验不等于内层视频全部解码，更不等于视觉批准。音频通路仍不存在。
