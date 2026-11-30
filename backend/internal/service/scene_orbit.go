package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/image/draw"

	"comfyui-console/internal/models"
	"github.com/gin-gonic/gin"
)

const orbitKeyframesTemplateCode = "minimax_h3_orbit_keyframes"

// orbitKeyframesPrompt is the 360-orbit LoRA's instance prompt, used verbatim. The storyboard image
// carries every visual detail, so nothing about the Scene is added to it.
const orbitKeyframesPrompt = "One frozen instant. Only the camera moves. In a continuous 360 orbit. Preserve every person and object in exactly the same world position, orientation, shape and pose throughout the shot. Airborne objects remain suspended at the captured height and angle: no wobbling, shaking, spinning, drifting, falling or continued action. Keep faces, hands, clothing, liquids and the background motionless while retaining their natural appearance. Camera parallax is the only source of apparent movement. No cuts, zoom, morphing or added objects."

var errSceneOrbitActive = errors.New("该分镜的环绕多角度任务正在生成")

// orbitCanvas picks the 32-pixel-grid canvas closest to the storyboard's aspect ratio whose pixel count
// stays near the LoRA's trained 768×768. A square canvas would distort a 16:9 storyboard:
// MiniMaxH3ImageToVideo stretches the first frame but cover-crops the last, so the two ends differ
// and fake a horizontal stretch instead of an orbit.
func orbitCanvas(w, h int) (int, int, error) {
	if w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("分镜图尺寸无效")
	}
	const pixels = 768 * 768
	ratio := float64(w) / float64(h)
	bestW, bestH, bestDrift, bestArea := 0, 0, math.Inf(1), math.Inf(1)
	for ch := 256; ch <= 1280; ch += 32 {
		cw := int(math.Round(float64(ch)*ratio/32)) * 32
		area := float64(cw*ch) / pixels
		if cw < 256 || cw > 1280 || area < 0.7 || area > 1.3 {
			continue
		}
		drift, areaGap := math.Abs(float64(cw)/float64(ch)/ratio-1), math.Abs(area-1)
		if drift < bestDrift-1e-9 || (math.Abs(drift-bestDrift) <= 1e-9 && areaGap < bestArea) {
			bestW, bestH, bestDrift, bestArea = cw, ch, drift, areaGap
		}
	}
	if bestW == 0 || bestDrift > frameConvertMaxRatioDrift {
		return 0, 0, fmt.Errorf("分镜图宽高比 %.2f 超出环绕可保持的范围，为避免裁切或变形未提交", ratio)
	}
	return bestW, bestH, nil
}

// orbitImageSize reads a project image's pixel size without decoding it.
func (s *ProjectService) orbitImageSize(projectID uint, name string) (int, int, error) {
	data, err := s.readProjectInput(projectID, name)
	if err != nil {
		return 0, 0, fmt.Errorf("读取分镜图失败: %w", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, fmt.Errorf("无法读取分镜图尺寸: %w", err)
	}
	return cfg.Width, cfg.Height, nil
}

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
	sw, sh, err := s.orbitImageSize(sc.ProjectID, source)
	if err != nil {
		return nil, err
	}
	width, height, err := orbitCanvas(sw, sh)
	if err != nil {
		return nil, err
	}
	task, err := s.tasks.CreateTask(CreateTaskReq{TemplateID: tpl.ID, Prompt: orbitKeyframesPrompt, Params: map[string]any{"seed": -1, "width": width, "height": height},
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
	file, generated, err := s.orbitFrameAtSourceSize(sc.ProjectID, take, frames[frameIndex])
	if err != nil {
		return nil, err
	}
	candidate, err := s.completeSceneCandidate(SceneCandidateCapture{
		ProjectID: sc.ProjectID, SceneID: sc.ID, MediaType: "image",
		TaskID: studioCandidateTaskID("orbit-image", sc.ID),
		File:   file,
		Prompt: sc.ImagePrompt,
		Provenance: map[string]any{"source": "orbit_keyframe", "orbit_task_id": take.TaskID,
			"frame_index": frameIndex, "frame_count": len(frames), "source_image": take.SourceImage,
			"orbit_frame": frames[frameIndex], "generated_size": generated},
	})
	if err != nil {
		return nil, err
	}
	s.db.Model(&models.SceneOrbitTake{}).Where("id = ?", take.ID).Update("adopted_frame", frameIndex)
	return candidate, nil
}

// orbitFrameAtSourceSize resamples a picked orbit frame to the source storyboard's exact pixel size, so
// an adopted frame replaces the storyboard at its original dimensions. The orbit ran at a smaller
// canvas of the same aspect ratio; the enlargement adds no detail.
func (s *ProjectService) orbitFrameAtSourceSize(projectID uint, take *models.SceneOrbitTake, frame string) (string, string, error) {
	sw, sh, err := s.orbitImageSize(projectID, take.SourceImage)
	if err != nil {
		return "", "", fmt.Errorf("无法按原分镜图尺寸采用: %w", err)
	}
	data, err := s.readProjectInput(projectID, frame)
	if err != nil {
		return "", "", fmt.Errorf("读取环绕帧失败: %w", err)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", "", fmt.Errorf("无法解码环绕帧: %w", err)
	}
	b := src.Bounds()
	generated := fmt.Sprintf("%dx%d", b.Dx(), b.Dy())
	if b.Dx() == sw && b.Dy() == sh {
		return frame, generated, nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return "", "", err
	}
	name := strings.TrimSuffix(frame, filepath.Ext(frame)) + fmt.Sprintf("_%dx%d.png", sw, sh)
	path, _, err := s.upload.SaveFile(fmt.Sprint(projectID), "image", name, out.Bytes())
	if err != nil {
		return "", "", fmt.Errorf("保存原尺寸环绕帧失败: %w", err)
	}
	return filepath.Base(path), generated, nil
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
