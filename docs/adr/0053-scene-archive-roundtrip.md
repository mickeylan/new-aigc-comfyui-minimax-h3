# ADR-0053 场景 v6/v7 整档保存-回读校验（E11）

- 日期：2026-11-28
- 状态：已实现并验证真实 Stage v6/v7 → 隔离后端 → 回读 → 可编辑重建 → 再导出；未写用户数据库

## 决定

`sceneArchiveRoundTrip.ts` 的 `roundTripSceneArchive(archive, {fetchImpl, name, isCurrent})`：

1. 把舞台导出的整档 JSON `POST /api/scene-archives`（原始 body，≤32MiB），取回自增 id；
2. `GET /api/scene-archives/:id` 读回正文；
3. 用 `canonicalJson`（键排序）逐字符比较，返回 `equal`、`differences`（首个不同位置与两侧片段）、`bytes`、`version`；
4. `isCurrent` 在提交前、保存后、读回后各查一次，场景一变就作废，避免把旧档当当前。

不自动修复差异、不覆盖现有存档、不写媒体。Stage 中的按钮标签明确写「会写入一条存档」，必须由人点击。

## 补充契约（本轮用户确认）

- 规范化 JSON 比较是内容等价，不是原始字节等价；比较提交时的不可变 JSON 快照，不比较等待期间可能被改动的入参。
- Stage 入口使用既有操作锁、播放禁用、来源关联表单；导出前后检查 epoch 与场景指纹，禁止重复点击和旧场景提交。服务端必须确认项目/场次关联。
- 保存回读与 `importSceneText` 重建是两个层次；用隔离场景与隔离后端验证，绝不向用户库写测试档，也不把结构保真称为视觉批准。

## 已知限制

- `canonicalJson`只证明JSON规范化内容等价，不是字节等价，也不证明画面正确。
- 模块默认原始JSON；Stage通过 `uploadBody` 复用 `sceneArchiveFormBody`（名称/项目/场次），并用 `verifyCreated` 确认来源。失败若已写入会提示存档ID，不鼓励重复上传。

## 验证

`sceneArchiveRoundTrip.spec.ts` 9 项：成功往返、键序无关的规范化、键序相同内容不同判不同、保存失败/缺 id/读回失败/读回非 JSON 拒绝、非对象与过期场景拒绝且不发请求、读回期间场景变化作废。全量 1169/1169。

## 真实浏览器验收与剩余边界

真实 Stage 挂载隔离夹具：64个GLB对象、2镜头v6，经真实文件输入触发 `importSceneText`，点击产品“整档保存并回读校验”，后端以 `newTestDB` + `t.TempDir` 存储，创建测试档#1；回读#1经同一文件输入重建，再点击保存得到#2。objects（含身份/变换）、scriptShots、frame、environment等12项严格相等。相机严格相等检查失败，实测仅Y坐标8.000000000000002→8.000000000000004，最大误差1.7763568394002505e-15；按显式1e-9容差判可编辑等价，不声称逐字节相等。另完成真实Stage混合v7往返：1个GLB对象+3个recipe对象（现代卧室、女主1、男主），包含非均匀缩放、隐藏、锁定；隔离HTTP测试档#2→Stage重建→测试档#3，objects/procedural/frame等13项严格相等，相机position最大差0（该v7无镜头表，不能替代v6双镜头验收）。证据 `.rscode/v7-browser-evidence.json`；全程没有写用户数据库。

新增 `sceneArchiveRoundTripRegression.spec.ts` 4项（不可变快照、multipart来源、拒绝未确认关联、保存后场景变化提示ID）与原9项通过。`scene_archive_browser_test.go` 用环境变量门控隔离HTTP服务。首轮人工验证服务忘及时停止，命中Go默认10分钟超时（保留失败日志）；后续以 `-timeout=12m` 启动并显式POST停止，生命周期测试exit0。未把生命周期通过当作产品功能断言。

继续完成含镜头表的混合v7浏览器验收：沿用1个GLB+3个recipe、隐藏/锁定/非均匀缩放，新增2镜/4秒明确GLB走位。真实Stage导入→隔离HTTP档#1→回读重建→档#2，13项（含scriptShots/procedural/objects）严格相等；再用产品24fps定位入口请求24/72帧，真实只读播放头分别显示第1镜全片1秒、第2镜全片3秒，停止还原后保存档#3，同13项仍相等。相机position/target逐分量按1e-9容差检查通过。证据 `.rscode/v7-shots-browser-evidence.json`。此夹具没有骨骼片段/真实剧情，不把播放头信号称作动作或画面正确。

仍未验证：真实用户资产与骨骼片段的完整混合v7浏览器覆盖、剧情目视、音频。用户数据库始终未写入。
