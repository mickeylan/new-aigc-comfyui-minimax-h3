package service

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"comfyui-console/internal/config"
	"comfyui-console/internal/models"
)

// errNoFreeGPU GPU 全忙时的调度错误：任务保持 pending 排队等待，不判定失败
var errNoFreeGPU = errors.New("所有 GPU 都在执行任务，任务排队等候中")

// errVideoConcurrencyLimit 视频生成并发达到平台设置上限：任务保持 pending 排队等待
var errVideoConcurrencyLimit = errors.New("视频生成并发已达上限，排队等候中")

// TaskService 任务创建、调度、提交、进度跟踪
type TaskService struct {
	cfg         *config.Config
	db          *gorm.DB
	manager     *InstanceManager
	gpuMon      *GPUMonitor
	hub         *Hub
	remote      *RemoteExec
	mu          sync.Mutex
	scheduleMu  sync.Mutex                    // 保证选卡与 GPU 占用登记原子化
	executing   map[string]bool               // task_id -> 执行中标记（防同任务并发执行）
	wsMu        sync.Mutex                    // 保护 wsActive/nodeClasses，避免与 mu 嵌套死锁
	wsActive    map[string]chan struct{}      // task_id -> stop
	nodeClasses map[string]map[string]float64 // task_id -> node_id -> 进度权重
	retryMu     sync.Mutex                    // 保护 retrying
	retrying    map[string]bool               // task_id -> GPU 排队重试循环运行中标记
	// outputDownloader overrides ComfyUI /view fetching for deterministic tests.
	outputDownloader func(task *models.Task) ([]byte, error)
}

func NewTaskService(cfg *config.Config, db *gorm.DB, manager *InstanceManager, gpuMon *GPUMonitor, hub *Hub, remote *RemoteExec) *TaskService {
	return &TaskService{
		cfg:         cfg,
		db:          db,
		manager:     manager,
		gpuMon:      gpuMon,
		hub:         hub,
		remote:      remote,
		executing:   map[string]bool{},
		wsActive:    map[string]chan struct{}{},
		nodeClasses: map[string]map[string]float64{},
		retrying:    map[string]bool{},
	}
}

// comfyHost 返回 ComfyUI 实例所在主机（docker 模式为容器名，远程模式为算力节点 IP，本地模式为本机）
func (s *TaskService) comfyHost() string {
	return s.manager.comfyHostOf(0)
}

// comfyHostForPort 按端口返回实例所在主机（docker 模式下每个实例是独立容器）
func (s *TaskService) comfyHostForPort(port int) string { return s.manager.comfyHostOf(port) }

func (s *TaskService) instanceForTask(task *models.Task) (*models.Instance, error) {
	if task.InstanceID != nil {
		inst, err := s.manager.ByID(*task.InstanceID)
		if err == nil {
			return &inst, nil
		}
	}
	if task.Port != nil {
		inst, err := s.manager.ByPort(*task.Port)
		if err == nil {
			return &inst, nil
		}
	}
	return nil, fmt.Errorf("任务 %s 没有可唯一定位的 ComfyUI 实例", task.TaskID)
}

func (s *TaskService) clientForTask(task *models.Task) (*ComfyClient, error) {
	inst, err := s.instanceForTask(task)
	if err != nil {
		return nil, err
	}
	return NewComfyClient(s.manager.comfyHostOfInstance(*inst), inst.Port), nil
}

func (s *TaskService) comfyHostForTask(task *models.Task) string {
	inst, err := s.instanceForTask(task)
	if err != nil {
		return ""
	}
	return s.manager.comfyHostOfInstance(*inst)
}

// ---------- 任务 ID ----------

func (s *TaskService) NewTaskID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405-") + hex.EncodeToString(b)
}

const maxComfyGenerationSeed int64 = 1 << 50

func randomGenerationSeed() int64 {
	// ParamsJSON is decoded into map[string]any before workflow rendering, so JSON numbers
	// become float64. Keep random seeds below 1e9 to preserve the integer exactly and ensure
	// fmt.Sprint never emits scientific notation that ComfyUI's INT validator rejects.
	const seedRange = uint64(1_000_000_000)
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UnixNano() % int64(seedRange)
	}
	return int64(binary.BigEndian.Uint64(b[:]) % seedRange)
}

func templateScalarString(value any) string {
	switch number := value.(type) {
	case float64:
		return strconv.FormatFloat(number, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(number), 'f', -1, 32)
	default:
		return fmt.Sprint(value)
	}
}

func seedRequestsRandom(value any) bool {
	switch seed := value.(type) {
	case int:
		return seed < 0
	case int64:
		return seed < 0
	case float64:
		return seed < 0
	case json.Number:
		parsed, err := seed.Int64()
		return err == nil && parsed < 0
	default:
		return false
	}
}

func normalizeComfyGenerationSeed(value any) any {
	var seed int64
	switch typed := value.(type) {
	case int:
		seed = int64(typed)
	case int64:
		seed = typed
	case uint64:
		seed = int64(typed % uint64(maxComfyGenerationSeed+1))
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return value
		}
		seed = int64(typed)
	case json.Number:
		parsed, err := typed.Int64()
		if err != nil {
			return value
		}
		seed = parsed
	default:
		return value
	}
	if seed < 0 {
		return seed
	}
	if seed > maxComfyGenerationSeed {
		seed %= maxComfyGenerationSeed + 1
	}
	return seed
}

// ---------- 模板 ----------

type TemplateInput struct {
	Key      string   `json:"key"`
	Type     string   `json:"type"` // int/float/string/image/images/video/videos/audio/audios/prompt/select
	Label    string   `json:"label"`
	Required bool     `json:"required"`
	Default  any      `json:"default,omitempty"`
	Min      any      `json:"min,omitempty"`
	Max      any      `json:"max,omitempty"`
	Step     any      `json:"step,omitempty"`
	Options  []string `json:"options,omitempty"`
	MaxCount int      `json:"max_count,omitempty"`
	Help     string   `json:"help,omitempty"`
}

var fileInputTypes = map[string]bool{
	"image": true, "images": true,
	"video": true, "videos": true,
	"audio": true, "audios": true,
}

// normalizeTemplateFiles 根据模板输入定义校验素材，并将复数素材展开为工作流占位符使用的索引参数。
// 例如 ref_images 会同时保留原始数组，并展开为 ref_image_0、ref_image_1。
func normalizeTemplateFiles(tpl *models.Template, params map[string]any, files map[string][]FileMeta) error {
	var inputs []TemplateInput
	if err := json.Unmarshal([]byte(tpl.InputsJSON), &inputs); err != nil {
		return fmt.Errorf("模板输入定义解析失败: %w", err)
	}

	for _, input := range inputs {
		if !fileInputTypes[input.Type] {
			// 自动任务通常只传业务参数；模板声明的模型文件等默认值在服务端补齐，
			// 同时仍允许调用方显式覆盖，以便只换模型而不改工作流。
			if _, exists := params[input.Key]; !exists && input.Default != nil {
				params[input.Key] = input.Default
			}
			continue
		}
		items := files[input.Key]
		if input.Required && len(items) == 0 {
			return fmt.Errorf("缺少必填素材: %s", input.Label)
		}
		limit := input.MaxCount
		if limit == 0 && !strings.HasSuffix(input.Type, "s") {
			limit = 1
		}
		if limit > 0 && len(items) > limit {
			return fmt.Errorf("%s 最多允许 %d 个素材", input.Label, limit)
		}
		if len(items) == 0 {
			continue
		}

		refs := make([]map[string]any, 0, len(items))
		for i, file := range items {
			ref := map[string]any{"task_id": file.TaskID, "name": file.Name}
			refs = append(refs, ref)
			if strings.HasSuffix(input.Type, "s") {
				params[fmt.Sprintf("%s_%d", strings.TrimSuffix(input.Key, "s"), i)] = ref
			}
		}
		if strings.HasSuffix(input.Type, "s") {
			params[input.Key] = refs
		} else {
			params[input.Key] = refs[0]
		}
	}
	return nil
}

func (s *TaskService) validateUploadedFiles(tpl *models.Template, files map[string][]FileMeta) error {
	var inputs []TemplateInput
	if err := json.Unmarshal([]byte(tpl.InputsJSON), &inputs); err != nil {
		return fmt.Errorf("模板输入定义解析失败: %w", err)
	}
	expectedTypes := make(map[string]string)
	for _, input := range inputs {
		if fileInputTypes[input.Type] {
			expectedTypes[input.Key] = strings.TrimSuffix(input.Type, "s")
		}
	}
	for key, items := range files {
		expectedType, exists := expectedTypes[key]
		if !exists {
			return fmt.Errorf("模板不接受素材字段: %s", key)
		}
		for _, file := range items {
			taskID, err := safeFileSegment(file.TaskID, "素材 task_id")
			if err != nil {
				return err
			}
			name, err := safeFileSegment(file.Name, "素材文件名")
			if err != nil {
				return err
			}
			var upload models.UploadFile
			if err := s.db.Where("task_id = ? AND name = ?", taskID, name).Order("id DESC").First(&upload).Error; err != nil {
				// 兼容旧版本直接由 ffmpeg 写入 input、但未登记 UploadFile 的连续性帧。
				// 只恢复受控 continuity_ 前缀，普通任意路径仍严格拒绝。
				if expectedType != "image" || !strings.HasPrefix(name, "continuity_") || s.remote == nil {
					return fmt.Errorf("素材未登记或已失效: %s/%s", taskID, name)
				}
				path := filepath.Join(s.cfg.Comfy.ComfyDir, "input", taskID, name)
				info, statErr := s.remote.Stat(path)
				if statErr != nil {
					return fmt.Errorf("素材未登记或已失效: %s/%s", taskID, name)
				}
				upload = models.UploadFile{TaskID: taskID, Type: "image", Name: name, Path: filepath.ToSlash(filepath.Join(taskID, name)), Size: info.Size()}
				if createErr := s.db.Create(&upload).Error; createErr != nil {
					return fmt.Errorf("登记连续性帧失败: %w", createErr)
				}
			}
			expected := filepath.ToSlash(filepath.Join(taskID, name))
			if filepath.ToSlash(filepath.Clean(upload.Path)) != expected {
				return fmt.Errorf("素材路径记录无效: %s", expected)
			}
			if upload.Type != expectedType {
				return fmt.Errorf("素材类型不匹配: %s 需要 %s，实际为 %s", key, expectedType, upload.Type)
			}
		}
	}
	return nil
}

// ---------- 工作流渲染 ----------

var (
	placeholderRe = regexp.MustCompile(`\{\{([^}]+)\}\}`)
	fileKeyRe     = regexp.MustCompile(`^(img|vid|aud):(.+)$`)
)

// RenderWorkflow 用参数渲染模板工作流，返回可提交的 workflow map
func (s *TaskService) RenderWorkflow(tpl *models.Template, params map[string]any) (map[string]any, error) {
	var nodes map[string]any
	if err := json.Unmarshal([]byte(tpl.WorkflowJSON), &nodes); err != nil {
		return nil, fmt.Errorf("模板 JSON 解析失败: %w", err)
	}
	// 模板后来新增的参数（如 use_aspect_ratio）在旧任务快照里没有；只在占位符缺参数时用模板默认值兜底，
	// 不改变 seed、length 等已有参数的推导。
	defaults := map[string]any{}
	var declared []TemplateInput
	if err := json.Unmarshal([]byte(tpl.InputsJSON), &declared); err == nil {
		for _, input := range declared {
			if !fileInputTypes[input.Type] && input.Default != nil {
				defaults[input.Key] = input.Default
			}
		}
	}
	paramOrDefault := func(key string) (any, bool) {
		if v, ok := params[key]; ok {
			return v, true
		}
		v, ok := defaults[key]
		return v, ok
	}

	// 时长(秒) -> 帧数, 对齐 17k+5 网格 (与 ComfyUI align_frame_count 一致)
	if _, ok := params["length"]; !ok {
		duration := 5.0
		if d, ok := params["duration"].(float64); ok && d > 0 {
			duration = d
		}
		fps := 24.0
		if f, ok := params["fps"].(float64); ok && f > 0 {
			fps = f
		}
		length := int(math.Round(duration * fps))
		if length < 5 {
			length = 5
		}
		for length%17 != 5 {
			length++
		}
		params["length"] = length
	}
	if _, ok := params["seed"]; !ok {
		params["seed"] = 0
	}
	// 兼容旧任务快照中的 -1；新任务会在 CreateTask 时固化实际随机种子。
	if seedRequestsRandom(params["seed"]) {
		params["seed"] = randomGenerationSeed()
	}
	params["seed"] = normalizeComfyGenerationSeed(params["seed"])

	// 第一轮: 替换标量占位符。缺参数时收集首个错误，统一向外抛出，
	// 避免被后续 "模板为空" 判断掩盖真实原因。
	var missingErr error
	walkJSON(nodes, func(path string, key string, val any) any {
		str, ok := val.(string)
		if !ok {
			return val
		}
		// 整个值就是一个布尔参数占位符时保留 JSON 布尔类型：ComfyUI 校验 BOOLEAN 输入时按 bool(val) 转换，字符串 "false" 会被当成 true。
		if m := placeholderRe.FindStringSubmatch(str); m != nil && m[0] == str {
			if v, _ := paramOrDefault(m[1]); v != nil {
				if b, ok := v.(bool); ok {
					return b
				}
			}
		}
		replaced := placeholderRe.ReplaceAllStringFunc(str, func(m string) string {
			inner := m[2 : len(m)-2]
			if fileKeyRe.FindStringSubmatch(inner) != nil {
				return m // 文件占位符第二轮处理
			}
			if inner == "task_id" {
				return fmt.Sprint(params["_task_id"])
			}
			v, ok := paramOrDefault(inner)
			if !ok {
				if missingErr == nil {
					missingErr = fmt.Errorf("缺少参数 %s", inner)
				}
				return m
			}
			return templateScalarString(v)
		})
		return replaced
	})
	if missingErr != nil {
		return nil, missingErr
	}
	if len(nodes) == 0 {
		return nil, fmt.Errorf("模板为空")
	}

	// 第二轮: 处理文件占位符 {{img:xxx}} / {{vid:xxx}} / {{aud:xxx}}
	// 收集要删除的节点
	removeNodes := map[string]bool{}
	for nodeID, raw := range nodes {
		node, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		inputs, _ := node["inputs"].(map[string]any)
		for k, v := range inputs {
			str, ok := v.(string)
			if !ok {
				continue
			}
			keys := placeholderRe.FindAllString(str, -1)
			for _, m := range keys {
				inner := m[2 : len(m)-2]
				km := fileKeyRe.FindStringSubmatch(inner)
				if km == nil {
					continue
				}
				paramKey := km[2]
				fileName := s.fileNameOf(params, paramKey)
				if fileName == "" {
					// 文件未提供: 删除该节点
					removeNodes[nodeID] = true
					delete(inputs, k)
					continue
				}
				inputs[k] = strings.ReplaceAll(str, m, fileName)
			}
		}
	}
	// 删除不可用的节点引用输入
	s.pruneRefs(nodes, removeNodes)

	// 处理动态数量参数: images/videos/audios
	// 以 {{img:ref_image_0}} 形式内嵌在 ref_images map 中,由模板写死 max 数量,未提供的自动移除
	return nodes, nil
}

func (s *TaskService) fileNameOf(params map[string]any, key string) string {
	v, ok := params[key]
	if !ok || v == nil {
		return ""
	}
	var taskID, name string
	switch t := v.(type) {
	case string:
		name = t
	case map[string]any:
		taskID, _ = t["task_id"].(string)
		name, _ = t["name"].(string)
	case []any:
		if len(t) > 0 {
			if m, ok := t[0].(map[string]any); ok {
				taskID, _ = m["task_id"].(string)
				name, _ = m["name"].(string)
			}
		}
	}
	if name == "" {
		return ""
	}
	if taskID != "" {
		return taskID + "/" + name
	}
	return name
}

// pruneRefs 删除引用已被移除节点的输入项。
// 顶层输入指向被移除的节点时，这个节点自己也不再完整（ComfyUI 校验缺必填输入直接失败），
// 所以整条链路一起级联移除；自动增长槽（ref_images.ref_image_2 这类嵌套引用）只摘键不级联，
// 否则少传一张参考图就会把 ReferenceToVideo 整个删掉。
func (s *TaskService) pruneRefs(nodes map[string]any, removed map[string]bool) {
	for {
		cascaded := false
		for nodeID, raw := range nodes {
			if removed[nodeID] {
				continue
			}
			node, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			inputs, _ := node["inputs"].(map[string]any)
			for k, v := range inputs {
				switch t := v.(type) {
				case []any:
					if len(t) == 2 {
						if id, ok := t[0].(string); ok && removed[id] {
							delete(inputs, k)
							// 自动增长槽的扁平键（ref_images.ref_image_2）只摘键：少一张参考图不该
							// 把 ReferenceToVideo 整个删掉；带点号的键没有必然的必填语义。
							if !strings.Contains(k, ".") {
								removed[nodeID] = true
								cascaded = true
							}
						}
					}
				case map[string]any:
					for kk, vv := range t {
						if arr, ok := vv.([]any); ok && len(arr) == 2 {
							if id, ok := arr[0].(string); ok && removed[id] {
								delete(t, kk)
							}
						}
					}
				}
			}
		}
		if !cascaded {
			break
		}
	}
	for id := range removed {
		delete(nodes, id)
	}
}

// walkJSON 深度遍历 JSON 树，替换字符串占位符
func walkJSON(v any, fn func(path, key string, val any) any) {
	switch t := v.(type) {
	case map[string]any:
		for k, vv := range t {
			t[k] = fn(k, k, vv)
			walkJSON(t[k], fn)
		}
	case []any:
		for i := range t {
			t[i] = fn("", fmt.Sprint(i), t[i])
			walkJSON(t[i], fn)
		}
	}
}

// ---------- 调度 ----------

type instanceLoad struct {
	inst     models.Instance
	queueLen int
	vramFree int64
	up       bool
}

// pickInstance 只从平台与 ComfyUI 都确认空闲的实例中选择。
// 空闲显存仅用于多个空闲实例之间的排序，不能作为实例是否有任务的判断依据。
func (s *TaskService) pickInstance(forcePort *int, requiredClasses []string, preferredInstanceID *uint) (*models.Instance, error) {
	var insts []models.Instance
	s.db.Order("gpu_index").Find(&insts)
	if len(insts) == 0 {
		return nil, fmt.Errorf("没有可用实例")
	}
	// 数据库状态可能滞后于外部启动的 ComfyUI 进程。调度前并发探测全部
	// 已登记端口，并把实际可连接的实例恢复为 running，不能要求用户先打开实例页刷新。
	discovered := make([]instanceLoad, len(insts))
	var discoverWG sync.WaitGroup
	for i := range insts {
		discoverWG.Add(1)
		go func(idx int) {
			defer discoverWG.Done()
			discovered[idx] = s.probeInstanceLoad(insts[idx])
		}(i)
	}
	discoverWG.Wait()
	for i, load := range discovered {
		if load.up {
			insts[i].Status = "running"
			_ = s.db.Model(&models.Instance{}).Where("id = ?", insts[i].ID).Updates(map[string]any{
				"status": "running", "queue_len": load.queueLen, "vram_free": load.vramFree,
			}).Error
		}
	}
	if forcePort != nil {
		forced, err := s.manager.ByPort(*forcePort)
		if err != nil {
			return nil, err
		}
		for i := range insts {
			if insts[i].ID != forced.ID {
				continue
			}
			if insts[i].Status != "running" {
				return nil, fmt.Errorf("实例 %d 未运行", insts[i].ID)
			}
			if s.platformInstanceBusy(insts[i].ID) {
				return nil, errNoFreeGPU
			}
			load := s.probeInstanceLoad(insts[i])
			if !load.up {
				return nil, fmt.Errorf("实例 %d 无法连接", insts[i].ID)
			}
			if load.queueLen > 0 {
				return nil, errNoFreeGPU
			}
			if err := s.instanceSupportsClasses(insts[i], requiredClasses); err != nil {
				return nil, err
			}
			return &insts[i], nil
		}
		return nil, fmt.Errorf("实例不存在")
	}

	// 复用上面刚完成的并发探测结果。旧实现会立即对同一批实例再探测一次，
	// 使每次标准像等任务调度平白等待第二轮 HTTP 请求。
	var running []models.Instance
	loadByID := make(map[uint]instanceLoad, len(discovered))
	for _, load := range discovered {
		loadByID[load.inst.ID] = load
	}
	for i := range insts {
		if insts[i].Status == "running" {
			running = append(running, insts[i])
		}
	}
	if len(running) == 0 {
		return nil, fmt.Errorf("没有运行中的 ComfyUI 实例，请先启动实例")
	}

	// 平台占用以稳定 instance_id 判断；不同电脑使用相同端口不会互相阻塞。
	var busyInstanceIDs []uint
	s.db.Model(&models.Task{}).Where("status IN ? AND instance_id IS NOT NULL", []string{"running", "queued"}).Distinct("instance_id").Pluck("instance_id", &busyInstanceIDs)
	busy := make(map[uint]bool, len(busyInstanceIDs))
	for _, id := range busyInstanceIDs {
		busy[id] = true
	}
	free := make([]models.Instance, 0, len(running))
	for _, inst := range running {
		if !busy[inst.ID] {
			free = append(free, inst)
		}
	}
	if len(free) == 0 {
		return nil, errNoFreeGPU
	}
	running = free

	loads := make([]instanceLoad, 0, len(running))
	for _, inst := range running {
		if load, ok := loadByID[inst.ID]; ok {
			load.inst = inst
			loads = append(loads, load)
		}
	}

	// ComfyUI 队列是第二层占用判断，用于拦截绕过平台直接提交到进程的任务。
	// 只有平台无活动任务且 ComfyUI 队列为零的实例才进入显存排序。
	idle := make([]instanceLoad, 0, len(loads))
	anyUp := false
	for _, load := range loads {
		if !load.up {
			continue
		}
		anyUp = true
		if load.queueLen == 0 {
			idle = append(idle, load)
		}
	}
	if len(idle) == 0 {
		if anyUp {
			return nil, errNoFreeGPU
		}
		return nil, fmt.Errorf("没有可用的 ComfyUI 实例")
	}
	rankInstanceLoads(idle)
	if preferredInstanceID != nil {
		for _, load := range idle {
			if load.inst.ID == *preferredInstanceID && s.instanceSupportsClasses(load.inst, requiredClasses) == nil {
				return &load.inst, nil
			}
		}
	}
	if len(requiredClasses) == 0 {
		return &idle[0].inst, nil
	}
	missingByInstance := []string{}
	for _, load := range idle {
		if err := s.instanceSupportsClasses(load.inst, requiredClasses); err == nil {
			return &load.inst, nil
		} else {
			missingByInstance = append(missingByInstance, fmt.Sprintf("实例%d: %v", load.inst.ID, err))
		}
	}
	return nil, fmt.Errorf("没有安装所需节点的空闲 ComfyUI 实例: %s", strings.Join(missingByInstance, "; "))
}

func workflowClassTypes(workflow map[string]any) []string {
	seen := map[string]bool{}
	classes := []string{}
	for _, raw := range workflow {
		node, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		classType := strings.TrimSpace(fmt.Sprint(node["class_type"]))
		if classType != "" && !seen[classType] {
			seen[classType] = true
			classes = append(classes, classType)
		}
	}
	sort.Strings(classes)
	return classes
}

func (s *TaskService) IndexTTSClusterStatus() (bool, string) {
	if s == nil || s.db == nil || s.manager == nil {
		return false, "ComfyUI任务服务未配置"
	}
	var instances []models.Instance
	if err := s.db.Order("gpu_index").Find(&instances).Error; err != nil {
		return false, err.Error()
	}
	if len(instances) == 0 {
		return false, "没有已登记的ComfyUI实例"
	}
	type probeResult struct {
		instanceID uint
		err        error
	}
	required := []string{"IndexTTS25LocalModelLoader", "IndexTTS25LocalGenerate", "IndexTTS25LocalSaveReport", "LoadAudio", "SaveAudio"}
	results := make(chan probeResult, len(instances))
	for _, instance := range instances {
		go func(inst models.Instance) {
			results <- probeResult{instanceID: inst.ID, err: s.instanceSupportsClasses(inst, required)}
		}(instance)
	}
	errorsByInstance := make([]string, 0, len(instances))
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for range instances {
		select {
		case result := <-results:
			if result.err == nil {
				return true, ""
			}
			errorsByInstance = append(errorsByInstance, fmt.Sprintf("实例%d: %v", result.instanceID, result.err))
		case <-timer.C:
			return false, "IndexTTS集群健康检查超时"
		}
	}
	return false, strings.Join(errorsByInstance, "; ")
}

func (s *TaskService) instanceSupportsClasses(inst models.Instance, required []string) error {
	if len(required) == 0 {
		return nil
	}
	client := newComfyProbeClient(s.manager.comfyHostOfInstance(inst), inst.Port)
	missing := []string{}
	for _, classType := range required {
		supported, err := client.HasNodeClass(classType)
		if err != nil {
			return fmt.Errorf("读取节点%s能力失败: %w", classType, err)
		}
		if !supported {
			missing = append(missing, classType)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("缺少节点 %s", strings.Join(missing, ", "))
	}
	return nil
}

func (s *TaskService) platformInstanceBusy(instanceID uint) bool {
	var active int64
	s.db.Model(&models.Task{}).Where("status IN ? AND instance_id = ?", []string{"running", "queued"}, instanceID).Count(&active)
	return active > 0
}

func (s *TaskService) platformPortBusy(port int) bool {
	inst, err := s.manager.ByPort(port)
	return err == nil && s.platformInstanceBusy(inst.ID)
}

func (s *TaskService) probeInstanceLoad(inst models.Instance) instanceLoad {
	c := newComfyProbeClient(s.manager.comfyHostOfInstance(inst), inst.Port)
	result := instanceLoad{inst: inst}
	// ComfyUI 未就绪或瞬时网络故障时重试，避免把短暂探测失败当成空闲。
	// 耗时已达单次探测超时即停止重试：失联实例不能把每轮派发拖上数十秒。
	started := time.Now()
	for attempt := 0; attempt < 3; attempt++ {
		load, err := c.GetLoad()
		if err == nil {
			result.up = true
			result.queueLen = load.QueueRunning + load.QueuePending
			result.vramFree = load.VRAMFree
			break
		}
		if time.Since(started) >= instanceProbeTimeout {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	return result
}

// reserveInstance 完成并发限流、选卡与占用登记。
// 实例探测（HTTP）在调度锁外进行，失联实例只拖慢本次选卡，不阻塞其他任务派发；
// 锁内只做数据库复核与占用登记。探测期间所选实例若被其他任务抢先预占则重新选卡。
func (s *TaskService) reserveInstance(task *models.Task, video bool, forcePort *int, requiredClasses []string) (*models.Instance, error) {
	if video && s.runningVideoTaskCount() >= s.videoConcurrency() {
		return nil, errVideoConcurrencyLimit
	}
	var preferredInstanceID *uint
	if strings.TrimSpace(task.AffinityKey) != "" {
		var previous models.Task
		if s.db.Where("affinity_key = ? AND status = ? AND instance_id IS NOT NULL", task.AffinityKey, "success").Order("finished_at DESC, id DESC").First(&previous).Error == nil {
			preferredInstanceID = previous.InstanceID
		}
	}
	var instanceCount int64
	s.db.Model(&models.Instance{}).Count(&instanceCount)
	// 每次抢占失败都意味着又有一台实例被占用，重选次数不会超过实例数。
	for attempt := int64(0); attempt <= instanceCount; attempt++ {
		inst, err := s.pickInstance(forcePort, requiredClasses, preferredInstanceID)
		if err != nil {
			return nil, err
		}
		claimed, err := s.claimInstance(task, inst, video)
		if err != nil {
			return nil, err
		}
		if claimed {
			return inst, nil
		}
	}
	return nil, errNoFreeGPU
}

// claimInstance 在调度临界区内复核视频并发与平台占用后登记任务。
// queued 状态在真正提交 ComfyUI 前写入，使后续并发任务能立即避开已预占 GPU。
// 返回 false 表示实例已被其他任务占用，调用方应重新选卡。
func (s *TaskService) claimInstance(task *models.Task, inst *models.Instance, video bool) (bool, error) {
	s.scheduleMu.Lock()
	defer s.scheduleMu.Unlock()

	if video && s.runningVideoTaskCount() >= s.videoConcurrency() {
		return false, errVideoConcurrencyLimit
	}
	if s.platformInstanceBusy(inst.ID) {
		return false, nil
	}
	now := time.Now()
	claim := s.db.Model(&models.Task{}).
		Where("id = ? AND status = ?", task.ID, "pending").
		Updates(map[string]any{
			"instance_id": inst.ID, "gpu_index": inst.GPUIndex, "port": inst.Port,
			"status": "queued", "started_at": now,
		})
	if claim.Error != nil {
		return false, claim.Error
	}
	if claim.RowsAffected == 0 {
		return false, fmt.Errorf("任务状态已变化，无法分配 GPU")
	}

	task.InstanceID = &inst.ID
	task.GPUIndex = &inst.GPUIndex
	task.Port = &inst.Port
	task.Status = "queued"
	task.StartedAt = &now
	return true, nil
}

func rankInstanceLoads(loads []instanceLoad) {
	sort.SliceStable(loads, func(a, b int) bool {
		if !loads[a].up {
			return false
		}
		if !loads[b].up {
			return true
		}
		if loads[a].queueLen != loads[b].queueLen {
			return loads[a].queueLen < loads[b].queueLen
		}
		return loads[a].vramFree > loads[b].vramFree
	})
}

// ---------- 任务创建与执行 ----------

type CreateTaskReq struct {
	TemplateID        uint                  `json:"template_id"`
	Prompt            string                `json:"prompt"`
	Params            map[string]any        `json:"params"`
	Files             map[string][]FileMeta `json:"files"` // param_key -> 文件列表
	ForcePort         *int                  `json:"force_port,omitempty"`
	Seed              *int64                `json:"seed,omitempty"`
	ParentCandidateID *uint                 `json:"-"`
	AffinityKey       string                `json:"affinity_key,omitempty"`
	CombatLoras       []CombatLora          `json:"-"`
}

type FileMeta struct {
	TaskID string `json:"task_id"`
	Name   string `json:"name"`
}

func (s *TaskService) validateH3TaskDuration(templateCode string, params map[string]any) error {
	// This guard applies only to final H3 video workflows. Storyboard candidate and
	// look-reference workflows also use the minimax_h3_ prefix, but their short
	// duration controls describe frame batches rather than a 3–N second video.
	if !isH3VideoPromptTemplate(strings.TrimSpace(templateCode)) {
		return nil
	}
	raw, ok := params["duration"]
	if !ok {
		return nil
	}
	var duration float64
	switch value := raw.(type) {
	case float64:
		duration = value
	case float32:
		duration = float64(value)
	case int:
		duration = float64(value)
	case json.Number:
		duration, _ = value.Float64()
	case string:
		duration, _ = strconv.ParseFloat(strings.TrimSpace(value), 64)
	}
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 {
		return fmt.Errorf("MiniMax H3任务时长必须是有效正数")
	}
	return nil
}

func (s *TaskService) CreateTask(req CreateTaskReq) (*models.Task, error) {
	var tpl models.Template
	if err := s.db.First(&tpl, req.TemplateID).Error; err != nil {
		return nil, fmt.Errorf("模板不存在")
	}
	if !tpl.Enabled {
		return nil, fmt.Errorf("模板已禁用")
	}

	taskID := s.NewTaskID()
	params := req.Params
	if params == nil {
		params = map[string]any{}
	}
	if err := s.validateH3TaskDuration(tpl.Code, params); err != nil {
		return nil, err
	}
	if err := normalizeTemplateFiles(&tpl, params, req.Files); err != nil {
		return nil, err
	}
	if err := s.validateUploadedFiles(&tpl, req.Files); err != nil {
		return nil, err
	}
	params["_task_id"] = taskID
	// prompt 始终写入参数；图生视频与首尾帧模板允许空提示词。
	params["prompt"] = req.Prompt
	if req.Seed != nil {
		params["seed"] = *req.Seed
	}
	// ComfyUI API 不会像前端 seed 控件那样自动处理 -1。创建任务时将其解析为
	// 一个真实随机种子并写入快照，确保每次 Krea2 标准照重生成使用不同噪声且可追溯。
	if seedRequestsRandom(params["seed"]) {
		params["seed"] = randomGenerationSeed()
	}
	params["seed"] = normalizeComfyGenerationSeed(params["seed"])

	var workflowJSON []byte
	// Only combat tasks need an immutable derived graph. Every other template keeps the
	// legacy create/execute rendering path unchanged.
	if tpl.Code == combatTemplateCode {
		workflow, err := s.RenderWorkflow(&tpl, params)
		if err != nil {
			return nil, fmt.Errorf("工作流渲染失败: %w", err)
		}
		actualLoras := req.CombatLoras
		if actualLoras == nil {
			actualLoras, err = powerLorasFromWorkflow(workflow)
			if err != nil {
				return nil, err
			}
		} else if err := validateCombatConfig(CombatLoraConfig{Mode: "custom", Loras: actualLoras}, false); err != nil {
			return nil, err
		}
		params["combat_loras"] = snapshotCombatLoras(actualLoras)
		// Always normalize the owned runtime graph. This also converts known legacy
		// four-node runtime templates without persisting changes outside the task.
		convertLegacyCombatWorkflow(workflow)
		if err := deriveCombatWorkflow(workflow, actualLoras); err != nil {
			return nil, err
		}
		workflowJSON, _ = json.Marshal(workflow)
	}
	paramsJSON, _ := json.Marshal(params)
	inputsJSON, _ := json.Marshal(req.Files)
	task := models.Task{
		TaskID:            taskID,
		TemplateID:        tpl.ID,
		TemplateName:      tpl.Name,
		Prompt:            req.Prompt,
		ParamsJSON:        string(paramsJSON),
		InputsJSON:        string(inputsJSON),
		WorkflowJSON:      string(workflowJSON),
		ParentCandidateID: req.ParentCandidateID,
		AffinityKey:       strings.TrimSpace(req.AffinityKey),
		Status:            "pending",
	}
	if err := s.db.Create(&task).Error; err != nil {
		return nil, err
	}
	s.push(&task)
	return &task, nil
}

// CloneTaskSnapshot retries or branches from the exact persisted task inputs rather than
// rebuilding them from a mutable Scene. The output task ID is the only changed parameter.
func (s *TaskService) CloneTaskSnapshot(sourceTaskID string, parentCandidateID *uint) (*models.Task, error) {
	var source models.Task
	if err := s.db.Where("task_id = ?", sourceTaskID).First(&source).Error; err != nil {
		return nil, err
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(source.ParamsJSON), &params); err != nil {
		return nil, fmt.Errorf("任务参数快照损坏: %w", err)
	}
	var template models.Template
	if err := s.db.First(&template, source.TemplateID).Error; err != nil {
		return nil, err
	}
	if err := s.validateH3TaskDuration(template.Code, params); err != nil {
		return nil, fmt.Errorf("任务快照不再满足当前执行策略: %w", err)
	}
	newID := s.NewTaskID()
	params["_task_id"] = newID
	params["prompt"] = source.Prompt
	paramsJSON, _ := json.Marshal(params)
	clone := models.Task{
		TaskID: newID, TemplateID: source.TemplateID, TemplateName: source.TemplateName,
		Prompt: source.Prompt, ParamsJSON: string(paramsJSON), InputsJSON: source.InputsJSON,
		WorkflowJSON:      cloneCombatWorkflowSnapshot(source.WorkflowJSON, source.TaskID, newID),
		ParentCandidateID: parentCandidateID, AffinityKey: source.AffinityKey, Status: "pending",
	}
	if err := s.db.Create(&clone).Error; err != nil {
		return nil, err
	}
	s.push(&clone)
	return &clone, nil
}

func (s *TaskService) syncInputFilesToInstance(client *ComfyClient, params map[string]any) error {
	seen := map[string]bool{}
	var syncValue func(any) error
	syncValue = func(value any) error {
		switch v := value.(type) {
		case map[string]any:
			taskID, _ := v["task_id"].(string)
			name, _ := v["name"].(string)
			if taskID != "" && name != "" {
				var err error
				if taskID, err = safeFileSegment(taskID, "?? task_id"); err != nil {
					return err
				}
				if name, err = safeFileSegment(name, "?????"); err != nil {
					return err
				}
				rel := filepath.ToSlash(filepath.Join(taskID, name))
				if seen[rel] {
					return nil
				}
				seen[rel] = true
				// Durable media lives outside ComfyUI input. It is copied to the selected
				// instance for this submission only, so clearing input cannot lose assets.
				sourcePath := filepath.Join(s.cfg.AssetsRoot(), filepath.FromSlash(rel))
				if projectID, convErr := strconv.ParseUint(taskID, 10, 64); convErr == nil && projectID > 0 {
					sourcePath, err = s.ensureProjectInputFile(uint(projectID), name)
					if err != nil {
						return fmt.Errorf("%s: %w", rel, err)
					}
				} else if legacy := filepath.Join(s.cfg.Comfy.ComfyDir, "input", filepath.FromSlash(rel)); !s.remote.Exists(sourcePath) && s.remote.Exists(legacy) {
					sourcePath = legacy
				}
				file, openErr := s.remote.Open(sourcePath)
				if openErr != nil {
					return fmt.Errorf("?? %s ??: %w", rel, openErr)
				}
				data, readErr := io.ReadAll(file)
				file.Close()
				if readErr != nil {
					return fmt.Errorf("?? %s ??: %w", rel, readErr)
				}
				if err := client.UploadInput(name, taskID, data); err != nil {
					return fmt.Errorf("?? %s ??: %w", rel, err)
				}
			}
			for _, child := range v {
				if err := syncValue(child); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range v {
				if err := syncValue(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return syncValue(params)
}

// Execute 调度并提交任务 (异步执行)
func (s *TaskService) Execute(taskID string) error {
	// 短临界区：校验状态并登记执行中，随后的实例探测/工作流渲染/提交均在锁外，
	// 避免某个实例探测或提交超时阻塞后续所有任务的调度。
	s.mu.Lock()
	var task models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&task).Error; err != nil {
		s.mu.Unlock()
		return err
	}
	if task.SubmitAttemptedAt != nil || task.ComfyPromptID != "" {
		s.mu.Unlock()
		return fmt.Errorf("任务已有提交记录，必须先核查上游结果，不能再次提交")
	}
	if task.Status != "pending" {
		s.mu.Unlock()
		return fmt.Errorf("任务状态不允许执行: %s", task.Status)
	}
	if s.executing[taskID] {
		s.mu.Unlock()
		return fmt.Errorf("任务已在执行中")
	}
	s.executing[taskID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.executing, taskID)
		s.mu.Unlock()
	}()

	var tpl models.Template
	if err := s.db.First(&tpl, task.TemplateID).Error; err != nil {
		return err
	}

	var params map[string]any
	_ = json.Unmarshal([]byte(task.ParamsJSON), &params)
	if err := s.validateH3TaskDuration(tpl.Code, params); err != nil {
		s.failTask(&task, err.Error())
		return err
	}
	if err := s.validateStudioLocationSnapshot(&task, &tpl); err != nil {
		s.failTask(&task, err.Error())
		return err
	}

	// 模拟模式：不连接 ComfyUI，按模板参考耗时模拟进度推进直至成功
	if s.cfg.Simulate {
		go s.simulateExecute(&task, &tpl)
		return nil
	}

	// 全局视频生成并发限制：读平台设置 video_concurrency（默认 4），
	// 对视频模板任务（i2v/t2v/ref2v/first_last）统一生效（含任务页手动创建的任务）。
	// 超限时任务保持 pending 排队，由 queueRetryWhenFree 等待后再提交。
	if isVideoTemplateCode(tpl.Code) && s.runningVideoTaskCount() >= s.videoConcurrency() {
		s.queueRetryWhenFree(taskID)
		return errVideoConcurrencyLimit
	}

	// Only combat tasks execute their immutable derived graph. All other templates retain
	// the legacy render-at-execute behavior.
	var workflow map[string]any
	var err error
	if tpl.Code == combatTemplateCode && strings.TrimSpace(task.WorkflowJSON) != "" {
		err = json.Unmarshal([]byte(task.WorkflowJSON), &workflow)
	} else {
		workflow, err = s.RenderWorkflow(&tpl, params)
	}
	if err != nil {
		s.failTask(&task, "工作流渲染失败: "+err.Error())
		return err
	}

	// 原子完成选卡与 GPU 预占；并发批量任务会依次拿到不同的空闲 GPU。
	forcePort := s.forcePortOf(params)
	inst, err := s.reserveInstance(&task, isVideoTemplateCode(tpl.Code), forcePort, workflowClassTypes(workflow))
	if err != nil {
		if errors.Is(err, errNoFreeGPU) || errors.Is(err, errVideoConcurrencyLimit) {
			s.queueRetryWhenFree(taskID)
			return err
		}
		s.failTask(&task, err.Error())
		return err
	}
	s.push(&task)

	// 提交前二次校验：任务可能已被用户取消/清空
	s.mu.Lock()
	var cur models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&cur).Error; err == nil && cur.Status != "queued" {
		s.mu.Unlock()
		return fmt.Errorf("任务状态已变化: %s", cur.Status)
	}
	s.mu.Unlock()

	clientID := "console-" + taskID
	c := NewComfyClient(s.manager.comfyHostOfInstance(*inst), inst.Port)
	if err := s.syncInputFilesToInstance(c, params); err != nil {
		s.failTask(&task, "同步输入素材失败: "+err.Error())
		return err
	}
	// Persist intent BEFORE the network call. A crash or lost response must not
	// turn into a second upstream submission on restart.
	attempted := time.Now()
	claim := s.db.Model(&models.Task{}).Where("id = ? AND status = ? AND submit_attempted_at IS NULL AND COALESCE(comfy_prompt_id, '') = ''", task.ID, "queued").Updates(map[string]any{"submit_attempted_at": attempted, "provider_outcome": "submitting", "recovery_note": "正在提交；响应未确认前不得重复提交"})
	if claim.Error != nil {
		return claim.Error
	}
	if claim.RowsAffected != 1 {
		return fmt.Errorf("任务状态已变化或已尝试提交")
	}
	task.SubmitAttemptedAt = &attempted
	promptID, err := c.SubmitPrompt(workflow, clientID)
	if err != nil {
		var rejected *PromptRejectedError
		if errors.As(err, &rejected) {
			s.failTask(&task, "提交被拒绝: "+err.Error())
		} else {
			s.recoveryState(&task, "unknown", "提交结果未知，上游可能已接收；不会自动重提交。请核查实例队列/历史或输出文件。原因："+err.Error())
		}
		// Submission uncertainty is an active durable task, not a creation failure.
		// Return nil so callers retain the original task binding.
		return nil
	}

	now := time.Now()
	stored := s.db.Model(&task).Where("status IN ?", []string{"queued", "running"}).Updates(map[string]any{
		"comfy_prompt_id": promptID, "started_at": now,
		"provider_outcome": gorm.Expr("CASE WHEN provider_outcome = 'cancel_requested' THEN provider_outcome ELSE 'accepted' END"),
		"recovery_note":    gorm.Expr("CASE WHEN provider_outcome = 'cancel_requested' THEN recovery_note ELSE '' END"),
	})
	task.ComfyPromptID = promptID
	if stored.Error != nil || stored.RowsAffected != 1 {
		s.recoveryState(&task, "unknown", "上游已接收，但任务ID持久化未确认；保留提交记录，不会重提交，请核查原实例。")
		return nil
	}
	if err := s.db.First(&task, task.ID).Error; err != nil {
		return nil
	}
	s.push(&task)

	s.listenWS(&task, c)
	return nil
}

// queueRetryWhenFree GPU 全忙时启动后台重试循环：首次 1 秒后重试，随后每 2 秒探测。
// 避免短任务刚释放 GPU 后，新提交的标准像仍无反馈地等待最多 10 秒。任务取消/状态变化或失败时退出循环。
// 通过 retrying 标记保证每个任务只有一个重试循环，避免重试风暴。
func (s *TaskService) queueRetryWhenFree(taskID string) {
	s.retryMu.Lock()
	if s.retrying[taskID] {
		s.retryMu.Unlock()
		return
	}
	s.retrying[taskID] = true
	s.retryMu.Unlock()

	go func() {
		defer func() {
			s.retryMu.Lock()
			delete(s.retrying, taskID)
			s.retryMu.Unlock()
		}()
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		for {
			<-timer.C
			var cur models.Task
			if err := s.db.Where("task_id = ?", taskID).First(&cur).Error; err != nil {
				return
			}
			if cur.Status != "pending" {
				// 已取消/被重新执行/已结束，退出重试
				return
			}
			err := s.Execute(taskID)
			if err == nil {
				return
			}
			if !errors.Is(err, errNoFreeGPU) && !errors.Is(err, errVideoConcurrencyLimit) {
				// 其他错误已由 Execute failTask，退出
				return
			}
			timer.Reset(2 * time.Second)
		}
	}()
}

// simulateExecute 模拟任务执行：queued→running→按节点推进进度→success。
// 耗时参考真实成功任务（按模板典型耗时），用于无 GPU 环境验证前端全流程与进度展示。
func (s *TaskService) simulateExecute(task *models.Task, tpl *models.Template) {
	gpu := 0
	port := s.cfg.Comfy.BasePort + gpu
	started := time.Now()
	s.db.Model(task).Updates(map[string]any{
		"gpu_index": gpu, "port": port, "status": "queued", "started_at": started,
	})
	task.GPUIndex = &gpu
	task.Port = &port
	task.Status = "queued"
	task.StartedAt = &started
	s.push(task)

	time.Sleep(800 * time.Millisecond)
	task.Status = "running"
	task.CurrentNode = "UNETLoader"
	s.db.Model(task).Updates(map[string]any{"status": "running", "current_node": "UNETLoader"})
	s.push(task)

	// 按节点分配进度比例，KSampler 扩散采样占大头（符合真实任务耗时分布）
	stages := []struct {
		node  string
		share float64
	}{
		{"UNETLoader", 0.05},
		{"CLIPLoader", 0.08},
		{"KSampler", 0.70},
		{"VAEDecode", 0.10},
		{"VAEDecodeAudio", 0.04},
		{"CreateVideo", 0.03},
	}
	total := simulateDuration(tpl.Code)
	tick := 500 * time.Millisecond
	progress := 0.0
	for _, st := range stages {
		task.CurrentNode = st.node
		stageSteps := int(total.Seconds() * st.share / tick.Seconds())
		if stageSteps < 1 {
			stageSteps = 1
		}
		for i := 0; i < stageSteps; i++ {
			time.Sleep(tick)
			progress += st.share / float64(stageSteps) * 100
			if progress > 99 {
				progress = 99
			}
			task.Progress = progress
			s.db.Model(task).Updates(map[string]any{"progress": progress, "current_node": st.node})
			s.push(task)
		}
	}

	resultFiles := "[]"
	if strings.Contains(tpl.Code, "2v") {
		subfolder := "simulated"
		filename := task.TaskID + ".mp4"
		outAbs := filepath.Join(s.cfg.Comfy.ComfyDir, "output_workers", "gpu0", subfolder, filename)
		cmd := fmt.Sprintf(`%s; mkdir -p %s; "$FF" -y -f lavfi -i color=c=0x1c1c1e:s=1280x704:d=1 -f lavfi -i anullsrc=r=48000:cl=stereo -shortest -c:v libx264 -pix_fmt yuv420p -c:a aac -movflags +faststart %s`,
			ffmpegResolveCmd, shellQuote(filepath.Dir(outAbs)), shellQuote(outAbs))
		if _, err := s.remote.RunTimeout(cmd, 2*time.Minute); err != nil {
			s.failTask(task, "模拟视频生成失败: "+err.Error())
			return
		}
		filesJSON, _ := json.Marshal([]map[string]string{{"type": "videos", "filename": filename, "subfolder": subfolder}})
		resultFiles = string(filesJSON)
	}
	finished := time.Now()
	s.db.Model(task).Updates(map[string]any{
		"status": "success", "progress": 100, "current_node": "", "finished_at": finished,
		"result_files": resultFiles,
	})
	task.Status = "success"
	task.Progress = 100
	task.CurrentNode = ""
	task.FinishedAt = &finished
	task.ResultFiles = resultFiles
	s.push(task)
	log.Printf("[simulate] task %s (%s) 完成，耗时 %v", task.TaskID, tpl.Code, time.Since(started))
}

// simulateDuration 按模板返回模拟总耗时（参考真实成功任务的典型耗时）
func simulateDuration(code string) time.Duration {
	switch {
	case strings.Contains(code, "t2v"):
		return 90 * time.Second
	case strings.Contains(code, "ref2v"):
		return 120 * time.Second
	default: // i2v / first_last
		return 60 * time.Second
	}
}

// forcePortOf 从参数中提取强制端口 (params["_force_port"])
func (s *TaskService) forcePortOf(params map[string]any) *int {
	if v, ok := params["_force_port"]; ok {
		switch t := v.(type) {
		case float64:
			p := int(t)
			return &p
		case int:
			return &t
		}
	}
	return nil
}

// isVideoTemplateCode 判断模板是否为视频生成模板（i2v/t2v/ref2v/first_last/solarrenderer）
func isVideoTemplateCode(code string) bool {
	c := strings.ToLower(code)
	return strings.Contains(c, "i2v") || strings.Contains(c, "t2v") ||
		strings.Contains(c, "ref2v") || strings.Contains(c, "first_last") ||
		strings.Contains(c, "solarrenderer")
}

// runningVideoTaskCount 当前执行中/排队中的视频任务数（全局，跨项目与手动任务）
func (s *TaskService) runningVideoTaskCount() int {
	var tpls []models.Template
	if err := s.db.Find(&tpls).Error; err != nil {
		return 0
	}
	var ids []uint
	for _, t := range tpls {
		if isVideoTemplateCode(t.Code) {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return 0
	}
	var count int64
	s.db.Model(&models.Task{}).Where("status IN ? AND template_id IN ?",
		[]string{"running", "queued"}, ids).Count(&count)
	return int(count)
}

// videoConcurrency 视频生成并发上限（平台设置 video_concurrency，默认 4）
func (s *TaskService) videoConcurrency() int {
	var st models.Setting
	if err := s.db.Where("key = ?", "video_concurrency").First(&st).Error; err != nil || st.Value == "" {
		return 4
	}
	v, err := strconv.Atoi(st.Value)
	if err != nil || v <= 0 {
		return 4
	}
	return v
}

// listenWS 连接 ComfyUI WS 跟踪任务
func (s *TaskService) listenWS(task *models.Task, c *ComfyClient) {
	stop := make(chan struct{})
	s.wsMu.Lock()
	s.wsActive[task.TaskID] = stop
	s.wsMu.Unlock()

	inst, err := s.instanceForTask(task)
	if err != nil {
		return
	}
	ws := NewComfyWSClient(s.manager.comfyHostOfInstance(*inst), inst.Port, "console-"+task.TaskID, func(t string, d map[string]any) {
		s.handleWSEvent(task.TaskID, t, d)
	})
	ws.Start()

	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		defer ws.Close()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				// 超时保护: 若任务卡住且无进度, 检查 queue
				s.reconcile(task.TaskID)
			}
		}
	}()
}

// handleWSEvent 处理 ComfyUI WS 事件 (ComfyUI 0.30+ 事件格式)
func (s *TaskService) handleWSEvent(taskID string, type_ string, data map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var task models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return
	}
	if task.Status == "success" || task.Status == "failed" || task.Status == "cancelled" {
		return
	}
	// Never adopt an arbitrary broadcast identity, or another task's event.
	eventID, _ := data["prompt_id"].(string)
	if task.ComfyPromptID == "" || (eventID != "" && eventID != task.ComfyPromptID) {
		return
	}
	if eventID == "" {
		return
	}

	switch type_ {
	case "execution_start":
		if task.Status != "running" {
			task.Status = "running"
			s.db.Model(&task).Update("status", "running")
		}
		s.push(&task)
	case "executing":
		node, hasNode := data["node"]
		promptID, _ := data["prompt_id"].(string)
		// 部分 ComfyUI 版本不会发送 execution_success，而以 executing(node=null)
		// 表示当前 prompt 已完成。只处理属于本任务的完成事件。
		if (!hasNode || node == nil) && promptID == task.ComfyPromptID {
			s.recoveryState(&task, "awaiting_result", "上游报告完成，等待取回结果")
			// history 写入可能略晚于 WS 完成事件；异步协调，避免把短暂缺失误判为失败。
			go func(id string) {
				time.Sleep(500 * time.Millisecond)
				s.reconcile(id)
			}(task.TaskID)
			return
		}
		nodeID, _ := node.(string)
		if nodeID != "" {
			task.CurrentNode = nodeID
			if task.Status != "running" {
				task.Status = "running"
			}
			s.db.Model(&task).Updates(map[string]any{
				"status": task.Status, "current_node": nodeID,
			})
		}
		s.push(&task)
	case "progress_state":
		// 按模板节点权重加权汇总所有节点进度，避免"小节点完成即跳到 99%"。
		// 节点权重: 加载类低、KSampler 扩散采样最高、解码/合成次之。
		nodes, _ := data["nodes"].(map[string]any)
		weights := s.nodeWeights(&task)
		if len(weights) == 0 {
			break
		}
		// nodes 只包含非 pending 节点：已完成节点 value==max 贡献满权重，
		// 未开始节点不在其中贡献 0，加权后整体进度平滑推进。
		var weighted, total float64
		for id, w := range weights {
			total += w
			raw, ok := nodes[id]
			if !ok {
				continue
			}
			n, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			value, _ := n["value"].(float64)
			max, _ := n["max"].(float64)
			if max > 0 {
				if value >= max {
					weighted += w
				} else {
					weighted += w * value / max
				}
			}
		}
		if total > 0 {
			pct := weighted / total * 100
			// 生成中封顶 99%，成功完成后才显示 100%
			if pct >= 100 {
				pct = 99
			}
			// 进度只增不减，避免节点间权重重算导致回退
			if pct > task.Progress {
				task.Progress = pct
				if task.Status != "running" {
					task.Status = "running"
				}
				s.db.Model(&task).Updates(map[string]any{
					"progress": pct, "status": task.Status,
				})
				s.push(&task)
			}
		}
	case "execution_success":
		s.recoveryState(&task, "awaiting_result", "上游报告完成，等待取回结果")
		s.finishTask(&task)
	case "execution_error":
		msg := s.errorMessage(data)
		s.failTask(&task, "执行错误: "+msg)
	case "execution_interrupted":
		now := time.Now()
		s.db.Model(&task).Updates(map[string]any{"status": "cancelled", "error": "执行被中断", "finished_at": now, "provider_outcome": "", "recovery_note": ""})
		task.ProviderOutcome, task.RecoveryNote, task.FinishedAt = "", "", &now
		task.Status = "cancelled"
		task.Error = "执行被中断"
		s.push(&task)
		s.stopListener(task.TaskID)
	}
}

func (s *TaskService) errorMessage(data map[string]any) string {
	if msg, ok := data["message"].(string); ok {
		return msg
	}
	b, _ := json.Marshal(data)
	return string(b)
}

// nodeWeightOf 按节点类型分配进度权重（与 simulate 模式的耗时分布一致）
func nodeWeightOf(classType string) float64 {
	switch classType {
	case "UNETLoader", "UNETLoaderGGUF":
		return 0.05
	case "CLIPLoader", "CLIPLoaderSD3", "CLIPLoaderHybrid":
		return 0.08
	case "VAELoader", "VAELoaderSD3":
		return 0.04
	case "LoadImage", "LoadVideo", "LoadAudio", "LoadImagesFromDir":
		return 0.03
	case "MiniMaxH3ImageToVideo", "MiniMaxH3ReferenceToVideo", "MiniMaxH3TextEncode":
		return 0.06
	case "KSampler", "KSamplerAdvanced", "KSamplerCustom":
		return 0.70
	case "VAEDecode", "VAEDecodeAudio":
		return 0.10
	case "CreateVideo", "CreateAudio", "SaveVideo", "SaveAudio", "SaveImage":
		return 0.04
	default:
		// 未知节点（含辅助节点）给一个小的非零权重
		return 0.02
	}
}

// nodeWeights 解析任务模板 workflow 的 node_id -> class_type 权重映射，结果缓存。
// 访问 nodeClasses 时持有 wsMu（调用方 handleWSEvent 持 mu 但不持 wsMu，不会嵌套死锁）。
func (s *TaskService) nodeWeights(task *models.Task) map[string]float64 {
	s.wsMu.Lock()
	cached, ok := s.nodeClasses[task.TaskID]
	s.wsMu.Unlock()
	if ok {
		return cached
	}
	var tpl models.Template
	if err := s.db.First(&tpl, task.TemplateID).Error; err != nil {
		return nil
	}
	var nodes map[string]map[string]any
	if err := json.Unmarshal([]byte(tpl.WorkflowJSON), &nodes); err != nil {
		return nil
	}
	out := map[string]float64{}
	for id, node := range nodes {
		ct, _ := node["class_type"].(string)
		if ct == "" {
			continue
		}
		out[id] = nodeWeightOf(ct)
	}
	if len(out) == 0 {
		return nil
	}
	s.wsMu.Lock()
	s.nodeClasses[task.TaskID] = out
	s.wsMu.Unlock()
	return out
}

// finishTask 查询 history 提取结果
func (s *TaskService) finishTask(task *models.Task) {
	// A completed ComfyUI execution must not be reported failed merely because history is
	// delayed, unavailable, or the submit response omitted prompt_id. Prefer the actual file.
	if task.Port == nil || strings.TrimSpace(task.ComfyPromptID) == "" {
		if !s.tryRecoverTaskOutput(task) {
			log.Printf("[task] %s completed but prompt_id/history unavailable; waiting for output recovery", task.TaskID)
		}
		return
	}
	c, clientErr := s.clientForTask(task)
	if clientErr != nil {
		log.Printf("[task] %s endpoint unavailable: %v", task.TaskID, clientErr)
		return
	}
	hist, err := c.GetHistory(task.ComfyPromptID)
	if err != nil {
		if !s.tryRecoverTaskOutput(task) {
			log.Printf("[task] %s history unavailable (%v); waiting for output recovery", task.TaskID, err)
		}
		return
	}
	item, ok := hist[task.ComfyPromptID].(map[string]any)
	if !ok {
		// 兼容代理将 /history/{id} 的内部对象直接作为响应根节点返回。
		if _, hasOutputs := hist["outputs"]; hasOutputs {
			item, ok = hist, true
		}
	}
	if !ok {
		return // history 可能仍在落盘，交由下一次轮询或输出目录恢复
	}
	status, _ := item["status"].(map[string]any)
	statusStr, _ := status["status_str"].(string)
	if statusStr == "error" {
		detail := historyErrorMessage(item)
		if task.ProviderOutcome == "cancel_requested" {
			s.confirmCancelled(task, "已确认停止：上游已结束该任务")
			return
		}
		msg := "ComfyUI 执行出错"
		if detail != "" {
			msg += ": " + detail
		}
		s.failTask(task, msg)
		return
	}

	outputs, _ := item["outputs"].(map[string]any)
	var files []map[string]string
	for _, raw := range outputs {
		o, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		for _, ftype := range []string{"videos", "gifs", "images", "audio", "audios", "files", "3d"} {
			list, ok := o[ftype].([]any)
			if !ok {
				continue
			}
			for _, fr := range list {
				f, ok := fr.(map[string]any)
				if !ok {
					continue
				}
				files = append(files, map[string]string{
					"type":      ftype,
					"filename":  fmt.Sprint(f["filename"]),
					"subfolder": fmt.Sprint(f["subfolder"]),
					// source_type 保留 ComfyUI 的原始归属（input/output）：LoadVideo 这类回显输入的
					// 节点也会出现在 outputs 里，只看桶名 type 分不清「产物」和「输入」。
					"source_type": fmt.Sprint(f["type"]),
				})
			}
		}
	}
	if len(files) == 0 {
		// history 元数据可能先于 outputs 落盘；保持任务可恢复，不能误报成功并停止监听。
		return
	}
	filesJSON, _ := json.Marshal(files)
	now := time.Now()
	s.db.Model(task).Updates(map[string]any{
		"status": "success", "progress": 100, "result_files": string(filesJSON),
		"finished_at": now, "error": "", "provider_outcome": "", "recovery_note": "",
	})
	task.Status = "success"
	task.ProviderOutcome, task.RecoveryNote = "", ""
	task.Progress = 100
	task.ResultFiles = string(filesJSON)
	s.push(task)
	s.stopListener(task.TaskID)
}

func (s *TaskService) failTask(task *models.Task, errMsg string) {
	now := time.Now()
	s.db.Model(task).Updates(map[string]any{
		"status": "failed", "error": errMsg, "finished_at": now, "provider_outcome": "", "recovery_note": "",
	})
	task.Status = "failed"
	task.ProviderOutcome, task.RecoveryNote = "", ""
	task.Error = errMsg
	s.push(task)
	s.stopListener(task.TaskID)
}

// reconcile 定期检查队列中任务是否真实运行
func (s *TaskService) reconcile(taskID string) {
	var task models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return
	}
	if task.Status != "running" && task.Status != "queued" && task.Status != "pending" {
		return
	}
	if task.Port == nil || task.ComfyPromptID == "" {
		if task.SubmitAttemptedAt != nil || task.Status != "pending" {
			if task.ProviderOutcome == "cancel_requested" {
				s.recoveryState(&task, "cancel_requested", "停止请求待确认：缺少上游任务ID，无法自动查询或确认停止；请人工核查原实例，不会重提交")
			} else {
				s.recoveryState(&task, "unknown", "缺少上游任务ID，无法自动查询；请人工核查原实例，不会自动重提交")
			}
		}
		return
	}
	c, clientErr := s.clientForTask(&task)
	if clientErr != nil {
		s.recoveryState(&task, "unknown", "实例暂不可达，执行结果待确认")
		return
	}
	hist, histErr := c.GetHistory(task.ComfyPromptID)
	if histErr == nil && historyHasPrompt(hist, task.ComfyPromptID) {
		s.finishTask(&task)
		return
	}
	item, _ := hist[task.ComfyPromptID].(map[string]any)
	if item == nil {
		item = hist
	}
	status, _ := item["status"].(map[string]any)
	if status["completed"] == true || status["status_str"] == "success" {
		s.recoveryState(&task, "awaiting_result", "上游已完成，等待可用输出；查询不会重提交")
		return
	}
	queueState, err := promptQueueState(c, task.ComfyPromptID)
	if err != nil {
		s.recoveryState(&task, "unknown", "无法查询上游队列，执行结果待确认："+err.Error())
		return
	}
	if queueState == "absent" {
		if histErr != nil {
			s.recoveryState(&task, "unknown", "历史查询失败且队列中未发现任务；不会自动重提交")
			return
		}
		s.settleAbsentPrompt(&task, c)
		return
	}
	observedStatus := "queued"
	if queueState == "queue_running" {
		observedStatus = "running"
	}
	if err := s.db.Model(&task).Where("status IN ?", []string{"pending", "queued", "running"}).Update("status", observedStatus).Error; err != nil {
		return
	}
	task.Status = observedStatus
	if task.ProviderOutcome == "cancel_requested" {
		s.push(&task)
		return
	}
	s.recoveryState(&task, "accepted", "已按上游任务ID确认状态："+observedStatus)
}

// RefreshTaskResult 主动按任务自己的 prompt_id 查询 history。
// 不依赖本地 status：服务重启或事件丢失时，已提交任务可能错误停留在 pending。
func (s *TaskService) RefreshTaskResult(taskID string) {
	var task models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return
	}
	// 即使本地曾误标 failed/cancelled，也先尝试找回实际已生成的文件。
	if task.Port != nil && task.ComfyPromptID != "" {
		client, clientErr := s.clientForTask(&task)
		if clientErr == nil {
			if history, err := client.GetHistory(task.ComfyPromptID); err == nil && historyHasPrompt(history, task.ComfyPromptID) {
				s.finishTask(&task)
				return
			}
		}
	}
	// history/WS可能丢失，或任务已标记success但result_files为空；直接扫描实际输出。
	if strings.TrimSpace(task.ResultFiles) == "" || task.ResultFiles == "[]" || task.Status != "success" {
		s.tryRecoverTaskOutput(&task)
	}
}

func historyHasPrompt(history map[string]any, promptID string) bool {
	item, ok := history[promptID].(map[string]any)
	if !ok {
		// 部分代理会把 /history/{id} 的内部对象直接返回。
		item = history
	}
	status, _ := item["status"].(map[string]any)
	statusStr := strings.ToLower(strings.TrimSpace(fmt.Sprint(status["status_str"])))
	if statusStr == "error" {
		return true // 交给 finishTask 写入明确失败状态
	}
	outputs, ok := item["outputs"].(map[string]any)
	if !ok || len(outputs) == 0 {
		return false
	}
	for _, raw := range outputs {
		node, _ := raw.(map[string]any)
		for _, kind := range []string{"videos", "gifs", "images", "audio", "audios", "files", "3d"} {
			list, _ := node[kind].([]any)
			for _, entry := range list {
				file, _ := entry.(map[string]any)
				filename, exists := file["filename"]
				if exists && strings.TrimSpace(fmt.Sprint(filename)) != "" {
					return true
				}
			}
		}
	}
	return false
}

// StartRecovery 启动后台恢复循环：扫描所有 running/queued 任务，
// 处理平台重启 / 实例重启后遗留的卡死任务（WS 监听器已丢失的场景）
func (s *TaskService) StartRecovery() {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		// 启动后先恢复进程退出时遗留的 pending 和尚未提交到 ComfyUI 的孤儿任务。
		s.recoverStartupOrphans()
		s.recoverStuckTasks()
		for range ticker.C {
			s.recoverStuckTasks()
			s.dispatchPendingTasks()
		}
	}()
}

// recoverStartupOrphans handles tasks whose in-memory executor disappeared on process exit.
// Tasks already carrying a provider prompt ID are reconciled instead of resubmitted.
func (s *TaskService) recoverStartupOrphans() {
	var tasks []models.Task
	if err := s.db.Where("status IN ?", []string{"pending", "queued", "running"}).Find(&tasks).Error; err != nil {
		log.Printf("[recover] startup scan failed: %v", err)
		return
	}
	for i := range tasks {
		task := tasks[i]
		if task.ComfyPromptID != "" && task.Port != nil {
			go s.reconcile(task.TaskID)
			continue
		}
		if task.SubmitAttemptedAt != nil || task.Status != "pending" {
			s.recoveryState(&task, "unknown", "服务重启后提交结果待确认；没有可查询的上游任务ID，不会自动重提交。旧任务同样保守保留。")
			continue
		}
		go func(id string) {
			if err := s.Execute(id); err != nil {
				log.Printf("[recover] restart task %s failed: %v", id, err)
			}
		}(task.TaskID)
	}
}

// dispatchPendingTasks retries durable tasks that could not reserve a GPU when they were created.
// Execute performs the authoritative pending->running claim, so overlapping timer ticks
// cannot submit the same task twice. Stop on the first capacity error to preserve FIFO order.
func (s *TaskService) dispatchPendingTasks() {
	var tasks []models.Task
	limit := 8
	if s.cfg != nil && s.cfg.Comfy.GPUCount > 0 {
		limit = s.cfg.Comfy.GPUCount
	}
	if err := s.db.Where("status = ?", "pending").Order("created_at, id").Limit(limit).Find(&tasks).Error; err != nil {
		return
	}
	for i := range tasks {
		taskID := tasks[i].TaskID
		if err := s.Execute(taskID); err != nil {
			if errors.Is(err, errNoFreeGPU) {
				return
			}
			log.Printf("[queue] dispatch pending task %s failed: %v", taskID, err)
		}
	}
}

// recoverStuckTasks 扫描 running/queued 任务并触发 reconcile
func (s *TaskService) recoverStuckTasks() {
	var tasks []models.Task
	if err := s.db.Where("status IN ?", []string{"running", "queued"}).Find(&tasks).Error; err != nil {
		return
	}
	for i := range tasks {
		t := tasks[i]
		go func(task models.Task) {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[recover] task %s panic: %v", task.TaskID, r)
				}
			}()
			s.reconcile(task.TaskID)
		}(t)
	}
}

// recoverFromOutput 实例重启丢失 history 时，从可能的输出目录恢复任务结果。
func (s *TaskService) recoverFromOutput(task *models.Task) {
	if s.tryRecoverTaskOutput(task) {
		return
	}
	s.recoveryState(task, "unknown", "上游队列/历史未发现任务，尚未找到输出；无法据此证明失败，不会自动重提交")
}

// tryRecoverTaskOutput 同时兼容多GPU output_workers 和标准 ComfyUI/output。
func (s *TaskService) tryRecoverTaskOutput(task *models.Task) bool {
	roots := []string{filepath.Join(s.cfg.Comfy.ComfyDir, "output")}
	if task.GPUIndex != nil {
		roots = append([]string{filepath.Join(s.cfg.Comfy.ComfyDir, "output_workers", fmt.Sprintf("gpu%d", *task.GPUIndex))}, roots...)
	}
	var matches []map[string]string
	seen := map[string]bool{}
	for _, root := range roots {
		for _, file := range s.findTaskOutputs(root, task.TaskID) {
			key := file["subfolder"] + "/" + file["filename"]
			if !seen[key] {
				matches = append(matches, file)
				seen[key] = true
			}
		}
	}
	if len(matches) == 0 {
		return false
	}
	filesJSON, _ := json.Marshal(matches)
	now := time.Now()
	s.db.Model(task).Updates(map[string]any{"status": "success", "progress": 100, "result_files": string(filesJSON), "finished_at": now, "error": ""})
	task.Status, task.Progress, task.ResultFiles = "success", 100, string(filesJSON)
	s.push(task)
	s.stopListener(task.TaskID)
	log.Printf("[task] %s 从输出目录恢复完成: %d 个文件", task.TaskID, len(matches))
	return true
}

// findTaskOutputs 递归扫描目录，按任务 ID 匹配输出文件
func matchesTaskOutputName(name, taskID string) bool {
	return taskID != "" && strings.Contains(name, taskID)
}

func (s *TaskService) findTaskOutputs(root, taskID string) []map[string]string {
	var out []map[string]string
	var walk func(dir, sub string)
	walk = func(dir, sub string) {
		entries, err := s.remote.ListDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				walk(filepath.Join(dir, e.Name()), filepath.Join(sub, e.Name()))
				continue
			}
			// 模板通常输出 character_<task_id> 或 asset_<task_id>，不能只判断前缀。
			if matchesTaskOutputName(e.Name(), taskID) {
				ext := strings.ToLower(filepath.Ext(e.Name()))
				ftype := "images"
				switch ext {
				case ".mp4", ".webm", ".mov", ".mkv":
					ftype = "videos"
				case ".mp3", ".wav", ".flac":
					ftype = "audio"
				case ".json":
					ftype = "files"
				case ".gif":
					ftype = "gifs"
				case ".glb", ".gltf", ".obj", ".fbx", ".ply", ".vrm", ".splat":
					ftype = "3d"
				}
				out = append(out, map[string]string{
					"type": ftype, "filename": e.Name(),
					"subfolder": strings.TrimPrefix(sub, "/"),
				})
			}
		}
	}
	walk(root, "")
	return out
}

func (s *TaskService) stopListener(taskID string) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	if ch, ok := s.wsActive[taskID]; ok {
		close(ch)
		delete(s.wsActive, taskID)
	}
	delete(s.nodeClasses, taskID)
}

// push 广播任务更新
func (s *TaskService) push(task *models.Task) {
	s.hub.Broadcast("task_update", TaskUpdatePayload(task))
}

// RequeueTask 重新排队：把已绑定 GPU 的 queued 任务从原实例队列摘除，解除 GPU 绑定回 pending，
// 重新走调度（先过 video_concurrency 并发闸门，再经 pickInstance 探测 3 次确定可用 GPU 后分配）。
func (s *TaskService) RequeueTask(taskID string) error {
	var task models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return err
	}
	if task.Status != "queued" {
		return fmt.Errorf("仅排队中（queued）任务可重新排队")
	}
	if task.SubmitAttemptedAt != nil || task.ComfyPromptID != "" || task.ProviderOutcome == "unknown" {
		return fmt.Errorf("任务已有上游提交记录；请先核查并确认取消，再显式重试，不能直接重新排队")
	}
	s.stopListener(taskID)
	// 解除 GPU 绑定回 pending，等待重新调度
	reset := s.db.Model(&task).Where("status = 'queued' AND submit_attempted_at IS NULL AND COALESCE(comfy_prompt_id, '') = ''").Updates(map[string]any{
		"status": "pending", "instance_id": nil, "gpu_index": nil, "port": nil,
		"comfy_prompt_id": "", "started_at": nil, "progress": 0, "current_node": "", "error": "",
	})
	if reset.Error != nil {
		return reset.Error
	}
	if reset.RowsAffected != 1 {
		return fmt.Errorf("任务状态或提交证据已变化，拒绝重新排队")
	}
	task.Status = "pending"
	s.push(&task)
	// 异步重新调度：并发闸门未满且有可用 GPU 时立即分配，否则保持排队等待
	go func() {
		if err := s.Execute(taskID); err != nil {
			log.Printf("[task] %s requeue execute failed: %v", taskID, err)
		}
	}()
	return nil
}

// CancelTask 取消任务
func (s *TaskService) CancelTask(taskID string) error {
	var task models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return err
	}
	if task.Status == "success" || task.Status == "failed" || task.Status == "cancelled" {
		return fmt.Errorf("任务已结束")
	}
	needsConfirmation := task.SubmitAttemptedAt != nil || task.ComfyPromptID != "" || task.Status == "running" || task.ProviderOutcome == "unknown"
	if needsConfirmation {
		confirmed := false
		if task.ComfyPromptID != "" && task.Port != nil {
			if c, err := s.clientForTask(&task); err == nil {
				if state, err := promptQueueState(c, task.ComfyPromptID); err == nil && state == "queue_pending" {
					if c.DeletePrompt(task.ComfyPromptID) == nil {
						state, err = promptQueueState(c, task.ComfyPromptID)
						confirmed = err == nil && state == "absent"
					}
				}
			}
		}
		if !confirmed {
			s.recoveryState(&task, "cancel_requested", "已记录停止请求，上游尚未确认停止；仍会核查并接收原任务结果。实例级 interrupt 可能误停其他任务，未自动发送；如需立即中断，请到原实例核查后操作。")
			return nil
		}
	}
	finished := time.Now()
	query := s.db.Model(&task).Where("status IN ?", []string{"pending", "queued", "running"})
	if !needsConfirmation {
		query = query.Where("submit_attempted_at IS NULL AND COALESCE(comfy_prompt_id, '') = ''")
	}
	res := query.Updates(map[string]any{"status": "cancelled", "error": "已确认取消", "finished_at": finished, "provider_outcome": "", "recovery_note": ""})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("任务状态或提交证据已变化，请核查后重试停止")
	}
	task.ProviderOutcome, task.RecoveryNote = "", ""
	task.Status = "cancelled"
	task.Error = "用户取消"
	task.FinishedAt = &finished
	s.push(&task)
	s.stopListener(taskID)
	return nil
}

// StopTask 用户明确停止：尽力让上游停下（排队中则删除，执行中则只中断这个 prompt），
// 然后无论上游是否响应都结束平台任务并释放实例。上游若仍在跑，调度会因 ComfyUI 队列非空而避开该实例。
func (s *TaskService) StopTask(taskID string) error {
	var task models.Task
	if err := s.db.Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return err
	}
	if task.Status == "success" || task.Status == "failed" || task.Status == "cancelled" {
		return fmt.Errorf("任务已结束")
	}
	reason := "用户停止"
	if task.ComfyPromptID != "" && task.Port != nil {
		if c, err := s.clientForTask(&task); err != nil {
			reason += "（实例不可达，未能通知 ComfyUI）"
		} else if state, err := promptQueueState(c, task.ComfyPromptID); err != nil {
			reason += "（无法查询 ComfyUI 队列，未能通知 ComfyUI）"
		} else if state == "queue_pending" && c.DeletePrompt(task.ComfyPromptID) != nil {
			reason += "（从 ComfyUI 队列删除失败）"
		} else if state == "queue_running" && c.InterruptPrompt(task.ComfyPromptID) != nil {
			reason += "（中断 ComfyUI 执行失败）"
		}
	}
	s.confirmCancelled(&task, reason)
	return nil
}

// CancelAllTasks 停止全部未完成任务（pending/queued/running），返回停止数量
func (s *TaskService) CancelAllTasks() (int, error) {
	var tasks []models.Task
	if err := s.db.Where("status IN ?", []string{"pending", "queued", "running"}).Find(&tasks).Error; err != nil {
		return 0, err
	}
	count := 0
	for i := range tasks {
		if err := s.StopTask(tasks[i].TaskID); err == nil {
			var latest models.Task
			if s.db.Where("task_id = ?", tasks[i].TaskID).First(&latest).Error == nil && latest.Status == "cancelled" {
				count++
			}
		}
	}
	return count, nil
}
