# ADR-0051 像素级主体可见率（D6）

- 日期：2026-11-28
- 状态：已实现；已修正蒙版算法，完成隔离真实 WebGL 数值验证，非剧情/视觉批准

## 决定

`previsPixelVisibility.ts` 的 `probePixelVisibility(shot, candidate, entries, pose, {renderer, scene}, {width, height, seconds})`：

核查发现旧实现红色遍清了深度、又把遮挡物涂成红色，假渲染器无法检出这一缺陷。修正为每主体三遍：

1. 只渲染该主体的红色轮廓，清颜色与深度，读回 `silhouettePixels`；
2. 隐藏该主体，渲染其他主体及非主体网格为黑色遮挡深度；
3. 隐藏所有遮挡物，仅渲染当前主体，清颜色但保留第2遍深度，读回 `visiblePixels`；
4. `blockedPixels = silhouettePixels - visiblePixels`，`visibleRatio = visible / silhouette`；显式输出 `policy: pixel-mask-occlusion-v1`、`caveat: single-sample-depth-mask-not-perceptual-approval`、`visuallyApproved:false`。深度使用双面不透明蒙版，不模拟透明材质。

每主体3遍渲染、2次readback；其他主体参与遮挡。恢复全部绘制节点可见性、background/fog、清屏颜色/透明度及既有渲染状态。旧测试的绿色通道假缓冲改为轮廓/可见红色缓冲，增加真实 WebGL 遮挡几何断言，不能只凭调用次数宣布正确。

预算：单次 ≤ `640×360` 像素、≤32 主体；采样时刻必须落在此镜区间内；候选主体必须与镜头执行角色一致；主体缺失/泼溅/隐藏一律报错。用完恢复 `overrideMaterial`、`autoClear`、主体可见性与调用方的 render target，并释放材质与目标。

## 与 D3/D4/D5 的区别

D3/D4/D5 是**射线/栅格采样**（AABB 或骨姿），本项是**真实光栅化像素**：统计的是渲染出的像素数，而不是射线是否命中包围体。但它仍然是单帧、单采样、不含抗锯齿、材质透明与后处理，因此不等于画面或剧情通过。

## 验证

`previsPixelVisibility.spec.ts` 6 项：合成轮廓/可见像素的比例、测量主体隐藏且其他主体参与遮挡、3遍/主体与2次readback、render target复原、尺寸/时刻/身份/隐藏/缺失拒绝。修正前旧用例的绿色缓冲和深度遍预期不再适用，更新夹具但保留90可见/30遮挡的结果断言。

真实 Chromium/WebGL：256×256，无遮挡6724/6724=1，全挡0/6724=0，半挡5822/6724=0.8659；前后双主体可见率分别0与1。断言清屏颜色0x123456/透明度0.4、background/fog及可见性均恢复。截图 `screenshot-1795859078433.png`，临时夹具 `frontend/.rscode-finish-verification.html`（不入库）。

未验证：真实剧情中多主体表演的感知可见性、透明/特效与后处理；隔离立方体不是小说理解端到端验收。
