package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// TextProvider 文生文 provider 接口（抽象火山 / llama.cpp / OpenAI 等多种后端）
type TextProviderCapability struct {
	Provider                 string `json:"provider"`
	MultimodalMessages       bool   `json:"multimodal_messages"`
	FirstFrameGroundedPolish bool   `json:"first_frame_grounded_polish"`
}

// TextImage is one image already validated and encoded for a text model request.
type TextImage struct {
	MIME string
	Data []byte
}

func (i TextImage) dataURL() string {
	return "data:" + i.MIME + ";base64," + base64.StdEncoding.EncodeToString(i.Data)
}

// MultimodalTextProvider is optional. A provider must explicitly implement it, and the user must
// turn on SettingTextVisionEnabled, before image data is sent. Vision support is never guessed
// from the model name; a wrong setting surfaces as the provider's own API error.
type MultimodalTextProvider interface {
	TextProvider
	SupportsImages() bool
	ChatWithImages(system, user string, images []TextImage) (string, error)
}

var ErrMultimodalUnsupported = fmt.Errorf("selected text provider does not support multimodal messages")

type TextProvider interface {
	// Name 返回 provider 标识名（用于日志和配置显示）
	Name() string
	// Chat 文生文：system 为系统提示词，user 为用户输入，返回模型文本
	Chat(system, user string) (string, error)
	// HealthCheck 检测 provider 连通性
	HealthCheck(ctx context.Context) error
}

// ---------- Llama.cpp (OpenAI-compatible) Provider ----------

// LlamaProviderConfig llama.cpp 服务器配置
type LlamaProviderConfig struct {
	BaseURL string `json:"base_url"` // 例如 http://localhost:8080/v1
	Model   string `json:"model"`
	APIKey  string `json:"-"` // 本地 llama.cpp 可为空；在线 OpenAI 兼容服务使用 Bearer 鉴权
	// ReasoningEffort 为空时不发送，由模型用自己的默认档位（MiniMax-M4/M3.1-Flash 默认 max，最慢）。
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// Configured 判断配置是否完整
func (c LlamaProviderConfig) Configured() bool {
	return c.BaseURL != "" && c.Model != ""
}

// LlamaProvider 本地 llama.cpp OpenAI-compatible 服务器客户端
type LlamaProvider struct {
	db           IGetter
	httpc        *http.Client
	name         string
	baseURLKey   string
	modelKey     string
	apiKeyKey    string
	defaultURL   string
	defaultModel string
	// stream 请求 SSE 流式返回：推理模型先长时间思考，非流式时连接上几十秒没有任何字节。
	stream bool
	// 流式请求不用 http.Client 的整体超时（还在出字也会被切断），改为：
	// idle 内一个字节都没收到才放弃；total 是单次调用上限，须短于前端等待（多为 5 分钟）。
	idle, total  time.Duration
	reasoningKey string
}

const (
	textStreamIdleTimeout  = 90 * time.Second
	textStreamTotalTimeout = 270 * time.Second
)

// textTimeoutError 表示本次调用已等满时限。重试只会让用户再等一遍，所以 Chat 不重试它。
type textTimeoutError struct{ msg string }

func (e textTimeoutError) Error() string { return e.msg }

var (
	errTextIdleTimeout  = errors.New("text stream idle timeout")
	errTextTotalTimeout = errors.New("text stream total timeout")
)

func noTextRetry(ctx context.Context, err error) bool {
	var timeout textTimeoutError
	return ctx.Err() != nil || errors.As(err, &timeout)
}

// idleReader 每读到数据就把空闲计时器往后推；思考片段同样算有动静。
type idleReader struct {
	r     io.Reader
	timer *time.Timer
	d     time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.timer.Reset(r.d)
	}
	return n, err
}

// IGetter 设置读取接口（兼容 VolcClient 的 db 方式）
type IGetter interface {
	GetSetting(key, def string) string
}

// NewLlamaProvider 创建 llama provider
func NewLlamaProvider(db IGetter) *LlamaProvider {
	return newOpenAICompatibleProvider(db, "llama.cpp", SettingLlamaBaseURL, SettingLlamaModel, "", DefaultLlamaBaseURL, DefaultLlamaModel)
}

func NewMiniMaxCodingProvider(db IGetter) *LlamaProvider {
	p := newOpenAICompatibleProvider(db, "MiniMax Coding Plan", SettingMiniMaxBaseURL, SettingMiniMaxModel, SettingMiniMaxAPIKey, "", DefaultMiniMaxModel)
	p.stream = true
	p.httpc = &http.Client{}
	p.idle, p.total = textStreamIdleTimeout, textStreamTotalTimeout
	p.reasoningKey = SettingMiniMaxReasoningEffort
	return p
}

func newOpenAICompatibleProvider(db IGetter, name, baseURLKey, modelKey, apiKeyKey, defaultURL, defaultModel string) *LlamaProvider {
	return &LlamaProvider{db: db, httpc: &http.Client{Timeout: 180 * time.Second}, name: name,
		baseURLKey: baseURLKey, modelKey: modelKey, apiKeyKey: apiKeyKey, defaultURL: defaultURL, defaultModel: defaultModel}
}

// Setting keys for llama provider
const (
	SettingLlamaBaseURL = "llama_base_url"
	SettingLlamaModel   = "llama_model"
	SettingTextProvider = "text_provider" // "volcano" | "llama"
	// SettingTextVisionEnabled is the user's 「当前文本模型支持看图」 switch, "true" or "false" (default).
	SettingTextVisionEnabled = "text_provider_vision"
)

func textVisionEnabled(getter IGetter) bool {
	return getter != nil && getter.GetSetting(SettingTextVisionEnabled, "false") == "true"
}

const (
	DefaultLlamaBaseURL = "http://localhost:8080/v1"
	DefaultLlamaModel   = "qwen3.5-9b"
	DefaultTextProvider = "volcano" // 默认使用火山引擎

	SettingMiniMaxAPIKey  = "minimax_coding_api_key"
	SettingMiniMaxBaseURL = "minimax_coding_base_url"
	SettingMiniMaxModel   = "minimax_coding_model"
	DefaultMiniMaxModel   = "MiniMax-M2.5"
	// SettingMiniMaxReasoningEffort 是 MiniMax 的思考深度（OpenAI 兼容 reasoning_effort），空值表示不发送。
	SettingMiniMaxReasoningEffort = "minimax_coding_reasoning_effort"
)

// ValidReasoningEffort 只接受 MiniMax 文档列出的档位；none 会被接口拒绝，所以不在其中。
func ValidReasoningEffort(value string) bool {
	switch value {
	case "", "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

// Config 从平台设置读取 llama.cpp 配置
func (l *LlamaProvider) Config() LlamaProviderConfig {
	get := func(key, def string) string {
		if l.db != nil {
			if v := l.db.GetSetting(key, ""); v != "" {
				return v
			}
		}
		return def
	}
	apiKey := ""
	if l.apiKeyKey != "" {
		apiKey = get(l.apiKeyKey, "")
	}
	effort := ""
	if l.reasoningKey != "" {
		if value := strings.TrimSpace(get(l.reasoningKey, "")); ValidReasoningEffort(value) {
			effort = value
		}
	}
	return LlamaProviderConfig{
		BaseURL:         get(l.baseURLKey, l.defaultURL),
		Model:           get(l.modelKey, l.defaultModel),
		APIKey:          apiKey,
		ReasoningEffort: effort,
	}
}

func (l *LlamaProvider) Name() string {
	return l.name
}

// OpenAI-compatible request/response types
type openAIChatReq struct {
	Model           string                 `json:"model"`
	Messages        []openAIRequestMessage `json:"messages"`
	Stream          bool                   `json:"stream"`
	ResponseFormat  *openAIResponseFormat  `json:"response_format,omitempty"`
	ReasoningEffort string                 `json:"reasoning_effort,omitempty"`
}

type openAIResponseFormat struct {
	Type string `json:"type"`
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// openAIRequestMessage carries either a plain string or, for image requests, a list of
// openAIContentPart values.
type openAIRequestMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIChatResp struct {
	Choices []openAIChoice `json:"choices"`
	Error   *openAIError   `json:"error"`
}

type openAIChoice struct {
	Message openAIMessage `json:"message"`
}

type openAIStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Error *openAIError `json:"error"`
}

type openAIMessageContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type openAIError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

const llamaJSONDiscipline = `

【JSON 严格输出规则】
- 所有自然语言内容（包括中文姓名、对白和场景描述）必须完整包含在 JSON 双引号字符串内部；姓名中的任何字都只是普通字符串内容。
- 字符串闭合后只能出现逗号、右花括号或右方括号，禁止在闭合引号后重复姓名、对白或任何其他字符。
- 字符串内部禁止直接换行；需要换行时必须输出转义序列 \\n。双引号和反斜杠也必须正确转义。
- 禁止尾随逗号、注释、Markdown、思考过程和 JSON 对象之外的文本。
- 输出前在内部逐字符检查：结果必须能被标准 JSON.parse 完整解析。最终只输出 JSON 对象。`

func requestsJSONObject(system string) bool {
	lower := strings.ToLower(system)
	return strings.Contains(lower, "json") && (strings.Contains(system, "只输出") || strings.Contains(lower, "output json") || strings.Contains(lower, "json object"))
}

// Chat 文生文：调用 OpenAI-compatible 接口
func (l *LlamaProvider) Chat(system, user string) (string, error) {
	return l.ChatContext(context.Background(), system, user)
}

// ChatContext 与 Chat 相同，但调用方取消（如浏览器放弃等待）时立即中止模型请求。
// 超时和取消不重试：重试只会让用户再等一遍。
func (l *LlamaProvider) ChatContext(ctx context.Context, system, user string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
		}
		started := time.Now()
		log.Printf("[text-chat] provider=%q attempt=%d status=started input_chars=%d", l.name, attempt+1, len([]rune(system))+len([]rune(user)))
		text, err := l.chatOnce(ctx, system, user, nil)
		log.Printf("[text-chat] provider=%q attempt=%d elapsed=%s success=%t output_chars=%d", l.name, attempt+1, time.Since(started).Round(time.Millisecond), err == nil, len([]rune(text)))
		if err == nil {
			return text, nil
		}
		lastErr = err
		if noTextRetry(ctx, err) {
			log.Printf("[text-chat] provider=%q attempt=%d no_retry error=%v", l.name, attempt+1, err)
			break
		}
	}
	return "", lastErr
}

func (l *LlamaProvider) SupportsImages() bool {
	return textVisionEnabled(l.db)
}

// ChatWithImages sends the user text followed by the images as OpenAI image_url content parts.
func (l *LlamaProvider) ChatWithImages(system, user string, images []TextImage) (string, error) {
	if !l.SupportsImages() {
		return "", ErrMultimodalUnsupported
	}
	return l.chatOnce(context.Background(), system, user, images)
}

func (l *LlamaProvider) chatOnce(parent context.Context, system, user string, images []TextImage) (string, error) {
	cfg := l.Config()
	if !cfg.Configured() {
		return "", fmt.Errorf("尚未配置 llama.cpp 服务器地址和模型名，请在「平台设置」中填写")
	}

	wantsJSON := l.name == "llama.cpp" && requestsJSONObject(system)
	if wantsJSON {
		system += llamaJSONDiscipline
	}
	messages := []openAIRequestMessage{}
	if system != "" {
		messages = append(messages, openAIRequestMessage{Role: "system", Content: system})
	}
	if len(images) == 0 {
		messages = append(messages, openAIRequestMessage{Role: "user", Content: user})
	} else {
		parts := []openAIContentPart{{Type: "text", Text: user}}
		for _, image := range images {
			parts = append(parts, openAIContentPart{Type: "image_url", ImageURL: &openAIImageURL{URL: image.dataURL()}})
		}
		messages = append(messages, openAIRequestMessage{Role: "user", Content: parts})
	}

	requestBody := openAIChatReq{Model: cfg.Model, Messages: messages, Stream: l.stream, ReasoningEffort: cfg.ReasoningEffort}
	if wantsJSON {
		// llama.cpp maps OpenAI JSON mode to a grammar-constrained sampler. This
		// prevents ordinary Chinese names such as 雷/舒 from escaping a JSON string.
		requestBody.ResponseFormat = &openAIResponseFormat{Type: "json_object"}
	}
	body, _ := json.Marshal(requestBody)

	base := cfg.BaseURL
	base = strings.TrimRight(base, "/")
	endpoint := base + "/chat/completions"

	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var idle *time.Timer
	if l.idle > 0 {
		// 计时从发请求开始：等响应头也算空闲。
		idle = time.AfterFunc(l.idle, func() { cancel(errTextIdleTimeout) })
		defer idle.Stop()
	}
	if l.total > 0 {
		total := time.AfterFunc(l.total, func() { cancel(errTextTotalTimeout) })
		defer total.Stop()
	}
	// 超时或取消时把底层的 context canceled 换成能看懂的原因。
	failed := func(err error) error {
		switch cause := context.Cause(ctx); {
		case errors.Is(cause, errTextIdleTimeout):
			return textTimeoutError{fmt.Sprintf("%s已 %d 秒没有返回任何数据，已停止等待", l.name, int(l.idle.Seconds()))}
		case errors.Is(cause, errTextTotalTimeout):
			return textTimeoutError{fmt.Sprintf("%s单次调用超过 %d 秒上限，已停止；可在「平台设置」调低思考深度后重试", l.name, int(l.total.Seconds()))}
		case parent.Err() != nil:
			return parent.Err()
		}
		return err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if l.stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	resp, err := l.httpc.Do(req)
	if err != nil {
		if reason := failed(nil); reason != nil {
			return "", reason
		}
		return "", fmt.Errorf("调用%s接口失败: %w", l.name, err)
	}
	defer resp.Body.Close()
	var respBody io.Reader = resp.Body
	if idle != nil {
		respBody = &idleReader{r: resp.Body, timer: idle, d: l.idle}
	}

	if resp.StatusCode != 200 {
		data, _ := io.ReadAll(respBody)
		return "", fmt.Errorf("%s接口返回 %d: %s", l.name, resp.StatusCode, truncateStr(string(data), 300))
	}

	var raw string
	// 服务端可能忽略 stream 参数而返回普通 JSON，按实际 Content-Type 解析。
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		if raw, err = readOpenAIChatStream(respBody, l.name); err != nil {
			return "", failed(err)
		}
	} else {
		data, err := io.ReadAll(respBody)
		if err != nil {
			return "", failed(fmt.Errorf("读取%s响应失败: %w", l.name, err))
		}
		var out openAIChatResp
		if err := json.Unmarshal(data, &out); err != nil {
			return "", fmt.Errorf("解析%s响应失败: %w", l.name, err)
		}
		if out.Error != nil {
			return "", fmt.Errorf("%s接口错误: %s", l.name, out.Error.Message)
		}
		if len(out.Choices) == 0 {
			return "", fmt.Errorf("%s未返回内容（原始响应: %s）", l.name, truncateStr(string(data), 200))
		}
		raw = out.Choices[0].Message.Content
	}
	content := stripThinkBlocks(raw)
	if content == "" {
		return "", fmt.Errorf("llama.cpp 仅返回了思考内容，未返回最终答案")
	}
	return content, nil
}

// readOpenAIChatStream 拼接 SSE 流中的 delta.content。流在收到 finish_reason 或 [DONE]
// 之前断开时报错，不把半截输出当作完整答案返回。
func readOpenAIChatStream(body io.Reader, name string) (string, error) {
	var content strings.Builder
	finished := false
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			finished = true
			break
		}
		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return "", fmt.Errorf("解析%s流式响应失败: %w", name, err)
		}
		if chunk.Error != nil {
			return "", fmt.Errorf("%s接口错误: %s", name, chunk.Error.Message)
		}
		for _, choice := range chunk.Choices {
			content.WriteString(choice.Delta.Content)
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				finished = true
			}
		}
		// finish_reason is already a terminal signal. Some gateways keep the
		// SSE connection open without [DONE]; waiting for EOF discards a complete
		// answer on client timeout and makes Chat submit the entire request again.
		if finished {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("读取%s流式响应中断: %w", name, err)
	}
	if !finished {
		return "", fmt.Errorf("%s流式响应未正常结束（已收到 %d 字符）", name, content.Len())
	}
	return content.String(), nil
}

// stripThinkBlocks 清除 Qwen 推理模型可能混入 content 的 <think>...</think>，避免干扰 JSON 解析。
func stripThinkBlocks(content string) string {
	content = strings.TrimSpace(content)
	for {
		start := strings.Index(content, "<think>")
		if start < 0 {
			break
		}
		endRel := strings.Index(content[start+len("<think>"):], "</think>")
		if endRel < 0 {
			content = strings.TrimSpace(content[:start])
			break
		}
		end := start + len("<think>") + endRel + len("</think>")
		content = strings.TrimSpace(content[:start] + content[end:])
	}
	return content
}

// HealthCheck 检测 llama.cpp 连通性
func (l *LlamaProvider) HealthCheck(ctx context.Context) error {
	cfg := l.Config()
	if !cfg.Configured() {
		return fmt.Errorf("未配置 llama.cpp 服务器")
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	base = strings.TrimSuffix(base, "/v1")
	healthURL := base + "/health"

	req, err := http.NewRequestWithContext(ctx, "GET", healthURL, nil)
	if err != nil {
		return err
	}
	resp, err := l.httpc.Do(req)
	if err != nil {
		return fmt.Errorf("llama.cpp 服务器连接失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("llama.cpp 服务器返回 %d", resp.StatusCode)
	}
	return nil
}

// TestText 测试 llama.cpp 文生文连通性
func (l *LlamaProvider) TestText() (string, error) {
	text, err := l.Chat("你是连接测试助手。", "请只回复两个字：正常")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
}

// ---------- TextProviderFactory: 根据配置动态选择 provider ----------

// TextProviderFactory 文生文 provider 工厂，根据设置动态创建 provider
type TextProviderFactory struct {
	getter     IGetter // 读取配置
	volcGetter IGetter // VolcClient 的 db 方式（向后兼容）
}

// NewTextProviderFactory 创建 provider 工厂
func NewTextProviderFactory(getter IGetter) *TextProviderFactory {
	return &TextProviderFactory{getter: getter, volcGetter: getter}
}

// Name 返回当前配置选中的 provider 名称。
func (f *TextProviderFactory) Name() string {
	return f.Create().Name()
}

// Chat 每次请求时读取当前 provider 配置，因此设置切换后无需重启或替换 ProjectService 引用。
func (f *TextProviderFactory) Chat(system, user string) (string, error) {
	return f.Create().Chat(system, user)
}

// ChatContext 让支持取消的 provider 随 ctx 中止；不支持的（火山）退回 Chat。
func (f *TextProviderFactory) ChatContext(ctx context.Context, system, user string) (string, error) {
	provider := f.Create()
	if p, ok := provider.(interface {
		ChatContext(context.Context, string, string) (string, error)
	}); ok {
		return p.ChatContext(ctx, system, user)
	}
	return provider.Chat(system, user)
}

// HealthCheck 检查当前配置选中的 provider。
func (f *TextProviderFactory) HealthCheck(ctx context.Context) error {
	return f.Create().HealthCheck(ctx)
}

func TextProviderCapabilities(provider TextProvider) TextProviderCapability {
	capability := TextProviderCapability{}
	if provider == nil {
		return capability
	}
	capability.Provider = provider.Name()
	multimodal, ok := provider.(MultimodalTextProvider)
	capability.MultimodalMessages = ok && multimodal.SupportsImages()
	capability.FirstFrameGroundedPolish = capability.MultimodalMessages
	return capability
}

func (f *TextProviderFactory) Capabilities() TextProviderCapability {
	return TextProviderCapabilities(f.Create())
}

// SupportsImages reports whether the currently selected provider may receive images.
func (f *TextProviderFactory) SupportsImages() bool {
	return f.Capabilities().MultimodalMessages
}

// ChatWithImages routes an image request to the currently selected provider.
func (f *TextProviderFactory) ChatWithImages(system, user string, images []TextImage) (string, error) {
	multimodal, ok := f.Create().(MultimodalTextProvider)
	if !ok || !multimodal.SupportsImages() {
		return "", ErrMultimodalUnsupported
	}
	return multimodal.ChatWithImages(system, user, images)
}

// Create 返回当前选中的 TextProvider
func (f *TextProviderFactory) Create() TextProvider {
	provider := f.getter.GetSetting(SettingTextProvider, DefaultTextProvider)
	switch provider {
	case "llama":
		return NewLlamaProvider(f.getter)
	case "minimax_coding":
		return NewMiniMaxCodingProvider(f.getter)
	case "volcano", "":
		// VolcClient 也实现 TextProvider 接口（通过适配）
		return &VolcTextAdapter{volc: NewVolcClientFromGetter(f.volcGetter)}
	default:
		// 未知 provider，回退到火山引擎
		return &VolcTextAdapter{volc: NewVolcClientFromGetter(f.volcGetter)}
	}
}

// VolcTextAdapter 将 VolcClient 适配为 TextProvider 接口
type VolcTextAdapter struct {
	volc *VolcClient
}

func (a *VolcTextAdapter) Name() string {
	return "火山引擎 Ark"
}

func (a *VolcTextAdapter) Chat(system, user string) (string, error) {
	return a.volc.Chat(system, user)
}

func (a *VolcTextAdapter) SupportsImages() bool {
	return textVisionEnabled(a.volc)
}

func (a *VolcTextAdapter) ChatWithImages(system, user string, images []TextImage) (string, error) {
	if !a.SupportsImages() {
		return "", ErrMultimodalUnsupported
	}
	return a.volc.chatOnce(system, user, images)
}

func (a *VolcTextAdapter) HealthCheck(ctx context.Context) error {
	cfg := a.volc.Config()
	if !cfg.Configured() {
		return fmt.Errorf("未配置火山引擎 API Key")
	}
	// 通过 TestText 简单验证连通性
	_, err := a.volc.TestText()
	return err
}

// NewVolcClientWithGetter 从 IGetter 创建 VolcClient（用于 TextProviderFactory）
func NewVolcClientWithGetter(getter IGetter) *VolcClient {
	return &VolcClient{
		getter: getter,
		httpc:  &http.Client{Timeout: 120 * time.Second},
	}
}

// Alias for backward compatibility
var NewVolcClientFromGetter = NewVolcClientWithGetter
