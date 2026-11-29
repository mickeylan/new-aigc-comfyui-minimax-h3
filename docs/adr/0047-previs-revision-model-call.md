# ADR-0047 观察报告 → 受控修订建议的模型调用（A3/B3）

- 日期：2026-11-28
- 状态：已实现并完成一次真实模型调用（MiniMax Coding Plan，HTTP 200，耗时 5.33s）
- 批准来源：用户在“A/B/C 三条路”选择中明确选择 **A 接入真实模型调用（P0 核心）**，并知悉会消耗额度、会把观察报告 JSON 发给模型。

## 背景

`docs/previs-revision-prompt-v1.md` 的“观察报告→修订建议”提示词此前已逐字获批，但只作为文档存在，**未接入任何调用路径**（见 ADR-0024 记录）。A2 已能产出观察报告（时序 PNG + 机位/角色位置 + limitations），B2 已产出离散运行诊断；缺的是把这份报告交给模型、拿回“只是建议”的受控通道。

## 决定

1. 新增只读端点 `POST /api/studio/previs-revision/suggest`（`backend/internal/service/previs_revision.go`），请求体 `{"report": {...}}`，报告必须是 JSON 对象，2 MiB 上限，`DisallowUnknownFields` + 尾随数据检查。
2. 提示词唯一来源是 `const previsRevisionPrompt`，测试 `TestPrevisRevisionUsesApprovedPromptVerbatim` 逐字比对 `docs/previs-revision-prompt-v1.md` 的 ```text 块；任一侧改动即失败，需重新走逐字批准。
3. 响应强约束（违反即 422）：
   - 三个数组必须存在（无内容须 `[]`），`summaries≤24`、`proposals≤16`、`unanswerable≤8`；
   - `finding ∈ {取景,时间,证据缺口,不可判断}`、`kind ∈ {camera-pan,shot-duration,missing-evidence}`；
   - **每条 proposal 必须 `requiresHumanConfirmation:true`**，否则拒绝；
   - `detail/rationale ≤120` 字、`unanswerable ≤80` 字、秒数 `0..86400`；
   - 输出上限 1 MiB，允许 ```json 围栏（复用 `stripH3CodeFence`）。
4. 信封固定 `{"suggestions", "persisted":false, "applied":false, "prompt_version":1, "validation":"schema_and_limits_only", "requires_human_confirmation":true}`——端点在协议层就不可能声明“已应用”。
5. 只读边界：不写计划、不重新观察、不写存档/媒体/事件旁档、不标记 `visuallyApproved`、不触发任何生成任务。
6. 失败语义：无 provider → 503「请先配置已有文本模型服务」；provider 报错 → 502 固定文案（含“请检查「平台设置」中的文本模型 API Key”，**不回显上游错误**，避免泄漏 URL/密钥片段）；响应不合规 → 422；请求非法 → 400。前端 `REVISION_TIMEOUT_MS = 90_000`，`AbortController` 超时后报「修订建议请求超时（N秒），未产生任何修改」。
7. 前端 `frontend/src/studio/scene3d/previsRevisionSuggest.ts` 做第二道校验（信封级 `applied/persisted/validation/requires_human_confirmation` 守卫 + 逐条白名单与长度），并在 await 前后各查一次 `isCurrent`，防止场景或镜头表在请求期间变化后仍把旧建议显示成当前。
8. UI 只在 `PrevisRevisionPanel` 增加“请求模型修订建议（不应用）”按钮：结果显示在 `aria-label="模型修订建议"` 区域，明示“只是建议、不应用、不重新观察、不标记视觉通过”。原有确定性提案与应用路径不变。

## 有意不做

- 不自动应用任何建议（无 apply 端点、无自动改写）。
- 不做像素级判断：模型只看报告文本，报告本身不是像素证据。
- 不把模型返回当作视觉通过；`validation` 只声明“结构+上限”校验。
- 不重试放大：一次请求一次超时，超时即失败，不静默降级为“无建议”。
- 不记录/回显 API Key；不在日志里打印报告全文。

## 验证

| 检查 | 结果 |
|---|---|
| `go test ./internal/service -run PrevisRevision -count=1` | `ok`（7 项：提示词逐字一致、成功返回且不应用、4 类非法输入 400、无 provider 503、8 类不安全/超限 422、围栏 JSON 与空数组、provider 失败仅返回通用 502 且不含 `sk-` 片段） |
| `go build ./...` | exit 0 |
| `vitest run --root frontend`（全量） | exit 0 · 106 文件 · 1133/1133 |
| `vite build frontend` | exit 0 |
| 真实端点（本机 18000，`go run .`） | 曾得到 **502**「…请检查「平台设置」中的文本模型 API Key 后重试（本次未产生任何修改）」。**根因已定位**：`go run .` 把二进制编译到 `go-build` 临时目录，配置按可执行文件目录解析 `data/console.db`，于是打开了该临时目录下的**空库**（日志：`[config] sqlite=C:\\Users\\…\\go-build\\…\\data\\console.db`），settings 无 `text_provider` → 默认火山适配器无 Key。工作区 `backend/data/console.db` 本身**有** `text_provider=minimax_coding` 与 `minimax_coding_api_key`。该 502 是运行方式导致的库错位，不是代码缺陷，也不是“没配 Key” |
| 真实模型调用（工作区库，只读） | `PREVIS_REAL_DB=backend/data/console.db go test ./internal/service -run PrevisRevisionRealModelCall -count=1` → **PASS 12.83s**，`text_provider=minimax_coding key_present=true`，`provider="MiniMax Coding Plan" success=true output_chars=950`，**200**，2 摘要 / 2 建议 / 3 不可判断；与 `f:/test/aa` 那次（5.33s、658 字符、2/2/2）内容不同，属模型**非确定性**，两次都通过同一套 schema+上限校验 |
| 真实 HTTP 调用（产品实例 + 工作区库） | `curl -X POST http://127.0.0.1:18000/api/studio/previs-revision/suggest --data-binary @.rscode/revision-request.json` → **HTTP 200 · 10.03s**，2 摘要 / 2 建议 / 4 不可判断，`applied:false persisted:false`，两条建议分别为 shot-1 `camera-pan`（NDC 1.03 越框）与 shot-2 `missing-evidence`；服务实例 `backend/comfyui-console.exe`（PID 27212，16:26 启动，非本代理启动，未终止），capabilities 显示 `MiniMax Coding Plan, multimodal_messages:true` |
| 真实模型调用（读操作者已配置的库） | `PREVIS_REAL_DB="f:/test/aa/console.db" go test ./internal/service -run PrevisRevisionRealModelCall -count=1` → **PASS 5.34s**：`text_provider=minimax_coding`，`[text-chat] provider="MiniMax Coding Plan" success=true output_chars=658`，端点返回 **200**，2 条 summary / 2 条 proposal / 2 条 unanswerable，全部 `requiresHumanConfirmation:true`，`applied:false persisted:false`。模型确实指出 observation-001 的 NDC x=1.03 越框、shot-2 无证据、连续遮挡与握持闭合不可判断 |

首轮失败（如实保留）：

1. Go 测试首轮 FAIL：“too many summaries”用例用 `strings.Repeat(...,25)` 拼出**尾随逗号**，得到 422「未知字段或无效JSON」而非条数上限；用例改为 `strings.TrimSuffix(..., ",")`（产品未改）。
2. `previsRevisionSuggest.spec.ts` 首轮 3 项失败：① 信封级 `applied:true`/`validation:'trusted'` 未被校验（**真实缺陷**，已在 `requestRevisionSuggestions` 补信封守卫）；② `parseRevisionSuggestions({suggestions:[]})` 期望写错，改传 `[]`。
3. `PrevisRevisionPanel.spec.tsx` 新增 2 项连续失败：缺 `host/root` 初始化 → 加了 setup 后报 `Panel is not defined`（该 spec 导入名是 `PrevisRevisionPanel`）→ 改为 `<PrevisRevisionPanel …>` 后 5/5 通过。

## 真实模型调用的取得方式（关键）

**运行方式陷阱（已实测）**：`go run .` 的二进制在 `go-build` 临时目录，配置按可执行文件目录解析，于是打开的是临时目录下的空库，看起来像“没配 Key”。要用工作区库必须 `cd backend && go build -o ../.rscode/console.exe .` 后从 `backend/` 目录运行（本次未这样做，避免 AutoMigrate 触碰真实库；改用下面的只读门控测试，效果等价且零写入）。

本机工作区的新库没有 `text_provider` 行，所以直接起后端只会拿到 502；已配置的凭据在操作者自己的库里。为在不把 Key 写进仓库、不写操作者数据的前提下验证，补了**环境变量门控的手动测试** `previs_revision_realcall_test.go`：

1. 仅当 `PREVIS_REAL_DB` 指向一个已存在的数据库时运行，否则 `t.Skip`（普通 `go test` 不受影响，实测不带变量时整包 `ok`）；
2. 以 `file:<dsn>?mode=ro` **只读**打开，读出 settings 后实现 `IGetter`，让产品既有 `NewTextProviderFactory` 按真实配置自行构造 provider——测试里没有硬编码 Key，也没有把 Key 打进日志；
3. 直接用真实报告调用 `HandlePrevisRevision`，与产品走完全相同的校验与信封；
4. 结果写 `.rscode/a-revision-real-call.json`（只有模型建议，无凭据）。

## 未完成 / 未验证

- **真实 Stage 目视验收**：观察报告→模型建议→人工采纳→重新观察，目前只在接口与单测层验证；产品 Stage 里点一次按钮并人工判定未做。
- 建议是否“合理”属人工判断：本次模型正确指出越框与证据缺口，但**没有任何建议被采纳**，也没有因此标记视觉通过。
- 不做像素级可见性、不做音轨判断；`validation` 只声明结构+上限校验。