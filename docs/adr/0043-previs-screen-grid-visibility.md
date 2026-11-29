# ADR-0043 屏幕栅格可见率（D5，采样非像素）

- 状态：已实施（前端 scene3d 覆盖诊断）
- 日期：2026-11-28
- 关联：ADR-0029（D3 三时刻 AABB 互挡）、ADR-0036（D4 离散扫掠）

## 背景

D3/D4 只给“射线命中数/是否被挡”，作者看不出**主体在画面里被挡住的比例**。
上游 Toonflow 用渲染结果做覆盖判断；本项目的隔离约束下不能声称像素级结论，但可以给出明确的**采样比率**并写清它不是像素。

## 决策

1. 新模块 `previsScreenVisibility.ts`：`probeScreenVisibility(shot, candidate, entries, makeSampler, { grid=8, aspect=1 })`
   - 时间点沿用 D3 的起/中/尾前 `min(1/24, 长/2)`；
   - 用 `THREE.PerspectiveCamera(fov, aspect)` + `Raycaster.setFromCamera` 在 `grid×grid` 的**方格中心** NDC 上投射射线；
   - 对每个主体取当前帧顶点 AABB（`getVertexPosition` + `matrixWorld`），`ray.intersectBox` 求最近命中；
   - 每个主体输出 `samples/hits/visible/blocked/visibleRatio`：`visible` = 该主体是最近命中，`blocked` = 命中但被更近主体挡住；
   - `visibleRatio = hits ? visible/hits : 0`（三舍五入到 3 位）；无命中诚实报 0，不写“无遮挡通过”。
2. 预算与拒绝：`grid` 必须是 2–32 的整数、`grid² ≤ 4096`、`aspect ∈ [0.2,5]`、主体 ≤32 且与候选 `subjects` 顺序一致、主体存在/可见/非泼溅、AABB 非空；
   `finally sampler.stop()` 还原，不写计划、不采用机位。
3. 返回 `{ policy:'screen-grid-aabb-v1', visuallyApproved:false, grid, aspect, frames, caveat:'square-ndc-sampling-not-pixels' }`。
4. UI（`CoveragePanel` 可选 `sampleScreen`）：按钮 `检查候选屏幕栅格可见率（不应用）`，结果行 `候选N屏幕栅格可见率`
   显示栅格、画幅比、各时刻 `主体 可见/命中（比例）`，并固定显示“采样非像素”；沿用 D3/D4 的 pending/generation/revision 门禁。
5. `Scene3DStage` 接线：用当前画幅 `FRAME_VIDEO_SIZES[frameRef]` 的宽高比传入，镜像 D3/D4 的 epoch/计划引用/指纹/事件快照校验，失效抛 `屏幕采样来源已失效`。

## 实际结果

- `previsScreenVisibility.spec.ts` 8/8：16×16 栅格下后景主体 `visibleRatio=0.75`（12/16，被前景挡住 4）、前景 `1`；
  主体移出画面时诚实返回 0 命中；确定性一致、`aspect` 保留、`stop()` 调用；非法 `grid/aspect` 与主体不匹配在采样前拒绝。
- `PrevisFollowupPanels.spec.tsx` 27/27（新增 4 项 D5：完成/失效/忙碌/失败）。
- `previsScreenStage.spec.ts` 2/2：从 `Scene3DStage.tsx` 提取真实内联回调执行，真实共享采样器 + 真实画幅比（1920/1080）、
  3 个时刻、视口还原；忙碌与 epoch 变化在懒加载后拒绝且不采样。
- `vite build frontend` exit 0（`.rscode/d5-build.log`）。

## 首轮失败（如实保留）

- 模块首版把 `subjectsOf` 的结果当成 `id` 数组又当根对象用，`subjectId` 变成 Mesh 对象；改为返回 `{id, root}` 后通过。
- 随后 2 项用例失败：8×8 与 4×4 栅格的方格中心（±0.25 等）根本打不到该尺寸的主体，得到 0 命中。
  这是**采样分辨率与几何的耦合**，不是实现缺陷；改用 16×16 并断言真实比例 0.75。
  这一点也说明：栅格太粗会低估主体，界面上固定显示栅格尺寸是必要的。
- 生产回调用例首轮转译失败 2 次：切片标记先漏掉 `async` 关键字，随后漏掉 `(`。修正标记字符串后通过（产品代码未改）。

## 未实现 / 不声称

- **不是渲染像素**：不做光栅化、不测材质透明度/贴图 alpha/depth prepass、不测阴影或后期。
- 只测主体之间的 AABB 互挡，不测环境/地形/道具对主体的遮挡（那属于 D2 静态射线）。
- 方形 NDC 采样对非 1:1 画幅只是把 `aspect` 传入投影；不补偿栅格各向异性。
- 比例 1 不是视觉通过；未在真实 Stage 目视核对，也无剧情/像素验收。
- 无 schema/存档/后端/提示词变更；未提交推送。