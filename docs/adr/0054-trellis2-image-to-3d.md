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
3. **形状**：`CFGOverride`(0.769–1) → `RescaleCFG` 0.5，`Trellis2ShapeStage` 12 步；再 `Trellis2UpsampleStage` 级联到 1024（默认；可选 1536，实测脸更差、不推荐，见下文），hr 采样 scheduler `simple`。
4. **后处理**：`RemeshMesh`（512、udf、丢弃 <1% 小碎片）重建表面并去掉内层壳 → `DecimateMesh` midpoint 到目标面数（默认 20 万）。
5. **贴图**：`Trellis2TextureStage` 基于级联后的形状采样（cfg 3.0），`UnwrapMesh` pec 展开，`BakeTextureFromVoxel` 以**减面前的稠密网格**为 `reference_mesh` 烘焙 4096 base color / metallic / roughness，`ApplyTextureToMesh` → `SaveGLB`。细节主要靠贴图承载，不靠面数。另用 `BakeNormalMapFromMesh`（低模 = `UnwrapMesh` 输出，高模 = `RemeshMesh` 重拓扑后、减面前的网格，`cage_distance` 0.05，忽略背面）烘焙切线空间法线贴图（`normal_map_size` 默认 2048）接到 `ApplyTextureToMesh.normal_map`，GLB 随之带 NORMAL/TANGENT 与 `normalTexture`，把减面丢掉的几何起伏放回贴图（借鉴 StableGen `bake_pbr` 的法线烘焙思路）。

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
- 镜像侧面（可选，默认关）：面板勾选「镜像侧面」并显示「仅适合左右对称的服饰」警告，切换会作废人工确认。开启后提交 `mirror_side=1` 与 `mirror_x/y/z`（侧面相机关于包围盒中心的 X 镜像，`mirrorCameraParams`）。模板始终有第四台 +X 相机：图像是侧面 `LoadImage` 经 `ImageFlip` 水平翻转（不新增上传、不生成新视图），剪影来自第四个 `RenderMesh`；每视图开关掩膜（`SolidMask` 1,1,1,`mirror_side` → `BatchMasksNode`）与剪影×前景掩膜相乘，关闭时第四视图掩膜全零、不参与烘焙。仍只有一个 `SaveGLB`。源 GLB 的法线贴图经 `MeshTextureToImage` 输出 4 原样接回 `ApplyTextureToMesh.normal_map`，投影只换 base color。
- 实测（隔离 8197，同一 sg1 GLB 与设定图，跑产品 TS 拟合 + 按 RenderWorkflow 规则渲染的产品模板）：自动分格 正 x477 w373 / 侧 x891 w212 / 背 x1168 w333；IoU 正 0.9315、侧 0.7733、背 0.8799；烘焙 19 秒，输出 1 个 GLB（19.9MB）。渲染目视：正面五官、龙纹，背面长发与金纹清晰；侧脸、耳侧仍有错位，发饰流苏贴到了白色背景色。用户 ComfyUI 8189（RTX 4070 12GB，`--lowvram`）直连实测：按 RenderWorkflow 规则渲染的 `image_to_3d_trellis2`（seed 42，设定图正面格）100 秒成功，单一 GLB 17.9MB、198,515 面，运行中显存最低剩约 4.3GB；产品 TS 拟合 IoU 正 0.9275、侧 0.772、背 0.8747；`mesh_multiview_projection` 12 秒成功，仅节点 28 输出 GLB 20.7MB。目视：正面脸、龙纹、背面金纹明显清晰；面部左缘有一道接缝，发冠两侧与流苏仍是 TRELLIS 原贴图。18000 后端端到端实测（实例 1 = 8188，`--lowvram`；按 Scene3DStage 同口径调用 `/api/upload` → `/api/tasks` → 轮询 → `/api/output`）：`image_to_3d_trellis2` 92 秒成功，GLB 17.9MB、197,831 面，结果在 port 8188 的 `3d/<task>_00001_.glb [output]`；产品拟合 IoU 正 0.9313、侧 0.7532、背 0.8643；`mesh_multiview_projection` 带 `_force_port: 8188` 16 秒成功，GLB 20.6MB。目视同上，另见脸颊与额头有几道深色细线（疑为设定图发丝投到脸上）。浏览器 UI 点击流程未实测。
- 侧面重影（侧视多一只眼）：在 8188 上分别只用正面、只用侧面烘焙对比后确认，是侧面视图自己造成的。设定图的头身比和 TRELLIS 网格不同，全身拟合被袍子带偏后，侧面图的头部偏前、偏大（只看头部带时 IoU 0.689；单独拟合后最优解为缩放 0.875、下移 20px，IoU 0.861），侧脸五官落到了面颊上，和正面投过来的眼睛叠在一起。修复办法：`fitHead` 在全身摆放附近只按剪影顶端 16% 的头部带重新拟合，提升不少于 0.05 才采用；合成时头部带用这个头部摆放，往下 40px 羽化过渡回全身摆放；对齐预览也按同一规则逐行画，并在格下显示「头部单独对齐 a→b」。同一 GLB 重新经 18000 实测：头部 侧 0.71→0.876、背 0.67→0.739，正面没有启用；烘焙 12 秒成功。目视侧视重影消失；面部左缘接缝和脸上的深色细线仍在。
- 法线贴图实测（用户 8188 直连，按 RenderWorkflow 规则渲染新模板，seed 42，同一参考图）：74 秒成功，运行中显存最低剩 3211MB；单一 GLB 28.2MB（原 17.9MB）、198,473 面，属性 POSITION/TEXCOORD_0/NORMAL/TANGENT，材质带 `normalTexture`，共 3 张贴图。法线贴图图集以 (0.5,0.5,1) 淡蓝为主，夹杂大量高频细节/噪点。ComfyUI `RenderMesh` 不读法线贴图，Three.js 中的明暗效果尚未目视验证；旧 GLB 无 NORMAL 时舞台按平直着色，新 GLB 改为平滑法线+法线贴图，观感变化需在舞台里确认。
- 镜像侧面实测（8188 直连，同一 18000 端到端 GLB 与已对齐三视图，`mirror_side` 0/1 各一次）：各 11 秒成功、显存最低剩 8802MB、各 1 个 GLB。从 +X 渲染：关闭时右侧仍是 TRELLIS 原贴图（肩饰、衣褶偏糊）；开启后右侧肩饰金纹、袖缘卷草纹、手与侧脸接近设定图清晰度。右侧脸部特写仍有面颊一道深色接缝、发饰流苏轮廓带深色描边（与左侧同类问题）。−X 渲染两次结果字节不同，单图目视未见重影，未做像素级比较。设定图本身右侧的不对称细节会被复制——这正是默认关闭并警告的原因。
- 18000 重启后产品链路实测（用户重启，模板 37/38 已同步新输入；与 Scene3DStage 同口径 `/api/upload` → `/api/tasks` → 轮询 → `/api/output`）：`mesh_multiview_projection` 带 `mirror_side=1` 与镜像相机参数、`_force_port` 8188，14 秒成功，GLB 21.0MB；`image_to_3d_trellis2` 74 秒成功（实例 1 = 8188），GLB 27.7MB、199,300 面，带 NORMAL/TANGENT 与 `normalTexture`。当时投影模板输出只有 POSITION/TEXCOORD_0、丢了源 GLB 的法线贴图，因此补接 `normal_map`；补接后在 8188 直连用这个带法线的 GLB 烘焙，13 秒成功，输出带 NORMAL/TANGENT 与 `normalTexture`（视图沿用旧对齐，只验属性不验对齐）。这一补接需要 18000 再重启一次才生效。
- 18000 第二次重启后（模板 38 已带 `normal_map` 接线）：拟合 IoU 正 0.9247 / 侧 0.7109 / 背 0.8731，头部带 0.7991 / 0.8235 / 0.7218；投影任务 `20261208-211330-eadde3bfc0c5`（`mirror_side` 0）14 秒成功，31.0MB，输出保留 NORMAL/TANGENT 与 `normalTexture`。
- 法线贴图 Three.js 目视（舞台同款灯光，同一 GLB 左关右开法线贴图，`frontend/.rscode-normal-view.html`）：高模用 `VaeDecodeShapeTrellis` 稠密网格时，全身远景差别不大，但脸、下巴、颈部、头发出现密集黑色噪点，明显劣于不开法线贴图。8188 同 seed 42、同上游缓存只换 `high_poly` 做对照：改用 `RemeshMesh` 输出（86 秒，显存最低剩 5175MB，198,441 面）后噪点消失，脸颈平滑，头发与冠饰多出细微起伏；再换回稠密网格（仅重跑烘焙节点，5 秒）噪点复现。判断稠密解码网格含内壳/碎片，烘焙射线命中错误表面；因此模板高模改为 `RemeshMesh` 输出。法线贴图带来的增益有限（主要在发丝、冠饰），脸部接缝与额头暗纹不受其影响。此改动需要用户重启 18000 才进入产品路径。
- 18000 第三次重启后（用户重启，模板 37 的 `high_poly` 已是 `["22",0]`）产品链路全程：`image_to_3d_trellis2` 任务 `20261208-213248-1bdfc8cb5879`（随机 seed 979516416）84 秒成功，实例 1 = 8188，GLB 29.5MB、198,368 面；拟合 IoU 正 0.9252 / 侧 0.7302 / 背 0.8678，头部带正 0.821 / 侧 0.8375，背面未启用头部带；`mesh_multiview_projection` 任务 `20261208-213428-f465fa4c4035`（`mirror_side` 0）16 秒成功，GLB 32.4MB，保留 NORMAL/TANGENT 与 `normalTexture`。Three.js 目视：法线贴图不再产生脸颈黑点，全身观感与关闭时几乎一致；右颊从嘴角到耳侧的一道弧形细线在开启法线贴图后更明显（关闭时只是浅色细痕），判断是几何本身贴在脸上的一缕发丝/褶皱被法线放大，与投影接缝、额头暗纹同属待调问题，调参需用户批准。
- 脸部接缝/暗块调参（用户批准"继续"后做；8188 直连，同一 18000 GLB `20261208-213248-1bdfc8cb5879` 与同一组对齐视图，只改投影参数，从烘焙结果直接渲正面、左右 3/4、左侧脸部特写，脚本 `.rscode/e2e-18000-tune.cjs`，证据 `.rscode/e2e-18000/remesh18000/tune/sheet1-4.png`）：默认（`mask_grow` −4、`blend_exponent` 4）、`mask_grow` −12、`blend_exponent` 8 / 2 / 1 五组脸部观感几乎相同，接缝与暗块位置不变；`fill_unseen` 打开后冠饰侧翼与流苏变成大片白色，更差。逐视图隔离（只留正面 / 只留侧面）显示：两颊下缘、下颌两侧的深色碎块在只用正面时仍在，位置正对 TRELLIS 网格自带的耳坠几何（源模型原贴图渲染里是贴在脸颊旁的棕色块）——设定图在这些位置是头发/脸缘，投影把黑发色贴到了耳坠几何上；左侧脸的浅色分界是侧视图掠射角处按 `ramp` 回退到 TRELLIS 原贴图（粉色腮红）造成的色差。结论：现有可调参数无法消除，根因是网格几何（耳坠、脸宽）与设定图不一致以及 TRELLIS 原贴图色差，不改默认值。可行方向需另行决策：生成时减少头饰/耳坠几何（换参考图或参数）、引入不依赖非原生节点的色彩对齐、或在面板加"仅正面投影脸部"的掩膜编辑。
- 排除区（用户选方向 1、2 后实现）：面板新增「脸部只用正面」（实现时默认开，实测后按用户决定改为默认关）与「涂抹排除」。前者用 `sideFaceExclusion` 取侧面剪影头部带（`HEAD_BAND`）朝脸（+Z，画面右侧）的一半；后者在任一视图的对齐预览上按住拖动涂红（`paintMask`，半径为剪影 6px，即画布 24px），用于涂掉耳坠、穿帮发丝等。两者按视图取并集（`unionMasks`），合成时把排除像素写成 PNG 透明，仍只上传三张图。模板用 `1 − LoadImage 透明度掩膜`（`SolidMask` 1 减 `LoadImage` 输出 1）作为每视图可用区，镜像视图用侧面可用区经 `MaskToImage → ImageFlip → ImageToMask` 翻转后再乘 `mirror_side`；不透明 PNG 的 `LoadImage` 掩膜为 64×64 全零，相减后仍是全 1，旧调用不受影响。排除区落在掠射角或无其他视图时按 `BakeTextureFromViews` 规则回退 TRELLIS 原贴图。切换开关、涂抹、清除涂抹都会作废人工确认；重新对齐、换设定图或改裁切会清空涂抹。方向 1（从生成端减少耳坠几何）的排查：18000 GLB `20261208-213248-1bdfc8cb5879` 按顶点焊接后只有 7 个连通块，主体 197,010 面，其余 6 块共 1,358 面、都不在耳侧——耳坠与头部连成一体，`RemeshMesh` 的去小块/去内包选项删不掉；参考图（设定图正面格）本身就画了垂到脸侧的耳饰。原计划在 8188 用同 seed、`cascade_resolution` 1536 对照，提交时 8188 已不响应 HTTP（端口仍在监听、进程 CPU 时间不再增长），未跑成；8188 由用户管理，未重启。投影排除区尚未在 8188/18000 实测。
- 排除区与级联实测（用户重启 8188、18000 后；18000 模板 38 已含节点 39–45；产品拟合 + 与 `composeWithCanvas` 同口径的合成，经 18000 `/api/upload` → `/api/tasks`，`_force_port` 8188；8188 `RenderMesh` 渲正面、左右 3/4、左侧脸部特写，证据 `.rscode/e2e-18000/geom/faceonly-compare.png`、`cascade-compare-*.png`、`c1536-proj-compare.png`）：
  - 「脸部只用正面」：同一 GLB `20261208-213248-1bdfc8cb5879`，关 `20261208-230021-6232fda54503`（18 秒）/ 开 `20261208-230039-6eb6dc47faaf`（14 秒），侧面视图排除 76,608 像素。开启后侧脸不再取侧面图颜色，但正面视图在侧脸处是掠射角，按 `ramp` 回退到 TRELLIS 原贴图：左侧与 3/4 视角侧脸大片变成原贴图的黑发色与粉色块，接缝从细线变成块状色差；正面两颊下缘的深色碎块仍在（它们来自正面视图）。观感比关闭时差。
  - 级联 1536（方向 1，8188 直连，同参考图、同 seed 979516416，模板其余默认）：227 秒成功（1024 时 18000 上 84 秒），显存最低剩 2717MB，GLB 27.7MB、199,622 面，8 个连通块。素模对比：1024 有两片垂到下颌的大耳坠，1536 耳坠缩成右侧一小块，冠饰与流苏几何更细。投影后（关 `20261208-230855-8d298882844d`，16 秒，IoU 正 0.9232 / 侧 0.7289 / 背 0.8654）：正面两颊下缘的深色碎块基本消失，脸型更干净；右 3/4 仍有一块深色耳坠，下颌与左脸仍有浅色分界线。1536 再开「脸部只用正面」（`20261208-230912-e23422dabb57`，14 秒）同样使侧脸变差。
  - 只有一个 seed、一张参考图，样本有限。
- 默认值决定（用户看过上述对照后确定）：「脸部只用正面」改为默认关，保留为可选开关，标签注明侧脸会回退原贴图；「涂抹排除」保留用于局部去耳坠等。`cascade_resolution` 一度改为默认 1536，随后撤回。
- 级联 1536 撤回（用户指出 1536 模型“三只手、面部奇怪”后复查）：上述 1536 结论只看了投影后的脸部特写。全身素模显示 seed 979516416 的 1536 模型在后腰、发饰圆盘下方多出一块带指节的手形几何（左右侧视都可见），1024 同处只是衣褶；脸更宽更扁、眼睛成细缝。随后在 8188 直连（同一参考图，模板其余默认，脚本 `.rscode/e2e-8188-seeds.sh`）加跑 seed 1001/2002/3003 各 1024、1536 一次，全部成功：1024 用时 80/86/76 秒，1536 用时 185/233/195 秒，1536 显存最低剩 1917MB。证据 `.rscode/e2e-18000/geom/sweep-*.png`、`torso-compare-*.png`、`face-front-compare.png`。结果：四个 seed 的 1536 贴图脸都是两个浓黑眼窝，1024 四个 seed 的眼睛均可辨（seed 3003 偏糊）；素模脸型 1536 更扁。耳坠并未稳定变小（seed 1001、2002 的 1536 仍有垂到脸侧的耳坠）。后腰多余手形只在 seed 979516416 的 1536 上明确可见，其余五个模型全身与后腰特写未见第三只手；六个模型的双手都拢在腹前。判断 1536 的形状上采样让脸部变差，耳坠改善只是单个 seed 的偶然，因此默认改回 1024，1536 留作可选并在描述里注明不推荐。只有一张参考图，这是几何与贴图的技术信号，不是身份验收。模板改动需用户重启 18000 后才进入产品路径。
- 下半脸重影（用户问“下脸有办法解决吗”后排查）：用产品投影相机把 1024 素模与合成后的正面视图叠在一起看，眼、鼻、头冠、耳坠位置基本对齐。问题出在合成：头部摆放（缩放 1.126）在 `endY` 以下 40px 内是**两层半透明叠加**过渡回全身摆放（缩放 1.041），而嘴和下巴正好落在这 40px 里，两种缩放的嘴错开约 10px，叠成双嘴、双下巴的虚影（`.rscode/e2e-18000/remesh18000/lowerface-compose.png`）。改为 `placementAtRow` 在过渡带内逐行插值缩放与平移，`composeWithCanvas` 逐行按插值后的摆放绘制，叠加预览同口径。同一 GLB 与拟合经 18000 重新烘焙（`20261209-013039-950d8edafaed`，20 秒，`_force_port` 8188）：正面嘴唇与下巴变成单一清晰轮廓，重影消失（`geom/rowwarp-compare.png`）。仍未解决：下颌两侧的深色/棕色碎块与下颌沿的浅色描边——这是 TRELLIS 网格把耳坠与下颌连成一体、比设定图的脸宽，设定图在那里是耳坠和黑发；3/4 视角更明显。可用面板的「涂抹排除」在正面视图涂掉耳坠两侧（该处回退 TRELLIS 原贴图），彻底解决需要换一张耳坠不贴脸的参考图重新生成。浏览器里的 canvas 合成路径未实测，以上烘焙用的是同口径的 Python 合成。

## 风险与剩余边界

- 用户 8188 目前没有 TRELLIS 权重，也只有 `dino_v3_vit_h`。用户将自行把权重复制进 ComfyUI 的 `models` 目录（`diffusion_models`、`clip_vision`、`vae`）；复制前模板任务会因缺权重失败。新模板需后端重启后才会同步进数据库。
- 12GB 显存与 8188 其他任务可能争抢；1536 级联与 8192 贴图更吃显存。
- 前端对 TRELLIS.2 任务等待 25 分钟（混元仍为 10 分钟）；首次加载权重会更慢。
- DINOv3、TRELLIS.2 权重各有许可，商用前需核对。
