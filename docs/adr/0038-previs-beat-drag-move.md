# ADR-0038 镜内动作段自由拖动移动（C4）

- 状态：已实施（前端 scene3d 逐段动作纠正）
- 日期：2026-11-28
- 关联：ADR-0024 C1/C2/C3、ADR-0033（源区间与速率）

## 背景

C1–C3 已能在镜内时间轴上点选、缩放吸附、调整相接静止段分界、只读播放头定位、改源区间与速率，
但动作段本身不能在镜内移动；作者只能改数字或重建动作段。路线表 C 行的“拖移”因此一直是缺口。

## 决策

### 数据契约 `moveExecutionBeat`

`performanceCorrection.ts` 新增 `ExecutionBeatMove = { shotId, targetId, beatIndex, start, reason }`：

- 只改所选段的 `start/end`，**时长不变**（`end = start + 原时长`）；
- 片段、`sourceIndex`、`timing`（入点/速率）、根轨迹 `from/to`、`yaw`、机位与接触定义都不改；
- 新区间必须完整落在 `0–(shot.end-shot.start)` 内；
- 不得越过/重叠前一段或后一段（允许恰好相接），保持段序与索引稳定；
- 起点必须真实改变（>1e-6 秒）；理由 1–1000 字；
- 追加审计 `kind:'manual-performance-correction'`、`operation:'move-beat'`，含 `previousStart/previousEnd/start/end`、片段、`timing`（若有）、来源指纹，沿用 128 条上限；
- 输入计划不被修改，返回值重新走 `validateScriptShotPlan` + `assertScriptShotMotionTargets`。

### UI

`PerformanceCorrectionPanel` 新增可选 `onMove`：

- 复选框“移动所选动作段（拖动条块，时长与片段不变）”，仅在已选段、可用、且未处于替换/拆段/分界/源区间模式时可用；
- 选中条块在移动模式下可指针拖动（`pointerdown/move/up`，按轨道像素宽度换算秒），并按既有吸附选择（无/0.1 秒/动作边界）钳制在镜内；
- 同时提供 `拖动移动动作段` 滑杆与 `移动起点秒` 数字输入（键盘/无障碍路径），不依赖指针；
- 显示待暂存起止与原文，未确认前不改计划；`暂存动作段移动` 调用 `onMove`；
- 理由未填、越界、未改变或越过相邻段时按钮禁用，后端契约仍独立拒绝。

`SetTemplatePanel` 接线 `onMove`：重新校验场景/镜头表状态，调用 `moveExecutionBeat` 后仅暂存草稿，标记未确认，不应用到场景、不播放、不写存档。

## 实际结果

- `performanceMoveBeat.spec.ts` 12/12：移动并保留时长/片段/根端点/其他演员；恰好相接允许、重叠与越序拒绝；
  镜外/未改变/NaN 拒绝且不改输入；缺镜头/角色/非整数索引/空理由/超长理由拒绝；带 `timing` 的段移动后保留源窗口并写入审计。
- `PerformanceTimeline.spec.tsx` 26/26（新增 3 项）：`onMove` 精确收到 `{start, reason}` 且原计划与 `onStage` 不变、无网络；
  无理由/越过后段/负起点时按钮禁用；宿主未提供 `onMove` 时不渲染入口，忙碌时禁用。
- `vite build frontend` exit 0（`.rscode/c4-build.log`）。

## 首轮失败（如实保留）

- 新 UI 用例首轮 3/3 失败：移动测试的夹具让相邻两段位置不同（`to` 与下一段 `from` 不一致），触发真实的镜内执行校验
  “镜内执行配置无效”；另两例同样受该夹具影响。把两段放在同一位置后通过。产品代码未因测试改动。
- `moveExecutionBeat` 单测首轮 1/12 失败：我把“前一段重叠”的用例起点写成 1.5（实际不与 [0,1] 重叠），
  改为 0.5 后通过；实现未改。

## 未实现 / 不声称

- 不是多轨自由编排：不支持横向缩放后拖动分组、跨镜移动、段序重排、自动补间、波纹删除或吸附到对白；
- 不重算根轨迹：`from/to` 保持原值，移动后路径在时间上整体平移，接触是否成立仍由生产采样器/几何预检决定；
- 拖动只预演待暂存值，不实时播放，不做像素或剧情验收；
- 未做产品 Stage 内目视拖动验收（仅隔离组件/真实浏览器旁档夹具，见 ADR-0039）。