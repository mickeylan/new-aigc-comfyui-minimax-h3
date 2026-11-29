# ADR-0037 静态代理大场景实测：draw calls 与像素差

- 状态：已实测（合成 600 网格，真实 WebGL2）
- 日期：2026-11-28
- 关联：ADR-0032（静态代理阴影等价）、ADR-0024 P2-F

## 背景

F1–F3 只证明“分组键包含 `castShadow/receiveShadow/layers/renderOrder`”和“代理对象复制这些标志”。
产品里的“测量合批前后draw calls”按钮只在当前真实 Stage 机位采样一次，没有大场景、没有帧时、没有像素比较。
P2-F 要求给出真实 Stage 级别的收益与像素等价证据，本轮先做可复现的大场景 WebGL 测量。

## 方法

隔离夹具 `frontend/.rscode-f4-gpu.html`（Vite dev，产品模块 `createStaticSceneProxy`）：

- 640×360、`PCFShadowMap`、1024² 阴影贴图、一盏平行光 + 环境光、一块接收阴影的地面；
- 600 个共享几何与共享材质的立方体（全部 `castShadow=receiveShadow=true`），一个机位；
- 直接渲染与代理渲染各测：`renderer.info.render.calls`（单帧、先 `info.reset()`）、20 帧 CPU 中位帧时（含 `getContext().finish()` 同步）、
  渲染到 640×360 `WebGLRenderTarget` 后的 RGBA 字节哈希与逐字节差；
- 探测 `EXT_disjoint_timer_query_webgl2` 是否可用（可用不等于已测 GPU 毫秒）。

## 实际结果

| 指标 | 直接 | 代理 | 说明 |
| --- | --- | --- | --- |
| draw calls | 1201 | 3 | 600 阴影 + 601 颜色 → 1 阴影 + 1 颜色代理 + 地面 |
| CPU 中位帧时 | 1.0 ms | 0.7 ms | 含 `finish()` 同步，不代表 rAF 帧率 |
| 像素哈希 | 3469815856 | 1062489746 | **不相等** |
| 逐字节差 | — | 3 / 921600 分量 | 最大通道差 7/255 |

代理对象：`batchedMeshes=600`、`proxyCount=1`。GPU 计时扩展存在，但本轮**未**读取 GPU 毫秒（只有 CPU 帧时）。

## 结论与修正

- 大场景下 draw calls 降到 0.25%（1201→3），CPU 提交时间小幅下降；这与 ADR-0032 的“静态代理保留阴影标志”一致。
- **但像素不是逐字节等价**：3 个分量、最大差 7，说明“阴影像素等价”不能写成通过。
  ADR-0032 的单测只覆盖分组/复制，不覆盖 GPU 光栅化；本文纠正其对外措辞：应表述为“标志与分组等价，像素近似但非逐字节一致”。
- 真实产品 Stage 仍未做：未在用户的真实场景/多机位/角色动画下测量，也未测 GPU 毫秒、帧率或显存。

## 首轮失败（如实保留）

1. 夹具最初用 `new MeshStandardMaterial` 逐网格创建 → 600 个不同材质，合批组全为 1 个网格，`batchedMeshes=0`；改为共享材质后正常。
2. 首次读 calls 未 `renderer.info.reset()`，代理读数被上一次渲染累加（1802 而非 3）。修夹具后复测。
3. 夹具从 `/node_modules/three/build/three.module.js` 直接导入 three，而产品模块经 Vite 解析到预打包实例，
   导致 `onBeforeRender === Object3D.prototype.onBeforeRender` 恒为 false，全部网格被判“自定义钩子”而排除；
   改为 `import * as THREE from 'three'` 后 `batchedMeshes=600`。这是夹具的模块实例问题，不是产品缺陷。
4. `sweepPosed` 相关无关：本轮另见 ADR-0036。

## 未实现 / 不声称

- 不声称真实 Stage 已获得帧率收益，也不声称像素等价通过；真实场景测量仍需单独执行并记录机位、分辨率、GPU。
- 未测 GPU 毫秒（扩展存在但未接入）、未测显存、未测多机位、未测角色/蒙皮网格（代理本就排除动态对象）。
- 本轮未修改产品代码；仅新增隔离夹具（不入库）。