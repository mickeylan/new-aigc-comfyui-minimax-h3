# ADR-0054 图生 3D 以 TRELLIS.2 为主（吸收 StableGen 流程）

- 日期：2026-12-07
- 状态：模板与入口已实现；隔离 ComfyUI 8197 实测通过；用户 8188 尚未挂载 TRELLIS 权重，生产链路未验收

## 背景

3D 舞台的「AI 图生 3D」固定走 `image_to_3d_hunyuan3d`：八叉树 256、surface net、无贴图，人物粗糙。11/29 曾在隔离 8197 上试 TRELLIS.2 int8，但输入只有 480×480、无重拓扑、只有 512 顶点色，结果碎、脏、无 UV 贴图，未通过目视。

参考 `E:\mickeylan\ai\StableGen`（GPL-3.0 Blender 插件）的 `mesh_gen/trellis2_graph.py`，差距主要在流程而非模型。本仓库为 MIT，**只借鉴流程思路，不复制代码**；图中全部是 ComfyUI 0.47 原生节点。

## 决定

新增系统模板 `image_to_3d_trellis2`，前端「AI 图生 3D」默认用它，混元保留为可选项：

1. **输入**：BiRefNet `RemoveBackground` → `ImageCropToMask` 1024×1024、`pad_factor` 1.0、黑底。TRELLIS 条件编码按 1024 设计，旧实验 480 是粗糙主因之一。
2. **稀疏结构**：`CFGOverride`(0.667–1) → `RescaleCFG` 0.7 → `ModelSamplingSD3` shift 5，euler 12 步 cfg 7.5 → `VaeDecodeStructureTrellis2` 32。
3. **形状**：`CFGOverride`(0.769–1) → `RescaleCFG` 0.5，`Trellis2ShapeStage` 12 步；再 `Trellis2UpsampleStage` 级联到 1024（可选 1536），hr 采样 scheduler `simple`。
4. **后处理**：`RemeshMesh`（512、udf、丢弃 <1% 小碎片）重建表面并去掉内层壳 → `DecimateMesh` midpoint 到目标面数（默认 20 万）。
5. **贴图**：`Trellis2TextureStage` 基于级联后的形状采样（cfg 3.0），`UnwrapMesh` pec 展开，`BakeTextureFromVoxel` 以**减面前的稠密网格**为 `reference_mesh` 烘焙 4096 base color / metallic / roughness，`ApplyTextureToMesh` → `SaveGLB`。细节主要靠贴图承载，不靠面数。

模板只有一个输出节点（`SaveGLB`），因为舞台取任务第一个结果文件当 GLB。

默认权重按用户已下载的 `E:\models\trellis2`：`trellis_2_int8_convrot.safetensors`、`dino_v3_vit_l.safetensors`、`trellis_2_shape_vae_bf16.safetensors`、`trellis_2_texture_vae_bf16.safetensors`；均作为可改参数暴露。

## 不吸收的部分

- 多相机投影贴图、Marigold PBR、动作重定向依赖 Blender/Cycles/bpy，无法搬进 Three.js。
- SkinTokens 自动绑骨此前被叫停，无新授权。
- Qwen Image 2.1、FIBO 2.0 仅限非商用，不引入。

## 实测（隔离 8197，RTX 4070 12GB，`--lowvram`）

同一角色设定图正面裁切，seed 42：成功，端到端 237 秒；GLB 17.3MB，199,570 三角面、158,922 顶点，带 UV 与 2 张贴图（base color、metallic-roughness）。正/侧/背/脸渲染：凤冠、流苏、刺绣、衣摆、手、发型成型，背面有完整长发与衣褶；脸部五官可辨但眼部偏黑、嘴部偏糊。证据 `.rscode/trellis2-sg1-*`（不入库）。

这是几何与贴图质量的技术信号，不是角色身份或剧情验收。

### 多视角投影（StableGen 的核心贴图思路，已产品化）

TRELLIS.2 原生贴图来自体素颜色，脸和刺绣仍偏糊；法线渲染显示几何本身已有五官、手指、刺绣浮雕。StableGen 精细的主因是**把高清图像投影进 UV 贴图**。用原生节点复现：固定正交相机渲染剪影 → 把设定图正/侧/背三视图 BiRefNet 抠图后按剪影 IoU 拟合（正 0.930、侧 0.767、背 0.882）→ `BakeTextureFromViews`（4096、blend_exponent 4、掩膜内缩 9px、未覆盖处保留 TRELLIS 贴图）→ `ApplyTextureToMesh`。结果正面五官、龙纹、腰带、背面长发与下摆金纹接近原图清晰度。证据 `.rscode/trellis2-sg1mv-*`、脚本 `.rscode/trellis2-multiview.cjs`/`trellis2-fit.py`。

限制：依赖有正/侧/背视图的设定图；侧视 IoU 偏低，耳侧有错位。StableGen 用 SDXL/Qwen 按深度图为每个相机生成新视图，本仓库未引入（Qwen 非商用）。

产品化契约：

- 入口：scene3d「AI 生成 → 设定图三视角投影贴图」，只对本会话用 TRELLIS.2 生成、记有 ComfyUI 输出路径与实例端口（`SceneObjectEntry.comfyOutput`）的模型开放。
- 前端纯函数 `multiViewProjection.ts`：相机约定与 ComfyUI `_mesh_view_camera` 一致（正交、fov35、`ortho_half = 距离·tan(fov/2)`，正面 +Z、侧面 −X、背面 −Z，半高为包围盒最大边 ×0.55）；网格取 GLB 自身坐标（忽略场景归一化）；设定图按列占用自动分格（特写与正面相连时从中段最低占用处切开，切不出三格时三等分并要求手调）；剪影 IoU 拟合均匀缩放+平移，侧面额外试镜像。
- `MultiViewProjectionPanel`：分格可手调，对齐预览逐格显示 IoU（低于 0.7 警告）；设定图、分格、拟合任一变化都会作废人工确认；未确认不能提交。
- 模板 `mesh_multiview_projection`：`Load3DAdvanced` 读 `"<subfolder>/<file> [output]"` → 三台 `CreateCameraInfo` → `BatchCameras`；BiRefNet 掩膜 × 网格剪影（`RenderMesh` 掩膜）→ `GrowMask` 内缩 → `BakeTextureFromViews` → 保留原金属/粗糙度 → 单一 `SaveGLB`。任务以 `_force_port` 固定到源 GLB 所在实例（输出目录不跨实例）。
- 结果作为新对象加入场景并摆在原模型旁，原模型不改。
- 实测（隔离 8197，同一 sg1 GLB 与设定图，跑产品 TS 拟合 + 按 RenderWorkflow 规则渲染的产品模板）：自动分格 正 x477 w373 / 侧 x891 w212 / 背 x1168 w333；IoU 正 0.9315、侧 0.7733、背 0.8799；烘焙 19 秒，输出 1 个 GLB（19.9MB）。渲染目视：正面五官、龙纹，背面长发与金纹清晰；侧脸、耳侧仍有错位，发饰流苏贴到了白色背景色。用户 ComfyUI 8189（RTX 4070 12GB，`--lowvram`）直连实测：按 RenderWorkflow 规则渲染的 `image_to_3d_trellis2`（seed 42，设定图正面格）100 秒成功，单一 GLB 17.9MB、198,515 面，运行中显存最低剩约 4.3GB；产品 TS 拟合 IoU 正 0.9275、侧 0.772、背 0.8747；`mesh_multiview_projection` 12 秒成功，仅节点 28 输出 GLB 20.7MB。目视：正面脸、龙纹、背面金纹明显清晰；面部左缘有一道接缝，发冠两侧与流苏仍是 TRELLIS 原贴图。尚未经 18000 后端端到端运行。

## 风险与剩余边界

- 用户 8188 目前没有 TRELLIS 权重，也只有 `dino_v3_vit_h`。用户将自行把权重复制进 ComfyUI 的 `models` 目录（`diffusion_models`、`clip_vision`、`vae`）；复制前模板任务会因缺权重失败。新模板需后端重启后才会同步进数据库。
- 12GB 显存与 8188 其他任务可能争抢；1536 级联与 8192 贴图更吃显存。
- 前端对 TRELLIS.2 任务等待 25 分钟（混元仍为 10 分钟）；首次加载权重会更慢。
- DINOv3、TRELLIS.2 权重各有许可，商用前需核对。
