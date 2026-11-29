# ADR-0040 真实 Stage 合批测量：像素差与 CPU/GPU 耗时（F5）

- 状态：已实施（产品按钮 + 可测模块）；真实场景测量由用户执行
- 日期：2026-11-28
- 关联：ADR-0032、ADR-0037（600 网格实测）、ADR-0024 F 行

## 背景

Stage 原有的“测量合批前后draw calls”只比较一个数字，无法说明像素是否变化、CPU 帧时是否变化，
也不提示 GPU 计时是否可用；ADR-0037 已证明大场景像素不是逐字节等价，产品必须把这个事实暴露给使用者。

## 决策

1. 新模块 `staticProxyMeasure.ts`：`measureProxyBenefit({renderer, scene, camera, entries, excluded, proxy, frames=1–10})`
   - 直接渲染 `frames` 帧、再经代理渲染 `frames` 帧，每帧后调用 `gl.finish()`（若存在）再计时，取中位；
   - draw calls 取每帧 `renderer.info.render.calls`（最后一次）；
   - 帧前后各 `readPixels` 一次 RGBA，比较**分量差数量与最大通道差**，不把近似写成相等；
   - 视口为空或超过 400 万像素时抛错（不静默忽略）；`EXT_disjoint_timer_query_webgl2` 只报告“可用但未读取”，不伪造 GPU 毫秒。
2. Stage 按钮改用该模块，信号文本包含：前后 draw calls、网格/代理数、CPU 中位（含 finish）、像素尺寸/差分量/最大差、GPU 计时状态；
   并明确“仅本次机位，不代表帧率或视觉验收”。
3. 不改变渲染设置、阴影分辨率、代理分组规则或存档；测量只读，代理自身在 finally 还原原件。

## GPU 查询补充（F5，本轮）

- 保留同步 CPU/像素测量；新增独立的异步 GPU 查询按钮，不从 CPU 时间换算 GPU 毫秒或帧率。
- 复用 WebGL2 `EXT_disjoint_timer_query_webgl2` 的 `TIME_ELAPSED_EXT` 查询，逐次包围直接/代理绘制，各1–5帧取中位。绘制同步完成、代理当场还原后才等待查询，不能让原对象跨 await 保持隐藏。
- 每次等待有超时；查询 disjoint、已有活动 query、上下文丢失、无扩展、数值非法均明确不可用，不报0ms假成功；finally结束/删除所属query，不动别人的query。场景epoch/指纹及代理身份变化即结果作废。
- Stage用既有操作锁；不写存档、不改渲染设置。实际GPU耗时也不等于屏幕FPS或视觉批准。

## 实际结果

- `staticProxyMeasure.spec.ts` 3/3：8 次渲染/4 次代理、`finish` 调用次数与中位、相同像素为 0 差、不同像素报 2 分量/最大 7；
  空视口、400 万像素、帧数 0/11 拒绝且未读取像素。
- 首轮 1/3 失败：我把 `[0,0,0,255,10,10,10,255]` 与 `[0,0,7,255,10,4,10,255]` 的差异数算成 3（实际 2，索引 2 与 5），改期望后通过；实现未改。
- `vite build frontend` exit 0（`.rscode/f5-build.log`）。

- `staticProxyGpuMeasure.spec.ts` 11/11：真实查询单位/中位数、绘制异常清理、无扩展/已有查询/disjoint/context lost/过期拒绝、超时删除、异步前还原原件、无效结果与参数拒绝。
- Chromium WebGL2实测：隔离400网格GPU中位0.059392→0.064512ms（**此样本变慢**）；真实产品Stage加载64对象隔离v6后点击GPU按钮，中位0.049→0.024ms（UI保留3位，各3帧）。驱动/样本/视口专属，不外推性能收益。证据 `.rscode/gpu-browser-evidence.json`。

## 未实现 / 不声称

- 未在用户真实场景/项目上执行该按钮；不产生“帧率提升”或“像素通过”结论。
- 已读取GPU毫秒；不测屏幕FPS、显存、多机位、动画角色。
- 像素比较基于默认帧缓冲的 RGBA；不覆盖 sRGB 转换细节或跨浏览器/驱动一致性。