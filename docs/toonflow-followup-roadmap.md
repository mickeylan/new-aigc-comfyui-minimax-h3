# Toonflow 后续借鉴与实施路线

## 范围与证据

对比基线：本项目 e0a68ed；本地上游 E:/mickeylan/ai/Toonflow-app。以下为源码静态核查，不代表上游运行验收或本项目已实现。上游路径均相对 packages/nodes/trumanMap/src/。

目标是补齐已有小说理解结果到可编辑3D预演的执行和反馈，不重做小说分析，不把人工搭景当自动理解端到端成功。

## 分项队列

|项|优先级|值得借鉴的功能及上游证据|本项目已有基础与缺口|状态|
|---|---|---|---|---|
|A|P0|真实视口观察：sceneObservation.ts:83–109返回截图、摆放与路线报告|SceneDesignPanel/sceneDesign只有结构与目录校验；已有截图、共享镜头采样，但尚无AI视口自检闭环|A2时序PNG（起中尾/beat边界）与无脚本审阅页已接入；A3受控修订建议调用已接入（POST /api/studio/previs-revision/suggest，逐字使用已获批提示词，返回建议不自动应用；已用库中已配置的 MiniMax Coding Plan 完成真实调用（f:/test/aa 5.33s 2/2/2、工作区 backend/data/console.db 12.83s 2/2/3、真实 HTTP 10.03s 2/2/4，均 200、均 requiresHumanConfirmation，输出非确定）；`go run .` 会落到 go-build 临时目录空库并返回 502，属运行方式问题）；真实 Stage 端到端视觉验收未完成|
|B|P0|独立运行试演：performanceRehearsal.ts:240–306、holodeckAgent.ts中的worldRehearse|已有共享采样器、蒙皮/接触/路径预检；缺少同类汇总诊断及受控反馈修订|离散运行诊断与时序证据联合交付；受控反馈修订入口已接（同一只读建议端点，非自动改计划）；真实 Stage 视觉验收未完成|
|C|P1|完整演绎时间轴：performanceTimeline.vue、lifePanel.vue；拖移、切割、吸附、分组、源区间、速率|已有动作替换/拆段面板；performanceDocument/lifeDocument迁入契约不等于编辑播放闭环接入|C1点选、C2a缩放吸附、C2b相接静止段分界编辑、C2c真实只读播放头、C2d真实24fps定位、C3片段入点与速率（人工、互斥替换/拆分）、C4单段拖动移动、C5同一角色连续段整组平移（相对时序不变）、C6多条范围整组平移（可跨角色/不相邻，整批原子校验；Shift/Ctrl点选与轨道横向框选后填入范围）已接、C7跨镜整段搬运（需显式姿态衔接，工具不重建姿态/根轨迹）已接、C8整镜顺序重排（保留每镜时长、平移该镜台词、拒绝打乱台词序号，审计上限64）已接、C9跨镜整组搬运（连续段整组、组内相对时序不变、源镜不搬空、姿态需衔接）已接、C10跨轨道框选（轨道容器级指针带，零高度拖动仍选中指针下轨道）已接；产品Stage目视拖动/重排/搬运验收未完成|
|D|P1|候选镜头覆盖与轴线：shotCoverage.ts、shotList.ts|已有镜头表、单主体机位建议和共享采样；可补多主体候选机位与越轴提示，不覆盖既有导演镜序|D1候选与越轴提示、D2有限静态网格射线、D3离散实际骨姿主体包围体互挡、D4连续骨姿扫掠（间隔+动作段边界，≤60帧，显式“采样之间未知”）、D5屏幕栅格可见率（16×16 NDC采样+AABB最近命中，显式“采样非像素”）已接、D6像素级主体可见率（每主体3遍：独立轮廓/其他对象深度/可见蒙版，policy pixel-mask-occlusion-v1，≤640×360、≤32主体，显式 visuallyApproved:false）已接并修复旧深度清除缺陷；真实WebGL无遮挡/全挡/半挡/主体互挡数值断言通过（1/0/0.8659/前0后1），剧情Stage多主体目视复核未完成，仍不证明采样之间、抗锯齿/透明/后处理下的可见性|
|E|P1|道具附着、事件依赖、火烟与部件飞散：performanceClips.ts、performanceEffects.ts|已有腕接触和隔离道具占位，不等于通用附着/特效产品能力；天气雨雪不是事件火烟|E1会话事件、E2独立JSON旁档、E3同对象变换→火烟依赖、E4单项审阅删除、E5事件区间确认调整、E6只读比例时间轴点选准备、E7有限链式附着（深度序、循环拒绝）、E8附着释放后飞散接力、E9显式依赖ID/正向阶段触发图（附着→飞散→火烟，反向拒绝）、E10旁档文件下载/文件导入预览（真实浏览器Blob→File往返，非磁盘下载）已接、E11整档保存-回读校验（Stage复用multipart来源关联→GET→规范化JSON比较，操作锁及场景代际守卫）已接；真实Stage v6的64对象/2镜经隔离后端往返与importSceneText重建后字段相等，相机最大浮点差1.78e-15（显式1e-9容差）；另完成混合v7（1GLB+3recipe，隐藏/锁定/非均匀缩放）真实Stage→隔离HTTP→重建→再导出，13项相等，相机position差0；该v7不含镜头表，未写用户库|
|F|P2|场景级合批：staticSceneBatches.ts、staticMergedProxy.ts；sceneViewport.ts实际调用|已有模型内部部件合批及隔离渲染合批；需补产品场景级代理，保留编辑对象身份|F1实例代理、F2不同几何合并、F3阴影标志分组与小组真实WebGL相等、F4 600网格大场景实测draw calls 1201→3但像素3分量差（非逐字节等价）、F5 Stage测量按钮含像素差/CPU中位/finish同步与GPU计时状态已接；真实挂载Stage的64对象隔离场景已测79→17 draw calls、CPU中位3→2ms、32×18像素差0；新增独立GPU查询按钮，逐帧TIME_ELAPSED_EXT读取、超时/disjoint/上下文/代际守卫；64对象真实Stage实测GPU中位0.049→0.024ms，各3帧（另400网格隔离样本0.059392→0.064512ms变慢），不外推收益、不作帧率结论|
|G|P2|统一交付包：exportBundle.ts、shotList.ts；镜头表HTML/CSV、EDL及多种参考产物|已有参考包、视频及素材入库；复用编码链，补交付组织，不新建视频编辑器|G1参考交付、G2视频交付、G3单总ZIP组合、G4已下载ZIP选择读回校验（STORE/CRC/成员/manifest，浏览器File.arrayBuffer实测）、G5内层参考子包PNG真实解码（宽高、失败不通过、WebM只核字节）已接、G6选择下载目录只读三成员并交 verifyDeliveryZip（showDirectoryPicker mode:read，≤64文件/≤256MiB）、G7交付视频帧解码（先注册监听再加载，原时刻等帧而非强等seeked，1–8有效时刻、≤160×160、4s事件超时，部分失败不报全部通过）已接；真实Chromium VP8三帧解码及OPFS目录句柄读回/坏manifest拒绝通过，原生下载目录对话框未验收，仍无音频通路（固定none）|

## 不能直接照搬

- 上游按台词字数估时、自动拉长镜头：与权威对白原文和明确时间段契约冲突，不采用。
- 缺对白角色自动补人：不采用；角色身份、人数、绑定须明确。
- castInFrame只检查视锥、不计算遮挡；不能拿它证明高草中的擦汗/回望可见。
- worldRehearse是0.1秒CPU采样且visuallyApproved=false；完成、骨点近道具或未穿地不证明剧情正确、握持接触或完整物理通过。
- 不为移植功能引入新框架，不并入video-editor，不直接替换v6/v7存档，不移植整套Agent自动写场景权限。

## 实施顺序与验收原则

每项独立推进：契约/ADR → 最小实现 → 定向测试 → 项目完整测试 → 浏览器验收（涉及画面时）→ 记录通过、失败和未验证项 → 下一项。提交与推送仍须当轮明确批准，本次用户只授权文档和实现。

A先提供可审阅的真实观察证据，复用现有共享采样器和截图；不另建动作解释器。记录来源、场景/计划修订、镜头、秒数、实际机位与失败状态；失效证据不得标为当前。观察不自动改场景、不自动重规划或调用模型。将来若需要新的模型提示词，先逐字展示获批，不能以本路线授权替代。

B再接运行诊断；C至G按各自契约逐项展开，不把本表当作全功能设计已经明确。

## 验证基线

本机 e0a68ed：go -C backend test ./... exit0；npm --prefix frontend run build exit0（大包/静动态混用警告）；npm --prefix frontend test exit1，Node679/679，Vitest715/716。唯一失败为DirectorSourcePanel.spec.tsx:73测试准备时按钮未找到，undefined.click；根因未定，不改测试期望、不宣称全绿。此处沿用本次已执行结果，非文档新增运行。

用户自有backend/internal/service/templates/minimax_h3_ref2v.json保持不动；.rscode隔离资产、真实数据和记忆目录不清理、不提交。

## 本轮实施验证（首版，非全范围完成）

详见ADR-0024。最新独立全量Vitest exit0：87文件、990/990；最终构建exit0，日志`.rscode/e7-final-{vitest,build}.log`。前一轮849/850 exit1的DirectorSourcePanel.spec.tsx:73准备阶段undefined.click失败保留历史，不称已修复；未改该测试，也未无变化重跑以覆盖失败。最近一次npm test（E2后G2前）exit1：Node678/679，唯一失败为Git已跟踪import检查（新建模块尚未暂存/提交）；不为过检暂存，不重复运行未消除的同一失败，不修改既有断言。G2回调夹具补真实sessionEvents依赖并加事件变化失效用例，原断言不变。

Browser已可启动，正确产品路由为/studio/scene；事件面板深色可读性和字段分行经真实截图复核。先前三立方体产品小样draw calls为18→18、0代理；本轮F2隔离WebGL夹具（三种不同几何、共享材质）在Basic及带灯光/非均匀缩放Standard两组均为3→1、逐像素通道差异0、对象已还原，证据`.rscode/c2b-f2-e2-evidence.json`。隔离夹具不等于真实Stage大场景/阴影验收或物理GPU后端证明。C2b已接入相接静止段共享分界编辑、审计和真实v6/v7存档骨姿回放；E2已验证生产v6/v7回调保存回读后独立旁档重新导入与附着采样/停止还原，不升级存档。G3已按真实挂载处接线，总包按钮显式制作PNG参考子包并复用已有WebM产物，只下载一个总ZIP，无音频、不重编码、不上传；新增UI5项及生产回调3项通过（成功/取消/失效/失败/卸载不下载半包、停止还原）。浏览器隔离2镜真实VP8编码/ZIP往返PASS：48帧、6 PNG解码、嵌入WebM逐字节相同且首帧可解，第二镜两套EDL源入分别0/1秒，截图`.rscode/g3-two-shot-browser.png`；非Stage完整点击下载/磁盘回读或剧情验收。C2c已接真实共享采样器只读播放头，与审阅游标及旧字幕状态分离，8项组件和生产采样/节流/停止断言通过，Stage目视尚未验收。证据`.rscode/g3-c2c-evidence.json`。D2新增独立静态遮挡射线诊断按钮，对根端点编辑包围体中心/8角测试非主体静态网格三角形，23项几何+4项新增UI用例通过；不支持或超预算显示不可用、不自动采用机位。隔离真实浏览器三个候选分别18/18、0/18、0/18命中，明确0命中非无遮挡通过，原资源不变；深色下拉及限制说明可读。C2c实际采样播放在4.940秒显示全片/镜内秒和青色线，停止清空；隔离夹具须加载studio.css和studio-root作用域，前两张缺配置未见进度线，不据此改播放头产品代码。最终截图`.rscode/d2-ui-scoped.png`/`.rscode/c2c-ui-scoped.png`，证据`.rscode/d2-c2c-evidence.json`。验证仅用隔离场景，未写库；临时Vite已停止。C2播放头及定位产品目视/完整自由拖编/源区间/速率、E通用事件依赖图与浏览器存档往返、G3真实Stage下载往返及音频、D动态骨姿/主体互挡/像素可见性（静态有限射线已接）、A/B视觉反馈修订仍未完成。不能把七项都有入口称为全路线完成。所有改动未暂存、未提交、未推送。

A2观察改为显式时序模式：镜头起中尾及执行beat边界，最多96张/128MiB，超限整项blocked；共享采样stop-before-await、修订/取消与事件变更检查，失败不含半份PNG/HTML。无脚本review.html显示每帧全片/镜内秒及权威对白（全片时间选择）和计划活动动作，不调用模型。新增非零起点对白用例先失败，修实现后通过，未改断言；新19项定向通过。隔离真实WebGL/共享采样器在0、1、1.958秒输出3张不同哈希PNG，三次等待前及最终演员位置均已还原；实际目视三帧方块左→中→右，时间和原文可读。证据`.rscode/a2-observation-evidence.json`，截图`screenshot-1795796512735.png`。这不是Stage完整点击/ZIP磁盘回读、剧情批准或AI视觉反馈闭环；后者仍需受控契约及任何新提示词的逐字批准。

C2d已接入独立全片24fps定位滑条/上下帧/停止还原按钮，复用生产playScriptShots的共享sampleAt单次分支，不启动rAF或播放兜底计时器。定位保持期间沿shotPlayback禁编辑/导出，仍可再次定位；普通播放中禁seek。新增10项组件与1项生产回调测试（含切镜、停止/连续请求token、计划引用替换/内容/指纹/事件变化、非法时间、无rAF/计时器、机位还原），原断言未改。浏览器隔离按钮回读ACTUAL_SECONDS=0.041666666666666664、actorX相同；初始夹具CSS路径错误及每次返回新entry造成身份拒绝均已修夹具，不改产品限制。两次截图均全白、指针定位无有效证据，停止此视觉尝试，不能称产品或隔离UI画面验收通过。此为历史未验收状态；本轮改用新工具专属标签页后，指针点击滑条实际定位1秒，ArrowRight到帧25/1.041667秒且actorX同值，截图`screenshot-1795831625970.png`目视请求/实际秒数、青色播放线及橙色方块可读。停止后回读STOP_RESTORE=true actor=0,0.5,0，真实播放头清空；更新证据`.rscode/c2d-evidence.json`。这只补足隔离指针/键盘/停止交互，不代表Stage完整产品验收。原生focus本次启动后因provider empty visible response blocked，不作为代码验证通过证据，也不重复要求用户确认旧挂起。

E3（ADR-0026）内部先附着/飞散、后火烟，修复列表位置影响火烟锚点的缺陷；旁档/会话清单不排序、不改schema。新增回归先3/3失败、修实现后通过；扩展飞散起点用例错误要求t=0已位移，按既有弹道公式纠正该新增断言，原断言不变。依赖6项+原事件8项+旁档11项=25/25通过。隔离真实WebGL中attach/scatter各六种排列，锚点/停止/资源释放均通过；保持火烟相对顺序的组内（三种变换位置）最大像素通道差0，跨火烟顺序差115如实保留，透明叠加并非全排列像素不变。证据`.rscode/e3-evidence.json`。仍无通用依赖ID/触发图、链式附着或附着释放后弹道连续接力，不冒称E全部完成；未提交推送。

E4/E5（ADR-0027）增加真实事件列表的完整参数审阅、快照绑定的两步单项删除及单项全片区间调整，不改其他事件/计划/对白。重复事件仅删选中项；外部变化拒写，宿主验证失败保持原列表/表单。事件变更后清旧截图/旁档待确认草稿，迟到截图检查事件/来源，不创建失效URL。新增25项，连原面板共36/36通过；独立全量934/934、构建exit0，完整npm test仍有原跟踪检查阻塞。隔离浏览器验证重复fire单删后fire,smoke；单独确认事件2[0.5,1.5)成功，结束4秒超过全片3秒被真实运行时拒绝并回滚。截图`screenshot-1795832771546.png`可读原区间/待改值/未应用/错误，事件2列表不完整入镜，列表不变通过DOM验证。证据`.rscode/e4-e5-evidence.json`。不是Stage存档/图片或剧情验收，不支持通用依赖图/连续释放弹道；所有产品改动未暂存、未提交、未推送。

E4/E5来源修订补强：删除/区间草稿同时绑定可用sidecarSource，场景/计划来源改变但事件相同仍拒写；来源获取抛错清草稿，无回调旧宿主兼容。新增6项，先复现25通过/2失败（`.rscode/event-source-red.log`，write意外执行），修实现后定向42/42，最新全量940/940及构建exit0。无布局/采样/schema变化，未重复浏览器验收，不替代Stage端到端。契约和结果见ADR-0027。

E6（ADR-0028）事件全片比例时间轴：宿主已应用计划时长与事件一起读取为标尺快照，无时长不伪造；重叠/重复分轨，点选只复用E5准备入口，零写入/采样，仍显式确认。新增18项通过；隔离浏览器0–3秒标尺下三条[0,2)显示2/3，事件2只开待确认表单。目视截图`screenshot-1795835083478.png`及`screenshot-1795835063774.png`。不支持拖移自由编排，不等于Stage往返。

D3（ADR-0029）候选另行检查起中尾实际CPU蒙皮/形变顶点包围体的同时刻主体互挡；复用生产共享采样器，finally还原、来源变化/预算/不支持失败零半份结果，不改计划/机位。几何12+新增UI5+生产回调7项通过。隔离浏览器两套SkinnedMesh实际骨姿在候选2中0/1/1.958秒命中9/0/9（每帧18射线），stop后骨位移归零、机位0,3,12还原；截图`screenshot-1795836070566.png`结果及限制可读。初版夹具Number轨道不支持，修为Vector轨道后通过；原生下拉工具失败，最终用夹具选择按钮，不称下拉验收通过。仍非三角形/像素可见率、连续轨迹、静态环境或剧情批准。最终全量982/982、build exit0；完整npm test旧失败保留，不暂存绕过，所有产品修改未提交推送。证据`.rscode/e6-d3-evidence.json`。


E7（ADR-0030）有限链式附着：允许附着目标本身也在附着，采样先父后子（按依赖深度，再按外部序号）；只在区间重叠时构成依赖，循环与“目标是飞散部件”在写入时拒绝，旁档沿用同一校验、版本不变。新增8项通过，含乱序外部清单结果一致、父未生效时子跟随父编辑姿态、绑定期与采样期骨骼失效、生产共享采样器stop还原、旁档链式往返。**有意变更**原“拒绝链式”断言为“拒绝循环依赖”，其余断言不变。首轮4/8失败均为新增用例自身期望/构造错误，修正用例后通过，未改产品弥补。隔离真实WebGL：父先子后的外部清单下，手掌旋转90°后剑[1,2,0]、缎[1,2,-0.5]，离开区间后坐标与像素哈希回到附着前（2636063763），会话清单未变（截图`screenshot-1795837796045.png`；本轮主模型视觉不可用，改用视觉旁路读数，场景过小不作可读性验收）。仍不含关节约束、物理接触、释放后弹道接力或通用依赖图。全量990/990、build exit0；证据`.rscode/e7-evidence.json`；未提交推送。

E8（ADR-0031）附着释放后飞散接力：仅凭既有区间连续性（附着结束=飞散开始，容差1e-9）把飞散起算点从编辑姿态换成释放时的父骨骼世界姿态，速度仍用作者填写值，不新增字段、不改旁档/存档/schema。有间隙则回退编辑姿态；链式父未生效时退化为其编辑姿态。新增7项通过（含速度差公式、旋转叠加、多义/缺骨/移除、生产共享采样器stop还原）；首轮2/7失败是我自己漏算重力与写错发射点，按公式修正新增用例，产品未因此改动。隔离真实WebGL：0.99秒与1.0秒姿态/哈希完全一致（无跳变），飞行帧符合公式，stop后像素哈希还原64619308（截图`screenshot-1795838468635.png`，视觉旁路读数）。仍不含动量推测、放手瞬间插值或物理正确性。全量997/997（F3后1001/1001）、build exit0；证据`.rscode/e8-evidence.json`；未提交推送。

F3（ADR-0032）静态代理阴影等价：`castShadow/receiveShadow` 已参与代理分组与复制；新增4项结构用例通过——标志不同的网格不进入同一代理、代理复制四个绘制标志、非单位场景变换放弃代理、只改一个网格的投射标志时重建代理（阴影集合随之变化）。首轮2/4失败是我写错期望（代理绘制后已移出场景应为3个子节点；其余两个仍构成合法代理），按实现既有契约修正新增用例，产品未改。隔离真实WebGL（PCF 512²、方向光投射、地面接收）：3→1批与不批逐通道差0；混合投射标志场景差0；恢复后像素回基线（截图`screenshot-1795838945006.png`，主模型视觉不可用，sidecar 旁路读数）。仍不声称真实 Stage 大场景 GPU/阴影收益或跨驱动一致性；证据`.rscode/f3-evidence.json`；未提交推送。

C3（ADR-0033）执行片段源区间与速率：新增可选 `ExecutionBeat.timing`（`sourceIn` 0–86400 秒、`rate` 0.25–4），采样秒为 `min(片段时长, 入点 + 镜内局部秒 × 速率)`，窗口必须落在片段内；不改根轨迹/朝向/机位/接触，也不循环或混合。新增 `retimeExecutionBeat` 只改所选段并追加 `operation:'retime-beat'` 审计，带该设置的段显式拒绝替换/拆分/移动分界；面板新增“调整片段源区间与速率”只进入待暂存，暂存后撤销确认、不应用不播放。用例 6+7+组件1 通过，首轮失败分别是我的溢出用例算错、报错来源断言过窄、以及实现漏解构 `onRetime`（最后一处是真实实现缺陷，已修）。隔离浏览器用真实 SkinnedMesh+生产采样器验证 0.5 倍读到片段 0.5 秒、入点 0.5 秒读到 1.5 秒、根位置不变、末帧钳制不循环、4 倍窗口构造期拒绝、stop 归零（截图 `screenshot-1795840155874.png`，sidecar 读数）。全量 91 文件 1015/1015、build exit0；证据 `.rscode/c3-evidence.json`；不含 Stage 播放观感、导出或存档往返验收，带 `timing` 的新存档不被旧代码接受。未提交推送。

R1（ADR-0034）观察证据→受控修订提案：新增 `previsRevision.ts`，从观察报告的机位与执行角色位置做确定性投影，只在角色越出 ±0.95 时提出“仅水平对准机位目标”的建议（含证据 NDC、对准后预测 NDC、是否已足够、恒需人工确认），单次上限 64 条并按镜/秒稳定排序；`applyRevisionProposal` 只改该镜 target，过期或坐标非法即拒绝且不改入参。6 项用例通过，首轮 2 项是我用例假设错（60 米外其实仍可解，需窄焦距近距才不可解；65 条应抛错而非返回）。全量 92 文件 1021/1021、build exit0；不接 UI、不调用模型、不读像素、不写提示词文件。模型侧提示词草案已提交逐字审阅，未获批前不落地。证据 `.rscode/r1-evidence.json`；未提交推送。

R1b 面板与提示词：`PrevisRevisionPanel` 在观察完成后列出确定性取景提案，逐条“应用/忽略”，应用只改机位目标、随后清空报告要求重新观察；3 项组件用例通过。已获批提示词逐字保存在 `docs/previs-revision-prompt-v1.md`，未接入调用路径、未写入 Skill/渲染文件。全量 93 文件 1024/1024、build exit0；首次全量命中原有 flaky `DirectorSourcePanel.spec.tsx:73`，单独重跑 15/15、全量重跑通过，未改该文件也未声称修复。

本轮（ADR-0047–0053）补齐可写代码的剩余子项，全部未暂存/未提交/未推送：

- A3（ADR-0047）`POST /api/studio/previs-revision/suggest` 只读修订建议；逐字提示词 `docs/previs-revision-prompt-v1.md` 由测试守卫；provider 为 nil→503、调用失败→固定 502 文案（不回显上游、不含 Key）、响应超 1MiB→422、`stripH3CodeFence` + 严格解码 + schema/上限校验，每条强制 `requiresHumanConfirmation:true`，信封 `persisted:false applied:false`。真实调用 3 次均 200（`/f/test/aa` 5.33s 2/2/2；工作区库直调 handler 12.83s 2/2/3；真实 HTTP 10.03s 2/2/4），未采纳任何一条。**不采用**“未配置 Key”文本嗅探，实测默认 provider 走 upstream 401。
- C8（ADR-0048）`reorderShots` 整镜重排：保留每镜时长、平移该镜台词、拒绝打乱台词 `index` 的重排，审计 `previs-shot-reorder` ≤64；面板 `PrevisStructurePanel` 只暂存草稿（置 `shotAcknowledged=false` 并写明观察证据失效）。
- C9（ADR-0049）`moveExecutionBeatGroupAcrossShots` 跨镜整组搬运：连续段整组、组内相对时序不变、源镜不搬空、目标镜放下、姿态须已衔接（工具不重建姿态/根轨迹），审计 `move-beat-group-cross-shot`。
- C10（ADR-0050）跨轨道框选：纯选择 `beatsInRect` + `PerformanceCorrectionPanel` 轨道容器级指针带（点击片段不触发、零高度拖动仍选中指针下 1px 轨道）。
- D6（ADR-0051）像素级主体可见率：离屏深度蒙版两遍渲染（绿=被遮挡、红=可见），`policy: pixel-mask-occlusion-v1`、`caveat: single-sample-depth-mask-not-perceptual-approval`、`visuallyApproved:false`、≤640×360 与 ≤32 主体、`finally` 还原 overrideMaterial/autoClear/可见性/renderTarget 并 dispose。
- E11（ADR-0053）整档保存-回读校验：原始 JSON POST 取 id → GET 读回 → `canonicalJson` 逐字符比较并定位首个差异；按钮明确标注“会写入一条存档”，`isCurrent` 三次检查。**未对真实后端执行**（未授权写用户库）。
- G6/G7（ADR-0052）选择下载目录（`showDirectoryPicker({mode:'read'})`，只读三成员，≤64 文件/≤256MiB，交 `verifyDeliveryZip`）与交付 WebM 帧解码（`<video>` seek→canvas→平均亮度/非黑比，2–8 时刻、4s 超时、失败 `decoded:false`）。

验证：独立全量 Vitest exit0，113 文件 1169/1169（`.rscode/all-features-vitest.log`）；`vite build` exit0（`.rscode/{e,g,pixels,structure,a-call}-build.log`）；`go build ./...` exit0；`go test ./internal/service -run PrevisRevision` ok。**`npm test` 仍 exit1**（`studio-imports.test.mjs:66` 跟踪检查 + 既有 flaky），不记为 npm test 通过。

上轮未完成清单（历史记录，部分已由以下实测关闭）：A/B/C产品Stage目视验收；D6真实WebGL数值；F5 Stage测量；E11真实后端往返与重建；G6/G7真实浏览器目录/WebM；音频通路。不得将入口存在称为已全部验收。

## 恢复产品主线：既有功能核对与资源接线（2026-11-29）

停止角色建模调参、清理和下载实验。先核查Stage现有模型导入、对象选择、动作目录兼容检查、挂载、播放器与存档，未另建同类功能。补ADR-0023后，来源面板新增逐对象资产引用/片段/缺口清单，并经SetTemplatePanel连接Stage原有selectObject；选择前复核资源修订及同步指纹，静态模型不冒充可动画演员。

- 定向面板28/28；真实生产Stage回调6项新增覆盖当前选择、资源过期、等待期间指纹变化、切源、忙碌、锁定。全量独立Vitest 119文件1243/1243 exit0，Vite build exit0（`.rscode/resource-select-{tests,build}.log`）；不是npm test或完整TS检查。
- 真实Chromium挂载生产Stage，只读技术来源夹具：用已有立方体入口新增对象，资源检查显示11751资产/1对象/0片段；点击逐对象按钮后状态为已选中立方体、未挂载动作。随后用已有锁定入口锁对象，再点旧清单，明确拒绝“场景或资源已变化，请重新检查当前3D执行资源”。这是产品交互接线验收，不是真实小说/角色或剧情完成，不调用模型、不写库。夹具阻断所有API写请求。
- 已修入口可发现性：同一个SetTemplatePanel移出“本地程序化素材”的条件挂载区，以“小说预演与整套布景”同级区域呈现，不复制功能。真实Chromium在素材区关闭时读取1镜/3秒技术来源；展开再收合素材区后，来源修订f25f365e…、已读取镜头及正文仍保留。未调用模型或写API。新增结构回归守卫单一面板及折叠区之外的位置；浏览器另验证实际状态保持。移动后全量独立Vitest 119文件1244/1244 exit0（`.rscode/previs-entry-full-tests.log`），生产回调定向测试及Vite build exit0（`.rscode/previs-entry-{tests,build}.log`）。不等于npm test、完整TS或真实剧情完成。

- 继续核对并修复后半段入口：原有观察诊断、交付校验、事件、机位覆盖及逐帧预演移至同级“预演审阅与交付”折叠区，不再依赖本地素材展开。折叠仅隐藏、不卸载；原回调和禁用条件不变，本地素材仍按需挂载。新增单一组件/归属结构回归，真实Chromium在两个折叠区开合后读取事件开始值1.25及旁档草稿原文一致，断言pass:true、apiWrites:0；无应用/播放/导出，证据`.rscode/previs-review-entry-browser-evidence.json`。生产回调定向及Vite build exit0；首次默认并发全量exit1，旧DirectorSourcePanel夹具在固定15ms等待后未找到按钮（Cannot read properties of undefined (reading 'click')），保留`.rscode/previs-review-entry-full.log`，未修改该测试或断言。降低并发`vitest run --root frontend --maxWorkers=2`全量119文件1245/1245 exit0（`.rscode/previs-review-entry-full-bounded.log`），不能据此声称默认并发稳定、npm test或剧情验收通过。

- 执行草稿增加可读声明摘要：核对已有适配器契约及来源面板后，复用原草稿展示角色→对象ID、逐镜时长、静态/轨道机位和动作声明、依据/推定/阻塞；完整JSON保留为可展开原始内容。纯展示不触发适配、调用或应用，不将模型声明当作检查通过。列表/文本有界，缺失、异常、截取均有提示。新增3项组件测试（声明内容、异常/空值、上限/HTML转义）及1项生产来源面板接线测试；面板29/29通过。新增接线测试首次exit1因选择了原文pre而不是草稿pre（expected 他推门，停步。 to contain context_revision），纠正选择器范围后通过，未改期望。独立全量`vitest run --root frontend --maxWorkers=2` 120文件1249/1249 exit0，Vite build exit0，日志`.rscode/execution-draft-review-{tests,build}.log`；不等于npm test或完整TS检查。后续真实Chromium挂载生产DirectorSourcePanel：技术夹具模拟一次plan响应（所有fetch本地拦截，不调用模型/用户库），角色绑定、镜9/3秒、机位阻塞、原始JSON均可读取，确认按钮禁用、applied:0；清空来源场次后摘要和草稿均清除，sourceCleared:true。证据`.rscode/execution-draft-review-browser.json`，不是剧情验收。按用户要求新增.editorconfig charset=utf-8；本轮8份相关文件通过fatal UTF-8解码且无BOM，无批量改写历史素材。

- 逐角色动作声明细化：先核对shotExecution.ts既有ExecutionActor/Beat及timing契约，在原摘要中按需展开对象ID/名称、镜内区间、实际片段索引/名称/时长、入点/速率、根位移X/Z与yaw。明确镜内秒非全片秒、索引从0、缺省入点0/速率1仍未验证；空/异常动作段与截取均提示，不改计划或播放器。新增2项声明/默认值/不可变及异常/上限测试，组件5/5、来源面板29/29。独立全量`vitest run --root frontend --maxWorkers=2` 120文件1251/1251 exit0、Vite build exit0（`.rscode/execution-beats-review-{tests,build}.log`）。后续真实Chromium挂载生产来源面板，展开动作明细：技术对象、片段索引0/名称/3秒时长、镜内[0.5,1.5)、入点0.2秒/速率2倍、第二段默认0秒/1倍、根位移(1,2)→(3,4)均读取一致；DOM断言beatsExpanded/hasClip/hasWindow/hasTiming/hasDefaults/hasPath全true，确认按钮仍禁用、applied:0。切源后摘要和动作明细清除，sourceCleared:true。所有fetch均被夹具拦截，一次plan POST仅为本地mock，不调用真实模型或用户库。证据`.rscode/execution-beats-review-browser.json`。这不是动作播放、骨骼兼容或剧情验收，持续UTF-8无BOM。

- 机位声明审阅完成：沿用现有ShotExecution/静态机位契约展开位置XYZ、目标XYZ、FOV及镜内关键帧时刻（最多64帧）；缺失/异常/空轨道明确提示，不做空间证明或自动应用。同时修复null/数组/字符串/数字timing被展示成默认入点/速率的误导，现明确格式异常；只有缺省或对象中缺省字段才显示默认说明。新增6项测试，摘要11/11、来源29/29；全量独立`vitest run --root frontend --maxWorkers=2` 120文件1257/1257 exit0，Vite build exit0（`.rscode/execution-camera-review-{tests,build}.log`）。同轮真实Chromium打开机位声明，静态位置(1,2,3)/目标(4,5,6)/40度与轨道3秒/55度读取一致，cameraExpanded/hasCamera/hasCameraEnd全true；切源清除、applied:0，所有请求本地mock，无真实模型/库写入。证据`.rscode/execution-camera-review-browser.json`；不是机位播放、几何或剧情验收。UTF-8无BOM。

- 布景对象声明清单：先核对执行适配器既有objects契约，在原摘要中展开对象ID/名称/asset_id、位置米/旋转弧度/缩放倍率；明确这是草稿请求变更而非当前场景全量清单，空列表不代表场景空或布景齐备，最多显示128项并提示截取。新增2项不可变/字段/缺失/空/异常/转义/上限回归，摘要13/13、来源29/29；全量独立`vitest run --root frontend --maxWorkers=2` 120文件1259/1259 exit0，Vite build exit0（`.rscode/execution-objects-review-{tests,build}.log`）。同轮Chromium展开清单读取技术树/catalog:tree及位置(-1,0,2)、旋转(0,.5,0)、缩放(1,2,1)，objectsExpanded/hasObject/hasTransform全true，确认仍禁用、applied:0；切源清除。所有请求本地拦截，无真实模型/用户库；证据`.rscode/execution-objects-review-browser.json`。不是实际布景应用、几何或剧情验收，UTF-8无BOM。

- 规划来源迟到竞态修复：核查planExecution发现source GET后及来源快照计算后缺少current守卫，切场次、禁用、卸载后迟到响应仍会调用一次captureExecutionContext（原有后置守卫已阻止plan POST，不夸大为错误模型提交）。新增3项真实生产面板回归先exit1：expected capture not called，actual 1；补两个await边界守卫后面板32/32通过，失效读取capture=0、plan POST=0、无草稿。保留`.rscode/planning-stale-source-red.log`。独立全量`vitest run --root frontend --maxWorkers=2` 120文件1262/1262 exit0，Vite build exit0（`.rscode/planning-stale-source-{tests,build}.log`）。无新增模型、写库或应用权限；不是剧情验收，UTF-8无BOM。

- 规划等待可取消：复用既有AbortController与generation，在规划阶段显示“取消本地规划等待”；仅中止本地等待并使迟到响应失效，保留已审阅来源，不声称停止后端调用或退费。按钮不用于资源选择/应用事务，切源/禁用仍清理规划状态。新增2项在source/plan阶段取消、保留来源、abort signal及旧响应不干扰新请求回归；来源面板34/34。独立全量`vitest run --root frontend --maxWorkers=2` 120文件1264/1264 exit0，Vite build exit0（`.rscode/planning-cancel-{tests,build}.log`）。同轮真实Chromium取消后释放模拟迟到plan响应，aborted/sourceRetained/noDraft/canPlan/noCancel/honestMessage全true、applied:0；证据`.rscode/planning-cancel-browser.json`。所有请求本地拦截，无真实模型/写库，不是剧情验收。UTF-8无BOM。

- 恢复执行闭环验证，不再扩摘要界面：新增一条生产applyStudioExecution→prepareStudioExecution→createScriptShotSampler组合回归，真实capture资源修订、目录布景实例化、显式技术角色绑定、24骨cc0Walk、2镜4秒机位轨道。commit恰好1次；0/.5/1/3/.5秒根X为0/.25/.5/1.5/.25，同一时刻骨姿严格相同且0→.5骨姿变化，.5秒相机z5.5/FOV43.75/目标x.25，远处布景位置不变；stop还原骨姿、根位置、相机和控制目标。技术人物与人工行走声明，不是舒寒角色/剧情或真实模型输出；此轮仅补集成测试，未改产品代码。应用测试12/12、独立全量`vitest run --root frontend --maxWorkers=2` 120文件1265/1265 exit0（`.rscode/director-apply-playback-tests.log`）。没有重做建模或自动采纳，真实场76剧情闭环仍未通过，不上调完成度；UTF-8无BOM。

- 用户明确功能优先、界面美化后置。本轮实现原流程内人工修订执行plan：仅已有未应用草稿可编辑，显式暂存再审阅，无模型调用；来源hash/资源revision不得改写，UTF-8字节2MiB预算，编辑/暂存/放弃清旧确认，编辑中禁止应用，切源/禁用/重新规划清编辑。只暂存JSON和修订标识，不冒称契约通过，最终复用applyStudioExecution完整校验；不新增执行器、自动应用或写库权限。新增2项生产面板测试覆盖修订传给原应用回调、无额外请求、重新确认、畸形/超字节预算/伪造修订拒绝、放弃与切源清理；面板36/36。独立全量`vitest run --root frontend --maxWorkers=2` 120文件1267/1267 exit0，Vite build exit0（`.rscode/manual-execution-edit-{tests,build}.log`）；后续真实Chromium完成生产来源面板→applyStudioExecution→prepareStudioExecution→共享采样器的技术验收：缺动作/机位原稿被适配器拒绝，伪造来源修订被拒绝；本地填入修正动作与机位→暂存时commits:0、applyDisabled:true，须重新确认；确认后commits恰好1，.5秒根X=.25、骨姿变化、相机FOV45，stop还原骨姿/根位置/FOV60。整个修订仅保留最初1次本地mock plan响应，无额外模型请求、真实模型/数据库写入均0。宿主提交是隔离夹具，未冒称生产Stage发布、真实角色或剧情验收；证据`.rscode/manual-execution-flow-browser.json`。此轮只补功能验收与夹具，无新产品代码，沿用上述全量/构建结果，不称重跑；UTF-8无BOM。原拟多角色组合测试暂未新增，优先交付可实际修正动作/机位/布景的功能。

- 执行功能：新增“预检执行草稿（不应用）”，从应用事务提取共享来源/资源/执行适配/人工建景声明检查，二次读取来源hash与资源revision后返回，不实例化目录几何、不commit、不自动确认；编辑、切源、禁用、建景要求变化、应用清旧报告，迟到回包不回显。报告明确未检查真实几何、动作语义、剧情与视觉；最终应用仍独立完整复核。新增共享预检2测试（含阻塞、迟到来源/资源/选择变化）及面板2测试（真实适配、精确GET路由、无应用、清报告、迟到丢弃），定向14/14与38/38通过。初次新增面板测试因夹具evidence空违反既有至少1条证据契约失败，修夹具补真实原文引用，未改期待；首次完整回归exit1为1270通过/1失败，新测试固定15ms等待异步模块加载过早（`.rscode/execution-preflight-tests.log`），改该测试为3秒上限等待实际报告，原断言保留。随后完整120文件1271/1271 exit0、Vite build exit0（`.rscode/execution-preflight-verified-{tests,build}.log`）。Chromium同一生产面板+真实适配：缺动作/机位预检拒绝，修订后预检通过仍commits:0、applyDisabled:true；单独确认应用后commits:1，骨姿/根位移/机位生效且stop还原，mock模型请求仍仅最初1次，真实模型调用及用户DB写入0；`.rscode/execution-preflight-browser.json`。仅技术人物与隔离提交，真实舒寒剧情仍未通过，不上调完成度；UTF-8无BOM。

- 人工执行草稿增加单步撤销：成功暂存后可“撤销最近一次暂存修订（不应用）”，恢复完整上一份plan（最多一份撤销点），不重复模型请求；无效JSON暂存失败/放弃未暂存输入不覆盖撤销点，编辑中/事务中禁用，撤销清旧确认及预检。切源/禁用/重新规划/应用成功清撤销点，不是已应用场景的undo，也不绕过来源/资源复核。先核对现有panel暂无草稿撤销入口，复用现有state和apply边界，无后端/存档/提示词变化。新增2条生产组件测试验证连续两次修订只回上一版、失败编辑不破坏撤销点、编辑中禁用、精确plan恢复、零请求/零应用、重新确认后传入恢复plan、预检清除、重规划/切源清理；定向40/40，独立全量120文件1273/1273 exit0，Vite build exit0（`.rscode/execution-draft-undo-{tests,build}.log`）。本轮未做新浏览器验收，不将组件测试当剧情通过，UTF-8无BOM。

- 执行适配真实缺口修复：旧motion遇到单段原动作时间轴时此前只核验clip/对象有效，不核验时间轴主体及区间，错误主体、多人、空主体或短走位仍能返回shotPlan。新增精确绑定检查：单段必须start=0、end=motion.duration、唯一subject等于该对象绑定角色，否则阻塞并shotPlan:null，引导使用既有逐角色execution段，不改源数据/提示词/schema。先检查空actors疑似绕过，但下钻共用validateShotExecution确认其已拒空列表，撤回该初步判断，未重复修复。初始回归夹具误用未覆盖整镜的时间轴，被directorSource既有校验拒绝（`.rscode/legacy-motion-timeline-red.log`），修为合法2秒整镜来源后4条负例真实复现：exit1、expected shotPlan null却返回计划，正例通过（`.rscode/legacy-motion-timeline-valid-red.log`）；修产品后定向22/22，独立全量120文件1278/1278 exit0、Vite build exit0（`.rscode/legacy-motion-timeline-{tests,build}.log`）。改动仅前端最终预检/应用共同适配边界，后端规划器尚未同步此新阻塞，不能称后端输出已同样阻塞。未新做浏览器/剧情验收，真实场76仍未通过，不上调完成度；UTF-8无BOM。

- 后续补齐后端旧motion单段时间轴阻塞：validateStudioExecutionPlan同步前端主体/区间规则，错误主体、多人/空主体、短动作写入逐镜blockers，匹配角色和完整区间保持兼容；主体按相同分隔符拆分、trim并过滤空项。新增7个表驱动子例，4个负例先红（blocked=false want=true），修复后通过，验证来源不变；未改提示词、schema或DB，不重启用户18000服务。`go -C backend test ./internal/service -run 'StudioExecution|PrevisRevision|SceneArchive' -count=1` exit0，`go -C backend build ./...` exit0。仅后端规则同步，前端未改未重跑；未真实新版本HTTP/剧情验收。新变更未提交推送，保留用户H3模板修改。

- 导演执行角色绑定可操作入口：先核对模板链SetTemplatePanel已有角色/占位人绑定，但该链会创建或改名人物，导演执行链原仅JSON修订不能直接复用。新增ExecutionBindingEditor挂在既有JSON修订区，按来源character_roles_set/visible_characters（或旧characters回退）列角色，只从现有资源检查实际对象中人工选择；写入编辑框而非直接暂存/应用，沿用暂存、撤销、确认、预检。拒无检查资源/不同revision、重复对象、未知角色/字段/畸形bindings，不静默丢声明；失效对象保留明确选项可替换/取消。保留plan其余字段、阻塞与旧动作目标，不自动重绑动作、不重命名、不生成资源或身份认证。组件10/10与生产面板41/41通过，生产接线测试验证不带画外角色、选择只写buffer、显式暂存精确bindings、原阻塞不丢、零额外请求/零应用、撤销精确恢复。独立全量121文件1289/1289 exit0、Vite build exit0（`.rscode/execution-binding-edit-{tests,build}.log`）。单次定向出现既有异步act警告，退出0；未更改断言或宣称警告不存在。未做新浏览器/真实剧情验收，场76仍未通过。Workflow ADR节点超时blocked，不冒称workflow通过；已按此前授权补ADR继续，无Agent委托、未提交推送，UTF-8无BOM。

- 逐角色已有动作段的实际片段选择：新增ExecutionActionEditor挂在同一执行JSON修订区，按同revision资源检查，为已有execution actors/beats显式选择targetId实际挂载clip的原索引/name/duration，不列目录未挂片段、不建动作段、不自动挂载/重定向。保持区间、sourceIndex、timing、走位、阻塞及其他字段，时长不兼容不自动调速；缺对象/绑定不符/资源不一致或畸形结构拒绝，未知animation字段不静默删除。组件12/12覆盖短片段仍保留区间/入点/速率（最终校验另行拒绝不兼容）、失效片段显式选择、未挂动作、catalog-only/失效资源/重绑不自动迁移/无动作不编造；生产面板42/42，新接线测试验证只写buffer、暂存精确clip声明、零请求/零应用及撤销恢复。独立全量122文件1302/1302 exit0、Vite build exit0（`.rscode/execution-action-edit-{tests,build}.log`），定向旧预检用例仍出现act警告，未声称完全无警告。未新做浏览器或真实剧情验收，未提交推送；UTF-8无BOM。

- 已有动作段增加片段入点/播放速率编辑：ExecutionTimingEditor接在片段选择后，数值局部编辑不触碰JSON，明确点击写入才更新beat.timing；复用validateShotExecution完整本镜执行检查，拒空值、超0.25–4倍率、越片段窗口及其它非法执行结构，不自动调时长/速率。无timing旧段保留原循环语义，明确提示写入后为有限片段窗口；畸形/未知timing字段禁用，不静默丢字段。父JSON变化重置局部输入，保持sourceIndex/区间/走位/阻塞/资源修订，仍须暂存、预检、确认。动作编辑测试新增7项：显式写入及精确只改timing、5组非法窗口拒绝、父JSON变化重置，19/19；独立全量122文件1309/1309 exit0、Vite build exit0（`.rscode/execution-timing-edit-{tests,build}.log`）。未新做浏览器或真实剧情验收，未提交推送，UTF-8无BOM。

- 本轮按整段执行链推进：先在Chromium贯通已有绑定/片段/入点速率→暂存→预检→确认→真实apply与共享采样，越界有限窗口拒绝写入，合法0.1秒入点/0.5倍率保留来源与资源修订；预检commits0、确认commits1，骨姿/根位移/相机生效且stop还原，仅最初1次本地mock模型请求（`.rscode/execution-selection-flow-browser.json`）。随后补实际核心缺口：缺execution.actors时原选择器无法新增动作。新增ExecutionBeatAuthor，明确选原镜、已绑定对象、实际clip，填写镜内起止及世界XZ/朝向；有原action_timeline须显式选择属于该角色的原段，锁定精确区间/sourceIndex，不编造索引；追加或创建该actor，保留其他actor/机位/阻塞，不转换旧motion，不排序/自动补覆盖。validateShotExecution复核总段数、时序、姿态衔接与已有多角色间距；不等于全身碰撞或语义验收。写入编辑JSON后复用暂存/撤销/预检/确认，不触碰场景或网络。
  - 新增13项测试，包含从原无动作阻塞稿新增后真实prepareStudioExecution通过（无时间轴/有原时间轴两条）、追加保留机位轨道及阻塞、7种非法输入、原主体/索引拒绝、旧走位/过期/畸形/不连续姿态拒绝及表单显式写入；初次exit1为2个时间轴夹具缺既有必填state/camera，补完整来源字段后13/13通过，未改期待。生产面板原42/42通过；全量123文件1322/1322 exit0、Vite build exit0（`.rscode/execution-beat-author-{tests,build}.log`）。
  - 再用生产Panel技术浏览器验证“原无绑定/无动作稿（有已给定静态机位）→预检明确拒绝→选择角色→表单新增完整动作段→设置有限窗口→暂存→预检→另行确认→采样/stop”，全程不手改JSON。预检commits0且应用仍需确认，确认commits1，.5秒rootX=.25且骨姿改变，相机FOV45，stop骨姿/根/相机还原；模型mock仅1次、真实模型/用户DB写入0（`.rscode/execution-beat-author-browser.json`）。宿主commit仍隔离夹具，不冒称生产Stage发布或真实舒寒剧情；未重启用户服务，不上调完成度。新增产品文件UTF-8无BOM，未提交推送。

- 待审机位执行链：核对CoveragePanel和镜头表已有候选机位/运镜编辑后，仅补它们未覆盖的导演执行草稿JSON会话。新增ExecutionCameraEditor，按原镜ID/时长编辑位置与目标XYZ/FOV；无轨道可写固定机位或明确以已有固定机位创建两点轨道，有轨道只列已有key，保留at/动作/其他声明。共享固定机位验证、适配器±1000米/焦点距离约束和完整validateShotExecution轨道检查；拒空数值、FOV越界、插值穿焦点、重复镜/错时长和未知机位字段，不清阻塞、不自动判断遮挡或运镜含义。只写编辑buffer，保留暂存/撤销/预检/再确认。
  - 新组件13/13、Panel43/43；新增Panel组合用例验证固定机位→两点轨道→暂存→精确撤销，全程不发额外请求/应用。最初定向命令exit1为新夹具漏location；补必填后12通过1失败，剩余新夹具contacts:[]违反原非空约束，删去不应声明的空contacts后13/13通过，未改产品校验或降低断言；同时将参数化数值用例包装为对象，确保实际传入完整七数值而非仅首个参数。全量独立Vitest124文件1336/1336 exit0，Vite build exit0（`.rscode/execution-camera-{tests,build}.log`）；构建不是完整TS检查，LSP因typescript-language-server未安装不可用，未装依赖，不称TS/npm test通过。
  - Chromium组合链从无角色绑定/无动作/无机位的技术稿开始，原文要求推进与行走：表单补绑定/动作/固定机位后预检仍拒“原运镜未绑定有效机位轨道”；人工创建两点轨道并编辑终点targetY后通过。全程不手改JSON；预检commits0、应用仍disabled须再确认，确认commits1；.5秒根X=.25、骨姿改变、cameraZ=5.5/FOV43.75，stop还原。原key时刻0/2不变；已有轨道UI仅列key，无固定覆盖选项；mock模型1次、真实模型与用户库写入0（`.rscode/execution-camera-flow-browser.json`）。仍是隔离宿主apply/采样，不是生产Stage发布或舒寒剧情验收；未提交推送，不改H3模板，不上调完成度。

- 已有动作根走位修订：核对现有执行草稿入口后补ExecutionPathEditor，实际对象/clip资源核对通过的已有beat可局部编辑起终点XZ/yaw，再明确写入。仅改本段from/to/yaw，保留来源索引、区间、clip、timing、其他actor/机位及blockers；完整validateShotExecution拒前后段断接、多人根轨迹近距、坐标越界及未知字段，不自动移动邻段。9项新测试含共享sampleExecutionActors读到新路径、前后邻段拒绝、多人碰撞拒绝、未知字段/空值/越界拒绝、显式写入/父变化重置/禁用。新增Panel集成验证buffer→暂存→精确撤销且无网络/应用，Panel44/44。
  - 定向Action+Panel测试首次exit1：61通过1失败，旧writeTiming夹具使用首个fieldset button，新增走位fieldset后误点走位写入。将该辅助选择器精确限定到既有“时间适配”aria区，保留所有原断言，不改产品逻辑，Action19/19通过；该轮旧预检测试仍出现act warning，如实保留。全量独立Vitest125文件1346/1346 exit0，Vite build exit0（`.rscode/execution-path-{tests,build}.log`），不是npm test或完整TS验收。
  - 技术Chromium组合链：已有实际片段beat终点X=1→填1001明确拒绝→填2并显式写入→设有限窗口0.1/.5→暂存→预检→另行确认→real apply/shared sampler。全程无手写JSON，预检commits0且未确认应用禁用，确认commits1；.5秒rootX=.5且骨姿改变/FOV45，stop还原骨姿/根/FOV60；原start0/end2及clip元数据保留，mock模型1次、真实模型/用户库写入0（`.rscode/execution-path-flow-browser.json`）。依旧是隔离宿主，不冒称生产Stage发布、舒寒真实动作语义或视觉验收，不上调完成度；未提交推送，不动H3模板与用户服务。

- 布景执行变换修订：核对原adapter/apply新增与复用对象链后，新增ExecutionObjectEditor，仅改plan.objects已有唯一ID声明的position/rotation/scale，复用适配器原objectSchema（导出validateStudioExecutionObject，不另建schema）。保留id/name/asset_id、来源/资源修订、动作/机位/阻塞及其他对象；拒重复ID、未知字段、非有限/空值和位置±1000/旋转±2π/scale0.001–1000越界。不新增声明/猜身份/替换素材，空objects提示走原场景入口，不自动创建。11项组件测试全部通过；Panel新增buffer→写入→暂存→精确撤销/no requests/apply，45/45通过。
  - 新增真实apply组合测试：人工改目录新增布景与已有对象变换后，预检commit0、旧对象未动；最终batch含1新增/1update，新几何position[35,1,30]/rotationY.5/scale[1,2,1]与旧对象更新声明精确匹配。与技术骨骼动作/推进轨道共享采样：.5秒rootX.25、骨姿变化、cameraZ5.5/FOV43.75，stop还原；spy port未冒充Stage实际更新发布。apply15/15通过。
  - Chromium生产Panel技术链全程无手写JSON：scaleY0明确拒绝，布景positionX35/rotationY.5/scaleY2写入→暂存→预检→另行确认→真实目录几何实例化→隔离宿主commit→共享采样。预检commits0且应用仍须确认；确认commits1，实例变换[35,0,30]/[0,.5,0]/[1,2,1]保持，技术actor骨姿/根位移/相机生效并stop还原；mock模型1次、真实模型/用户库写入0（`.rscode/execution-object-flow-browser.json`）。不代表生产Stage事务或剧情/视觉通过。全量独立Vitest126文件1359/1359 exit0、Vite build exit0（`.rscode/execution-object-{tests,build}.log`）；未做npm test/完整TS验收。变更UTF-8无BOM、diffcheck通过，未提交推送，用户H3模板与18000服务未动；舒寒场76仍未验收，不上调完成度。

- 空布景草稿的执行适配：新增ExecutionObjectAuthor，复用资源检查中deep-clone的实际StudioExecutionContext；草稿revision必须匹配。可明确选择现有对象加入其原身份/变换（不是克隆或改名），或从当前真实catalog:素材选项中人工命名新ID/name，以明示中性变换加入，再由原变换表单摆放。不自动补资产、创建角色、绑定动作或清阻塞；不允许object:素材克隆、现有/草稿ID占用、重复/畸形声明、超过4096对象/2MiB。所有操作仅写JSONbuffer，复用暂存/撤销、预检和最终确认事务，不改提示词或后端。
  - 组件13/13，包括空objects起步加入真实catalog并改变换→真实预检commit0→apply新增几何+复用update精确匹配、现有对象精确保留、重复/未知资源/空名称/ID占用/4096上限/陈旧revision拒绝、表单显式写入及父变化重置。Panel新增组合测试验证资源捕获后原对象name/position原位变化不会污染待审快照，加入旧对象与目录新对象→一次暂存→精确撤销，无额外请求/capture/应用，46/46通过；旧预检act warning仍在定向结果中，如实保留。
  - Chromium生产Panel从objects:[]开始：检查真实资源→选实际目录→新ID冲突明确拒绝→人工新ID/name→加入→变换X35/Z30/rotationY.5/scaleY2→暂存→预检→另行确认→目录几何实例化→共享动作/相机采样。无手写JSON；预检commits0且仍需确认，确认commits1，几何[35,0,30]/[0,.5,0]/[1,2,1]精确保留，技术骨姿/根位移/机位生效并stop还原。mock模型1次、真实模型/用户库写入0（`.rscode/execution-object-author-browser.json`）；不是生产Stage发布或舒寒剧情/视觉验收。全量独立Vitest127文件1373/1373 exit0，Vite build exit0（`.rscode/execution-object-author-{tests,build}.log`）；未声称npm test/完整TS通过，未提交推送，未动H3模板/用户服务，不上调完成度。

- 多段共享转折点可编辑链路：发现单段走位表单无法移动多段中间共享端点，因任何一段先改都会被既有衔接校验拒绝。保留默认单段严格行为，增加默认未勾选的显式同步选择，明确显示会修改的前段to/后段from，仅在原完整执行合法时同一深拷贝事务改共享端点；不移动邻段其他端点/朝向、不改任何区间/sourceIndex/clip/timing/其他actor/camera，不修原断接或删除未知字段。最终完整validateShotExecution仍拒多人根轨迹近距等，失败零写入；父稿变化重置选择，仍须暂存/预检/人工确认。
  - Path14/14（新增5项覆盖中段双端点同步、首尾单邻段、未知邻段/原断接拒绝、新邻段轨迹碰撞拒绝、显式选择/写入/reset），Action20/20含原子JSON精确差异保留其余声明。真实apply新增组合测试保留原2段action_timeline及sourceIndex/有限窗口，通过预检commit0→apply1次→共享骨骼sampler .5/1/1.5/.5秒：XZ(1,.5)/(2,1)/(1.5,.5)/(1,.5)，重复时刻骨姿一致，stop骨姿/根/FOV还原，apply16/16。
  - Chromium生产Panel技术链：原2段0→.5→1，单改首段终点2默认拒绝断接；明确勾选同步后提示“第2段起点→本段终点”，一次写入/暂存/预检再另行确认，最终2段0→2→1、时间0–1/1–2与clip不变。预检commits0且仍需确认、确认commits1，.5秒rootX1/骨姿变化/FOV45、stop还原；无手写JSON、mock模型1次、真实模型/用户库写入0（`.rscode/execution-shared-waypoint-browser.json`）。隔离宿主不是生产Stage发布或舒寒语义/视觉验收。全量独立Vitest127文件1380/1380 exit0、Vite build exit0（`.rscode/execution-shared-waypoint-{tests,build}.log`），不等于npm test/完整TS验收；未提交推送，H3模板/用户服务不动，不上调完成度。

- 待审执行成果本地保存/恢复完整链路：核查原有场景归档仅保存应用后场景，不能替代面板内待审plan。新增executionDraftFile旁档v1（ADR0023先补），显式导出已暂存plan与完整人工建景要求，严格信封/2MiB UTF8限额/项目场次来源修订，保留blockers和未解决要求，不含确认状态、预检、资源二进制或撤销。文件选择只进本地缓冲；显式恢复两次GET权威source及两次captureContext核对原文、updated_at、全部镜头投影、有效状态、source_hash/context_revision，不改写hash/revision或自动重绑。失败保原稿；成功清旧确认、预检、undo、资源检查，仍经原修订/预检/人工应用。未引localStorage/新服务/生成调用，未改提示词。
  - codec/真实恢复守卫16/16：未知字段/假确认、身份/大小、错误来源、第二次来源/资源变化、await后失效、未解决要求精确保留及其来源拒绝。Panel54/54（新增8）覆盖真实Blob导出→来源重读清草稿→恢复（无二次模型）→真实预检→重新确认、失败保原稿/清确认、切源/disabled/unmount迟到丢弃、文件只缓冲/大小预检查、清undo/资源检查及迟到文件读取丢弃。
  - Chromium生产Panel导出1796B Blob，与原plan精确等价、不含acknowledged；重新读取来源清稿，夹具以原Blob字节构造File经生产file-input读入，明确恢复→真实预检commit0且apply仍禁用→另行确认commit1→共享sampler .5秒rootX.25/骨姿变化/FOV45，stop还原，mock模型总计1/真实模型0/用户库写0（`.rscode/execution-draft-file-browser.json`）。夹具拦截下载并以DataTransfer注入File，未验原生系统选择器或磁盘保存，不冒称刷新后资源身份不变；跨场景重载UUID变化明确拒绝，仍需原场景资源，不是自动恢复场景。隔离宿主不代表生产Stage发布或舒寒语义/视觉验收。
  - 全量独立Vitest128文件1404/1404 exit0，Vite build exit0（`.rscode/execution-draft-file-{tests,build}.log`）；非npm test/完整TS通过。未提交推送，H3模板、18000/8188及外部数据未动，不上调整体完成度。

- 运镜中间帧完整执行修订：核查既有底层camera.keys已支持2–64帧，但待审UI只能两点创建/原帧姿态修改，无法补转折和节奏。ADR0023先扩后复用原编辑器/JSONbuffer与采样器，明确选相邻区间，人工填严格内部时刻和七个机位数值插入；中间帧可单独改时或删除，首尾保护，不排序/修复旧坏轨道，不自动推测中间姿态，不改固定机位/动作/对白/来源/阻塞。原完整execution和拟稿均validateShotExecution；删帧后新邻段穿焦点仍拒绝，失败零写入。
  - Camera18/18（新增5）：插入/改时/删除精确差异保留其他声明，首尾/空值/越界时间保护、未知旧字段/坏actor/64帧上限、删安全绕行导致新插值穿焦点拒绝、表单显式写入/reset/disabled。Panel55/55新增实际buffer插入→改时→删除→暂存→精确undo，零额外请求/应用；apply17/17新增真实预检commit0→apply1→.75/1.5/2.25/.75秒逐坐标/FOV/target断言及stop还原，3秒镜长不变、删除后精确原轨道。
  - Chromium生产Panel从已有技术动作/固定机位开始，创建两点轨道；插帧at2（区间终点）明确拒绝，人工填.75秒位置[6,3,5]/target[0,1,0]/FOV50→插入→明确改时1秒→暂存→预检→另确认→real apply/sharedsampler。预检commit0且仍需确认；确认commit1，帧时刻0/1/2，.5/1/1.5/.5相机位置[5,3,5.5]/[6,3,5]/[5,3,4.5]/[5,3,5.5]、FOV47.5/50/47.5/47.5，actor根X.25/.5/.75/.25与骨姿变化，stop还原。无手写planJSON，mock模型1次/真实模型0/用户库写0（`.rscode/execution-camera-middle-browser.json`）；技术隔离宿主不是生产Stage发布或舒寒剧情/遮挡/视觉验收。
  - 全量独立Vitest128文件1411/1411 exit0、Vite build exit0（`.rscode/execution-camera-middle-{tests,build}.log`）；非npm test/完整TS验收。未提交推送、未动用户模板/服务/外部数据，不上调完成度。

- 自由动作区间编辑到播放：核查已有片段、有限窗口、走位表单均不改镜内start/end，已有自由段只能手改JSON。ADR0023先补，新增ExecutionIntervalEditor复用实际对象/clip核对入口与原validateShotExecution，明确填写本段起止；原镜ID/时长必须匹配、action_timeline缺失/null/[]且beat无sourceIndex。有原动作时间轴时全部只读，包括错误漏sourceIndex的稿，不改来源时间轴/镜长/对白。原与拟稿完整验证，拒重叠、越镜界、有限clip窗口不足、新多人近距；不自动动邻段/调速/补空隙表演，其他字段和阻塞不变，父稿变化重置，仍经暂存/undo/预检/人工确认。
  - 组件10/10：精确差异/根端点保持，三种无时间轴值、有原时间轴/错sourceIndex拒绝、来源身份/时长/重复ID拒绝、数值与有限窗口、邻段重叠/原未知字段拒绝、改时导致两actor交叉近距拒绝、explicit/reset/disabled/provenance-lock。Action既有20/20，Panel57/57新增自由段暂存→精确undo/有原时间轴锁定两例，零额外网络/应用；apply18/18新增真实预检commit0→apply1→0/.25/.5/1.75/2/.5秒根X0/0/(1/6)/1/1/(1/6)、骨姿重复一致、FOV45和stop还原，镜长2秒及timing.1/.5保留。
  - Chromium生产Panel真实资源检查→已有技术动作稿→区间.25/2.1越镜界明确拒绝→.25/1.75显式写→另设有限clip窗口入点.1/速率.5→暂存→预检commit0且apply仍禁用→另确认commit1→真实apply/sharedsampler；上述六时刻根轨迹与骨姿/机位生效、重复seek一致、stop还原，shotEnd2，mock模型1/真模型0/用户库写0，无手写planJSON（`.rscode/execution-interval-browser.json`）。空隙仅沿用既有根端点与片段采样保持，不当作新增idle表演；技术隔离宿主不是生产Stage发布或舒寒剧情/视觉验收。
  - 全量独立Vitest129文件1424/1424 exit0、Vite build exit0（`.rscode/execution-interval-{tests,build}.log`）；非npm test/完整TS验收。未提交推送、未动H3模板/18000/8188或外部数据，不上调完成度。

## 本轮缺陷修复与真实浏览器收尾

用户确认补充现有ADR后实施，详见ADR-0051/0052/0053。修复目录把子ZIP误作总ZIP、遍历预算失效、ZIP结尾注释长度未检查、WebM加载监听竞态/首帧seek等待/零尺寸假通过/部分失败假成功/资源释放，以及D6遮挡深度清除与遮挡物计入主体像素的真实缺陷。E11补不可变快照、操作锁、epoch/指纹守卫及multipart来源关联确认，改正“逐字节等价”口径。

- 独立全量Vitest最新exit0：119文件1233/1233，日志 `.rscode/final-source-race-full.log`（上一阶段116文件1191/1191保留）；最终Vite build exit0，`.rscode/final-source-race-build.log`。另修同步编辑指纹的真实竞态：最后一次资源复核之后、来源GET等待期间修改关键帧，原Stage元数据指纹仍不变，回归先exit1（promise resolved instead of rejecting）证实旧稿可被发布。Stage指纹改读clip.toJSON内容后，实际生产指纹→applyStudioExecution测试拒绝且commit=0；不增加重复异步检查。完整动作数据每次读取有额外成本，本轮未作大型多角色性能结论。资源revision新增本地动作轨道内容指纹，原位改关键帧数值/时间/绑定名/插值/混合模式也会失效；首个await前冻结，轨道不进入模型context。6项回归先exit1复现指纹不变，修后9/9资源测试通过；另补3项真实captureStudioExecutionContext→applyStudioExecution边界回归，审阅后/暂存期间原位修改关键帧均拒绝且commit为0，未变对照commit恰好1次，应用测试11/11通过（本轮仅增测试，无新产品改动）；不代表骨架/剧情语义通过。动作目录绑定补同名歧义拒绝：重复Bone、同名非骨节点、多骨架同名均不可绑定，显示具体歧义名，不改名或自动重定向；4项新增回归先exit1复现后全部通过，原存档72项与本地骨骼播放回归仍通过。这是结构校验，不是剧情资源齐备；`go -C backend test ./internal/service -run 'SceneArchive|PrevisRevision' -count=1` ok。不是npm test通过，也不是完整TS类型检查。
- 真实Chromium：D6无遮挡/全挡/半挡/主体互挡数值正确，状态恢复断言通过；真实VP8的0/0.5/1秒解码成功；真实OPFS目录结构通过、坏manifest拒绝、测试目录已删除。截图 `screenshot-1795859078433.png`。
- 真实挂载Stage：64对象/2镜v6，经独立内存库+临时存档目录保存→回读→importSceneText重建→再次保存；12项可编辑字段严格相等，相机差1.7763568394002505e-15（明确1e-9容差，非逐字节一致）；F5 draw calls79→17、CPU中位3→2ms、32×18像素差0。用户数据库未写入。测试HTTP服务已停止，Vite端口5179已释放。
- 真实API只读核查又发现导演来源面板没有解包 `{shots: [...]}`，导致误报“没有已有导演镜头”。新增生产信封回归先复现exit1，网络边界解包后16/16及全量通过，兼容旧数组，不改原测试期望。ADR-0023已补充；不接Seedance，本地编辑预演+既有MiniMax-H3视频链路不变。
- 舒寒真实内容继续验证：修正桃花林/桃林字面词表漏项，新增2项回归先exit1复现、修复后62/62。产品真实Stage的场次76原文显示2次提及，UTF-16 [5,8)/[65,67)，不合并身份/数量。新增独立只读执行资源核查，来源面板20/20；实际空Stage为11750目录资产/0对象/0已挂片段，载入现有素材9 GLB后为11751/1/0，明确报1个无片段对象。两份现存GLB实际字节元数据均0 skins/0 animations，不冒充角色表演资源。浏览器11次API请求全GET，未保存/生成/调用模型；证据 `.rscode/shuhan-resource-evidence.json`。仍缺真实角色与动作绑定，不将此当动画完成。
- 舒寒首尾状态防静止替代：真实镜头39–42的performance为空而首尾状态不同，旧适配器可能漏报。前后端同时新增无motion/非空actors时的保守阻塞，允许逐字状态依据；新增5项前端回归先测得2项失败（静止稿错误可播放、状态依据被拒），修复后适配器17/17、应用8/8；Go StudioExecution测试exit0（含5个状态子用例），go build ./... exit0。真实Chromium只GET场次76，用明确标注的人工静止负例经过生产适配器，4镜全部出现状态阻塞、shotPlan:null。未调用模型/写用户库，不能称已做出动作。证据 `.rscode/shuhan-state-guard-evidence.json`。
- 舒寒全项目来源一致性：真实浏览器GET扫描33场，旧18000服务为0/33匹配，差异限定在dialogue_fragments与跨镜连续标记。后端执行来源复用GetSceneShots及ResolveDialogueFragments，序列化完整只读投影、hash覆盖该投影，未忽略字段。隔离回归验证两端逐字段相等、对白变化hash失效、越界对白拒绝、连续标记不写回数据库。最初回归exit1复现缺片段；补片段后发现测试参考未走GetSceneShots，修正参考后再次exit1揭露连续标记漏补，产品统一读取函数后通过，不将前次局部通过当完整通过。mode=ro读取真实库，最终READ_ONLY_SOURCE_PROJECTION_PASS=33（含连续标记）；前端新增4项验证投影一致才请求规划、description/对白片段/连续标记任一变化仍阻塞，Panel24/24。Go StudioExecution测试及go build ./... exit0。当前用户18000旧进程未重启，真实HTTP新版本验收仍待更新该服务，不能把直接只读测试称为线上已生效。无模型、生成、用户库写入。
- 本地真实骨骼技术夹具混合v7：createRiggedPerson + 本地cc0Walk（1.333333373秒、24轨）+ 一个远离演员的卧室recipe，2镜4秒；真实Stage文件载入→隔离HTTP#1→回读重建→#2，13项可编辑字段严格一致。真实播放头定位第1镜1秒、第2镜3秒，停止后保存#3仍13项一致。不是舒寒角色/剧情语义验收；截图只覆盖控制面板，不能据此判定人物外观。后续已完成骨姿数值复核：新隔离真实Stage存档#1经GLTFLoader及restoreAnimationClips重建，24骨24轨在0/.5/1/3/.5秒采样，rootX为0/.25/.5/1.5/.25；0到.5秒骨局部分量最大差0.572914084593005，同一时刻随机跳帧骨姿严格一致、stop后所有骨姿与根位移还原。新增localSkeletonPlayback.spec.ts持久回归通过（资源克隆还原，不冒称单测包含GLTF往返）。临时夹具entries回调首次重建对象引用曾被采样器拒绝，现已固定引用。另有服务生命周期失败：第三隔离服务数值检查完成后仍超600秒退出1，随后POST stop为fetch failed；不重试同一超时方案。第二服务POST stop返回204的历史证据保留。证据 `.rscode/skeleton-v7-browser-evidence.json`。未修改产品代码、模型提示词、用户库或模板。
- 如实保留失败：目录合成包初版把bytes字段传入要求data的ZIP函数，已修正；WebM回归参数表初版被it.each拆成标量，已修fixture；旧WebM越界时刻期待成功、D6绿色缓冲/调用次数断言不符合修正契约，已明确修改而非宣称原测试一直通过；第一次手工浏览器服务未及时停止，命中Go默认10分钟超时，后续显式停止的生命周期检查exit0。

仍未完成：A/B/C真实剧情Stage目视验收；D6真实剧情感知可见性；真实用户资产与骨骼片段的混合v7浏览器覆盖（含双镜头/GLB走位的混合v7已完成：真实Stage→隔离HTTP→重建→再保存，13项严格相等；24/72帧真实播放头分别为第1镜1秒/第2镜3秒，停止后再次保存仍相等，证据 `.rscode/v7-shots-browser-evidence.json`，非剧情验收）；G6原生系统下载目录选择器人工验收；屏幕帧率结论（GPU毫秒查询已实现并实测）；音频通路仍为0。D3–D6均非视觉批准，真实模型建议未自动采纳。所有改动未暂存、未提交、未推送，用户H3模板未修改。
