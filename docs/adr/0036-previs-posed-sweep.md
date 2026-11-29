# ADR-0036 连续骨姿扫掠（离散采样）

- 状态：已实施（前端 scene3d 预演覆盖诊断）
- 日期：2026-11-28
- 关联：ADR-0029（D3 三时刻离散实际骨姿互挡）、ADR-0024

## 背景

D3 只测起点、中点、尾前一帧三个时刻。若两名主体只在中间很短一段时间互相遮挡（例如交错换位），
三时刻会全部命中 0，界面上却只能提示“0 命中不是无遮挡通过”。需要一种能捕捉短暂遮挡、且仍然可解释的检查。

## 决策

1. 新增 `sweepPosedSubjects(shot, candidates, entries, makeSampler, intervalSeconds = .25)`：
   - 时间点 = 从 `shot.start` 起按 `intervalSeconds` 步进（严格 `< shot.end`）+ 每个动作段起点/终点的镜内绝对秒，
     去重、排序、保留 6 位小数；
   - `intervalSeconds` 限定 0.05–2 秒，越界抛 `扫掠间隔须在0.05–2秒`；
   - 帧数上限 60，超限抛 `扫掠采样超过60帧预算，请放大间隔或拆分镜头；不会截断`（不静默丢帧）；
   - 顶点预算沿用 D3：主体≤32、节点≤2048、顶点≤100000，且 `顶点数 × 采样帧数 ≤ 300000`；超限抛 `主体顶点预算超限或为空`；
   - 每帧重新 `updateWorldMatrix` 后逐顶点 `getVertexPosition` 求 CPU AABB，沿用 D3 的 18 条射线（中心+8 角）与“其他主体 AABB 阻挡”判定；
   - `finally sampler.stop()`，与 D3 一样在采样后还原；不写入计划、不采用机位。
2. 返回 `PosedSweep`：`policy: 'posed-subject-aabb-sweep-v1'`、`visuallyApproved: false`、`intervalSeconds`、
   `sampledFrames`、`blockedFrames`、`firstBlockedSecond`、逐帧 `frames`、
   `continuity: 'discrete-sweep-between-samples-unknown'`。
3. UI（`CoveragePanel`）：新增可选 `sweepPosed` 回调与按钮 `检查候选连续骨姿扫掠（不应用）`；
   结果行 `候选N连续骨姿扫掠` 显示帧数、间隔、命中帧数、首次命中秒（无则“无”），并固定显示“采样之间未知”；
   与 D3 相同的 pending/generation/revision 门禁：进行中禁用、场景或计划变化拒绝、进行中换计划/禁用丢弃结果。
4. `Scene3DStage` 接线 `sweepPosed`：镜像 D3 的 epoch、plan 引用、指纹、事件快照校验，导入后再次校验，失效抛 `骨姿扫掠来源已失效`。

## 实际结果

- `previsPosedSweep.spec.ts` 4/4：三时刻漏检的短暂遮挡能被 0.25 秒扫掠命中；时间点排序/去重且确定性；
  超预算与非法间隔拒绝且 `stop()` 必被调用；无遮挡时 `blockedFrames=0`、`firstBlockedSecond=null`。
- `previsPosedOcclusion.spec.ts` 12/12、`previsPosedStage.spec.ts` 7/7（重构共用 `prepareProbe`/`raysFor` 后 D3 无回退）。
- `PrevisFollowupPanels.spec.tsx` 21/21（D4 UI 新增 5 项：完成/失效/换计划/忙碌/失败）。
- `npm --prefix frontend run build` exit 0。

## 首轮失败（如实保留）

- 首版 spec 直接复用 D3 的 shot 形状但漏了 `actors[].beats`，真实实现抛 `actor.beats is not iterable`（实现正确，fixture 无效）；
- 修正 fixture 后仍有 2 项失败：stub sampler 不动画导致“短暂遮挡”根本不存在，以及无遮挡用例把主体放在机位正前方。
  改为按秒设置骨骼位置的真实动画 stub、并把主体移到侧后方后通过。产品代码未因测试而改。

## 未实现 / 不声称

- 仍是**离散采样**：两个干净采样之间是否有遮挡未知；`continuity` 字段显式写明，不输出“连续无遮挡”结论。
- 不测像素/透明度/材质可见性，不做 GPU 阴影视锥，不插值包围体轨迹。
- 60 帧与 300000 顶点样本预算意味着大场景必须放大间隔或拆分镜头；不自动降采样。
- 不自动采用机位、不写计划、不生成视频。