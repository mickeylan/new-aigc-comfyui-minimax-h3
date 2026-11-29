# ADR-0045 交付包内层媒体解码（G5）

- 状态：已实施（前端 scene3d 交付校验）
- 日期：2026-11-28
- 关联：ADR-0041（G4 已下载 ZIP 读回校验）、ADR-0018/G3（单总 ZIP 组合）

## 背景

G4 只证明了"外层 ZIP 的 CRC 与成员清单正确"，`reference-pack.zip` 里的 PNG 是否真能解码完全没查；
界面文案也明确写着"未解码内层PNG/WebM"。作者拿到一个坏图交付包时，校验会显示"通过"。

## 决策

`verifyDeliveryZip(bytes, { decoder? })` 改为异步，并在 G4 之上加一层：

1. 内层清单：把 `reference-pack.zip` 当 STORE ZIP 再读一层（`readStoreZip`），条目名以 `reference-pack.zip/` 前缀报告；
   解析失败不吞掉，输出 `nested` 说明"参考子包不是有效的STORE ZIP，未解码内层媒体"。
2. 媒体识别：只认 `.png` / `.webm` 后缀，最多 8 项、单文件 ≤64MiB；超限记"文件过大，未解码"。
3. PNG：用 `createImageBitmap(new Blob([bytes], {type:'image/png'}))` 取真实宽高，成功后 `close()` 释放；
   尺寸非有限值或 ≤0 记"解码尺寸无效"；抛错记"解码失败：<原因>"。**解码失败绝不记为通过**。
4. WebM：只核对字节长度，明确写"视频只核对字节长度，未解码帧；无音频通路"。**不解码帧、不探测音轨。**
5. 解码器可注入（`decoder`）：传 `null` 表示"当前运行时不可用"（此时 PNG 项记 `decoded:false` + 提示），
   不传则回退到 `globalThis.createImageBitmap`。
6. 返回 `{ ...G4字段, media, mediaDecoded, audio:'none', nested? }`；`audio` 固定 `'none'`，不给"有音轨"留口径。
7. UI（`Scene3DStage` 的"校验已下载的交付ZIP"）改为 `await`，结果行显示内层媒体项数、成功解码数与各项 `宽×高`，
   未解码项逐条给出原因；仍只读本地文件、不入库、不联网。

## 实际结果

- `deliveryZipVerify.spec.ts` 8/8（原 4 项按异步 API 更新，新增 4 项）：
  内层 `shot-01.png` 经注入解码器得 `640×360` 且 blob 为 `image/png`、`close()` 被调；
  一个尺寸非法的 PNG 记 `decoded:false` 且另一张仍成功（`mediaDecoded=1`）；
  解码器抛错时透出 `libpng: broken` 且不通过；无解码器时提示 `createImageBitmap` 不可用；
  参考子包不是 ZIP 时给 `nested` 且 `media` 为空；无 `decoder` 参数时回退全局 `createImageBitmap`；
  webm 只报字节数 + "无音频通路"，`audio==='none'`。
- 全量 Vitest exit 0（104 文件 / 1112 项），`vite build frontend` exit 0（`.rscode/g5-build.log`）。

## 首轮失败（如实保留）

- 新增"损坏 PNG"用例首轮失败：我的桩让 `good.png`（size 9）返回 `2×2` 成功，却在断言里写成"两项都未解码"。
  属用例期望写错，改为 `[bad:false, good:true]`、`mediaDecoded=1` 后通过；产品未改。

## 未实现 / 不声称

- 只解 PNG 尺寸：**不做像素内容校验**，不比对渲染结果，不判断参考图是否与镜头对得上。
- WebM 不解码帧、不读时长/帧率/码率，不探测或声称音轨；本项目**没有音频通路**。
- 递归只下一层（`reference-pack.zip`），更深的嵌套仅停在清单。
- 未在真实浏览器对真实交付包做目视验收；`createImageBitmap` 的真实行为只由注入桩与既有 G4 浏览器夹具间接覆盖。
- 无 schema/存档/后端/提示词变更；未提交推送。