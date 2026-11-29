# ADR-0049 跨镜整组搬运（C9）

- 日期：2026-11-28
- 状态：已实现（模块 + 用例 + 面板接线）

## 决定

`performanceCorrection.ts` 新增 `moveExecutionBeatGroupAcrossShots(plan, move, targets)`：

- 把**同一角色连续多段**作为一个整体搬到另一镜：给出 `fromIndex/toIndex`（含）与目标镜内新起点 `start`，组内相对时序与段长保持不变。
- 要求两镜都已有该角色轨道（不自动新建）、源镜至少留一段（不搬空）、目标镜放得下整组、目标镜无重叠；组内与目标镜相邻段的姿态必须已衔接（`to/first.from`、`last.to/next.from`），**工具不重建姿态、不重算根轨迹**。
- 审计记录 `operation: move-beat-group-cross-shot`，含前后两组区间、组大小、理由、两镜剩余段数。

C7 的单段跨镜搬运保持不变；两者不合并，避免把"整组"语义塞进单段参数。

## 验证

`performanceCrossShotGroup.spec.ts` 3 项：整组搬运后两镜区间与端点改写正确、原计划不被就地修改、拒绝搬空/放不下/重叠/姿态不连续/空理由/同镜；`beatsInRect` 跨轨道矩形选择与越界返回空。
