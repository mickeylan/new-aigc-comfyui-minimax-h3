package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// PromptRejectedError means the provider explicitly rejected the submission.
// Other errors are ambiguous: the upstream may already have accepted the work.
type PromptRejectedError struct{ Message string }

func (e *PromptRejectedError) Error() string { return e.Message }

// ComfyClient 与单个 ComfyUI 实例通信
type ComfyClient struct {
	Host string
	Port int
	HTTP *http.Client
}

func NewComfyClient(host string, port int) *ComfyClient {
	return &ComfyClient{
		Host: host,
		Port: port,
		HTTP: &http.Client{Timeout: 30 * time.Second},
	}
}

// instanceProbeTimeout 调度探测（/queue、/system_stats、/object_info）的单次请求超时。
// 失联实例只拖慢对自身的探测，不能让派发长时间等待；测试可调小。
var instanceProbeTimeout = 3 * time.Second

// newComfyProbeClient 调度探测专用客户端，使用短超时。
func newComfyProbeClient(host string, port int) *ComfyClient {
	c := NewComfyClient(host, port)
	c.HTTP = &http.Client{Timeout: instanceProbeTimeout}
	return c
}

func (c *ComfyClient) baseURL() string {
	return fmt.Sprintf("http://%s:%d", c.Host, c.Port)
}

type InstanceLoad struct {
	QueueRunning int   `json:"queue_running"`
	QueuePending int   `json:"queue_pending"`
	VRAMFree     int64 `json:"vram_free"`
	VRAMTotal    int64 `json:"vram_total"`
}

func (c *ComfyClient) Ping() error {
	resp, err := c.HTTP.Get(c.baseURL() + "/system_stats")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}

// GetLoad 查询队列与显存状态
func (c *ComfyClient) GetLoad() (*InstanceLoad, error) {
	q, err := c.getJSON("/queue", map[string]any{})
	if err != nil {
		return nil, err
	}
	load := &InstanceLoad{}
	if qr, ok := q["queue_running"].([]any); ok {
		load.QueueRunning = len(qr)
	}
	if qp, ok := q["queue_pending"].([]any); ok {
		load.QueuePending = len(qp)
	}

	s, err := c.getJSON("/system_stats", map[string]any{})
	if err != nil {
		return nil, err
	}
	if devs, ok := s["devices"].([]any); ok && len(devs) > 0 {
		dev := devs[0].(map[string]any)
		if v, ok := dev["vram_free"].(float64); ok {
			load.VRAMFree = int64(v)
		}
		if v, ok := dev["vram_total"].(float64); ok {
			load.VRAMTotal = int64(v)
		}
	}
	return load, nil
}

// SubmitPrompt 提交工作流
func (c *ComfyClient) SubmitPrompt(workflow map[string]any, clientID string) (string, error) {
	body, marshalErr := json.Marshal(map[string]any{
		"prompt":    workflow,
		"client_id": clientID,
	})
	if marshalErr != nil {
		return "", &PromptRejectedError{Message: "工作流无法编码"}
	}
	// 大型 H3 工作流在显存紧张或 ComfyUI 正在释放模型时，/prompt 的校验响应
	// 可能超过通用查询所用的 30 秒。此时请求可能已被 ComfyUI 接收，过早超时会
	// 把任务误标失败并丢失 prompt_id，后续即使成功也无法同步结果。
	submitHTTP := *c.HTTP
	if submitHTTP.Timeout < 5*time.Minute {
		submitHTTP.Timeout = 5 * time.Minute
	}
	resp, err := submitHTTP.Post(c.baseURL()+"/prompt", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return "", readErr
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("submit prompt failed %d: %s", resp.StatusCode, truncateStr(string(data), 500))
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout {
			return "", &PromptRejectedError{Message: err.Error()}
		}
		return "", err
	}
	var out struct {
		PromptID string `json:"prompt_id"`
		Error    any    `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	if out.Error != nil {
		return "", &PromptRejectedError{Message: fmt.Sprintf("comfy error: %v", out.Error)}
	}
	if strings.TrimSpace(out.PromptID) == "" {
		return "", fmt.Errorf("提交响应缺少 prompt_id，结果未知")
	}
	return out.PromptID, nil
}

// UploadInput sends an input through ComfyUI's API so the selected instance can
// validate and load it even when the console and ComfyUI do not share a filesystem.
func (c *ComfyClient) UploadInput(filename, subfolder string, data []byte) error {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("image", filepath.Base(filename))
	if err != nil {
		return err
	}
	if _, err := part.Write(data); err != nil {
		return err
	}
	_ = writer.WriteField("subfolder", subfolder)
	_ = writer.WriteField("type", "input")
	_ = writer.WriteField("overwrite", "true")
	if err := writer.Close(); err != nil {
		return err
	}
	resp, err := c.HTTP.Post(c.baseURL()+"/upload/image", writer.FormDataContentType(), &body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	response, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ComfyUI input upload failed %d: %s", resp.StatusCode, truncateStr(string(response), 300))
	}
	return nil
}

// DownloadOutput 通过 ComfyUI /view 读取输出，避免假设本地、SSH、Docker 使用同一文件系统路径。
func (c *ComfyClient) DownloadOutput(filename, subfolder, outputType string) ([]byte, error) {
	query := url.Values{"filename": {filename}, "subfolder": {subfolder}, "type": {outputType}}
	resp, err := c.HTTP.Get(c.baseURL() + "/view?" + query.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ComfyUI output download failed %d: %s", resp.StatusCode, truncateStr(string(data), 300))
	}
	return data, nil
}

// Interrupt 中断当前任务
func (c *ComfyClient) Interrupt() error {
	resp, err := c.HTTP.Post(c.baseURL()+"/interrupt", "application/json", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ComfyUI 操作未确认: HTTP %d", resp.StatusCode)
	}
	return nil
}

// InterruptPrompt 只中断指定 prompt：ComfyUI 仅在它正在执行时才中断，不影响其他任务。
func (c *ComfyClient) InterruptPrompt(promptID string) error {
	body, _ := json.Marshal(map[string]any{"prompt_id": promptID})
	resp, err := c.HTTP.Post(c.baseURL()+"/interrupt", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ComfyUI 操作未确认: HTTP %d", resp.StatusCode)
	}
	return nil
}

// DeletePrompt 从队列删除任务
func (c *ComfyClient) DeletePrompt(promptID string) error {
	body, _ := json.Marshal(map[string]any{"delete": []string{promptID}})
	req, _ := http.NewRequest(http.MethodPost, c.baseURL()+"/queue", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ComfyUI 操作未确认: HTTP %d", resp.StatusCode)
	}
	return nil
}

// GetHistory 查询任务结果
func (c *ComfyClient) GetHistory(promptID string) (map[string]any, error) {
	return c.getJSON("/history/"+promptID, map[string]any{})
}

// GetObjectInfo 节点定义缓存
func (c *ComfyClient) GetObjectInfo() (map[string]any, error) {
	return c.getJSON("/object_info", map[string]any{})
}

func (c *ComfyClient) HasNodeClass(classType string) (bool, error) {
	info, err := c.getJSON("/object_info/"+url.PathEscape(classType), map[string]any{})
	if err != nil {
		return false, err
	}
	_, ok := info[classType]
	return ok, nil
}

func (c *ComfyClient) getJSON(path string, fallback map[string]any) (map[string]any, error) {
	resp, err := c.HTTP.Get(c.baseURL() + path)
	if err != nil {
		return fallback, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fallback, fmt.Errorf("GET %s: status %d", path, resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fallback, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return fallback, err
	}
	return out, nil
}
