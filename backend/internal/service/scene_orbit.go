package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"comfyui-console/internal/models"
	"github.com/gin-gonic/gin"
)

const orbitKeyframesTemplateCode = "minimax_h3_orbit_keyframes"

// orbitKeyframesPrompt is the 360-orbit LoRA's instance prompt, used verbatim. The storyboard image
// carries every visual detail, so nothing about the Scene is added to it.
const orbitKeyframesPrompt = "One frozen instant. Only the camera moves. In a continuous 360 orbit. Preserve every person and object in exactly the same world position, orientation, shape and pose throughout the shot. Airborne objects remain suspended at the captured height and angle: no wobbling, shaking, spinning, drifting, falling or continued action. Keep faces, hands, clothing, liquids and the background motionless while retaining their natural appearance. Camera parallax is the only source of apparent movement. No cuts, zoom, morphing or added objects."

var errSceneOrbitActive = errors.New("该分镜的环绕多角度任务正在生成")

// orbitFrames decodes a take's saved frame files in orbit order.
func orbitFrames(take *models.SceneOrbitTake) []string {
	var frames []string
	_ = json.Unmarshal([]byte(take.FramesJSON), &frames)
	return frames
}

// StartSceneOrbit submits an orbit around the Scene's current storyboard image. The Scene itself is
// untouched; the user later adopts one frame as a storyboard candidate.
func (s *ProjectService) StartSceneOrbit(sc *models.Scene) (*models.SceneOrbitTake, error) {
	if sc == nil || strings.TrimSpace(sc.ImageFile) == "" {
		return nil, fmt.Errorf("该分镜还没有分镜图，无法环绕")
	}
	if s.tasks == nil {
		return nil, fmt.Errorf("环绕多角度依赖 ComfyUI 任务服务")
	}
	var latest models.SceneOrbitTake
	if err := s.db.Where("scene_id = ?", sc.ID).Order("id DESC").First(&latest).Error; err == nil && s.sheetTaskActive(latest.TaskID) {
		return nil, errSceneOrbitActive
	}
	tpl, err := enabledTemplateByCode(s.db, orbitKeyframesTemplateCode)
	if err != nil {
		return nil, err
	}
	source := filepath.Base(sc.ImageFile)
	task, err := s.tasks.CreateTask(CreateTaskReq{TemplateID: tpl.ID, Prompt: orbitKeyframesPrompt, Params: map[string]any{"seed": -1},
		Files: map[string][]FileMeta{"source_image": {{TaskID: fmt.Sprint(sc.ProjectID), Name: source}}}})
	if err != nil {
		return nil, fmt.Errorf("创建环绕多角度任务失败: %w", err)
	}
	row := models.SceneOrbitTake{ProjectID: sc.ProjectID, SceneID: sc.ID, SourceImage: source, TaskID: task.TaskID, AdoptedFrame: -1}
	if err := s.db.Create(&row).Error; err != nil {
		_ = s.tasks.CancelTask(task.TaskID)
		return nil, err
	}
	go func() {
		if err := s.tasks.Execute(task.TaskID); err != nil && !errors.Is(err, errNoFreeGPU) {
			log.Printf("[scene %d] execute orbit task %s failed: %v", sc.ID, task.TaskID, err)
		}
	}()
	s.pushProject(nil)
	return &row, nil
}

// orbitTaskUpdates downloads every frame of a finished orbit task; ok is false while it still runs.
// TaskID is kept after completion so an adopted frame can name the task it came from.
func (s *ProjectService) orbitTaskUpdates(row *models.SceneOrbitTake) (map[string]any, bool) {
	fail := func(msg string) (map[string]any, bool) { return map[string]any{"error": msg}, true }
	var task models.Task
	if err := s.db.Where("task_id = ?", row.TaskID).First(&task).Error; err != nil {
		return fail("环绕任务不存在，请重新生成")
	}
	switch task.Status {
	case "failed", "cancelled":
		msg := strings.TrimSpace(task.Error)
		if msg == "" {
			msg = "环绕任务已" + map[string]string{"failed": "失败", "cancelled": "取消"}[task.Status]
		}
		return fail(msg)
	case "success":
	default:
		return nil, false
	}
	var outputs []map[string]string
	_ = json.Unmarshal([]byte(task.ResultFiles), &outputs)
	var images []map[string]string
	for _, f := range outputs {
		if f["type"] == "images" && !isVideoExt(f["filename"]) {
			images = append(images, f)
		}
	}
	// SaveImage numbers frames with a zero-padded counter, so name order is orbit order.
	sort.SliceStable(images, func(i, j int) bool { return images[i]["filename"] < images[j]["filename"] })
	if len(images) == 0 || task.Port == nil || s.upload == nil || s.tasks == nil {
		return fail("环绕任务成功但未返回可用帧")
	}
	client := NewComfyClient(s.tasks.comfyHostForTask(&task), *task.Port)
	frames := make([]string, 0, len(images))
	for i, f := range images {
		data, err := client.DownloadOutput(f["filename"], f["subfolder"], "output")
		if err != nil {
			return fail(fmt.Sprintf("读取第%d帧失败: %v", i, err))
		}
		ext := filepath.Ext(f["filename"])
		if ext == "" {
			ext = detectImageExt(data)
		}
		path, _, err := s.upload.SaveFile(fmt.Sprint(row.ProjectID), "image", fmt.Sprintf("orbit_%d_%s_%03d%s", row.SceneID, row.TaskID, i, ext), data)
		if err != nil {
			return fail(fmt.Sprintf("保存第%d帧失败: %v", i, err))
		}
		frames = append(frames, filepath.Base(path))
	}
	raw, _ := json.Marshal(frames)
	return map[string]any{"frames_json": string(raw), "error": ""}, true
}

func (s *ProjectService) syncSceneOrbits() bool {
	var rows []models.SceneOrbitTake
	if !s.db.Migrator().HasTable(&models.SceneOrbitTake{}) || s.db.Where("task_id != '' AND COALESCE(frames_json, '') = '' AND COALESCE(error, '') = ''").Find(&rows).Error != nil {
		return false
	}
	changed := false
	for i := range rows {
		updates, ok := s.orbitTaskUpdates(&rows[i])
		if !ok {
			continue
		}
		res := s.db.Model(&models.SceneOrbitTake{}).Where("id = ? AND task_id = ?", rows[i].ID, rows[i].TaskID).Updates(updates)
		changed = changed || res.RowsAffected > 0
	}
	return changed
}

// AdoptSceneOrbitFrame makes one user-picked orbit frame the Scene's current storyboard candidate.
// The previous storyboard image stays in candidate history and downstream media is invalidated
// by the same rules as any other storyboard replacement.
func (s *ProjectService) AdoptSceneOrbitFrame(sc *models.Scene, take *models.SceneOrbitTake, frameIndex int) (*models.GenerationCandidate, error) {
	if sc == nil || take == nil || take.SceneID != sc.ID {
		return nil, fmt.Errorf("环绕结果不属于该分镜")
	}
	frames := orbitFrames(take)
	if frameIndex < 0 || frameIndex >= len(frames) {
		return nil, fmt.Errorf("帧序号 %d 超出范围（共 %d 帧）", frameIndex, len(frames))
	}
	candidate, err := s.completeSceneCandidate(SceneCandidateCapture{
		ProjectID: sc.ProjectID, SceneID: sc.ID, MediaType: "image",
		TaskID: studioCandidateTaskID("orbit-image", sc.ID),
		File:   frames[frameIndex],
		Prompt: sc.ImagePrompt,
		Provenance: map[string]any{"source": "orbit_keyframe", "orbit_task_id": take.TaskID,
			"frame_index": frameIndex, "frame_count": len(frames), "source_image": take.SourceImage},
	})
	if err != nil {
		return nil, err
	}
	s.db.Model(&models.SceneOrbitTake{}).Where("id = ?", take.ID).Update("adopted_frame", frameIndex)
	return candidate, nil
}

func (s *Service) HandleStartSceneOrbit(c *gin.Context) {
	scene, ok := s.loadScene(c)
	if !ok {
		return
	}
	row, err := s.Projects.StartSceneOrbit(scene)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errSceneOrbitActive) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"take": row, "message": "环绕多角度任务已提交，完成后请挑选满意的角度"})
}

func (s *Service) HandleListSceneOrbits(c *gin.Context) {
	scene, ok := s.loadScene(c)
	if !ok {
		return
	}
	var rows []models.SceneOrbitTake
	if err := s.DB.Where("scene_id = ?", scene.ID).Order("id DESC").Limit(10).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": rows})
}

func (s *Service) HandleAdoptSceneOrbitFrame(c *gin.Context) {
	scene, ok := s.loadScene(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("oid"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid orbit id"})
		return
	}
	var req struct {
		FrameIndex *int `json:"frame_index"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.FrameIndex == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请先选择一帧"})
		return
	}
	var take models.SceneOrbitTake
	if err := s.DB.Where("id = ? AND scene_id = ?", id, scene.ID).First(&take).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "环绕结果不存在"})
		return
	}
	candidate, err := s.Projects.AdoptSceneOrbitFrame(scene, &take, *req.FrameIndex)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "candidate_id": candidate.ID, "image_file": candidate.File,
		"message": "已采用为新的分镜图候选并设为当前；旧版本可在候选中切回"})
}
