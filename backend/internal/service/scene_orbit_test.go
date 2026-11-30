package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"comfyui-console/internal/models"
)

func newOrbitFixture(t *testing.T) (frameConvertFixture, models.Scene) {
	t.Helper()
	f := newFrameConvertFixture(t)
	if err := f.ps.db.AutoMigrate(&models.SceneOrbitTake{}, &models.FrameCandidate{}, &models.SceneContinuity{}); err != nil {
		t.Fatal(err)
	}
	tpl := loadTemplateForTest(t, "minimax_h3_orbit_keyframes.json")
	if err := f.ps.db.Create(&tpl).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.upload.SaveFile(fmt.Sprint(f.source.ProjectID), "image", "board.png", testPNG(t, 32, 32)); err != nil {
		t.Fatal(err)
	}
	scene := models.Scene{ProjectID: f.source.ProjectID, EpisodeN: 1, Generation: 1, Order: 2, ImageFile: "board.png", ImageTaskID: "board-task", ImagePrompt: "两人对峙", Status: "image_ready"}
	f.ps.db.Create(&scene)
	f.ps.db.Create(&models.GenerationCandidate{ProjectID: scene.ProjectID, EntityType: "scene", EntityID: scene.ID, MediaType: "image", TaskID: "board-task", File: "board.png", IsCurrent: true})
	return f, scene
}

func TestStartSceneOrbitSubmitsStoryboardImageWithoutTouchingScene(t *testing.T) {
	f, scene := newOrbitFixture(t)
	row, err := f.ps.StartSceneOrbit(&scene)
	if err != nil {
		t.Fatal(err)
	}
	var task models.Task
	if err := f.ps.db.Where("task_id = ?", row.TaskID).First(&task).Error; err != nil {
		t.Fatalf("orbit task not recorded: %v", err)
	}
	if task.Prompt != orbitKeyframesPrompt || !strings.Contains(task.InputsJSON, `"source_image"`) || !strings.Contains(task.InputsJSON, `"board.png"`) {
		t.Fatalf("prompt=%q inputs=%s", task.Prompt, task.InputsJSON)
	}
	if row.SourceImage != "board.png" || row.AdoptedFrame != -1 {
		t.Fatalf("take=%+v", row)
	}
	f.ps.db.Model(&models.Task{}).Where("task_id = ?", row.TaskID).Update("status", "running")
	if _, err := f.ps.StartSceneOrbit(&scene); err != errSceneOrbitActive {
		t.Fatalf("an active orbit must conflict, err=%v", err)
	}
	var saved models.Scene
	f.ps.db.First(&saved, scene.ID)
	if saved.ImageFile != "board.png" || saved.ImageTaskID != "board-task" || saved.Status != "image_ready" {
		t.Fatalf("starting an orbit must not touch the Scene: %+v", saved)
	}
	if _, err := f.ps.StartSceneOrbit(&models.Scene{ID: 99, ProjectID: scene.ProjectID}); err == nil {
		t.Fatal("a Scene without a storyboard image must be rejected")
	}
}

func TestSyncSceneOrbitsDownloadsAllFramesInOrderAndAdoptsPickedFrame(t *testing.T) {
	f, scene := newOrbitFixture(t)
	bodies := map[string][]byte{}
	for i := 1; i <= 3; i++ {
		bodies[fmt.Sprintf("orbit-t_%05d_.png", i)] = testPNG(t, 8+i, 8)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := bodies[r.URL.Query().Get("filename")]; ok && r.URL.Path == "/view" && r.URL.Query().Get("subfolder") == "orbit" {
			w.Write(body)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	inst := models.Instance{GPUIndex: 0, Host: "127.0.0.1", Port: comfyTestPort(server), Status: "running"}
	f.ps.db.Create(&inst)
	// History outputs are not guaranteed to list frames in order.
	files, _ := json.Marshal([]map[string]string{
		{"filename": "orbit-t_00003_.png", "subfolder": "orbit", "type": "images"},
		{"filename": "orbit-t_00001_.png", "subfolder": "orbit", "type": "images"},
		{"filename": "orbit-t_00002_.png", "subfolder": "orbit", "type": "images"},
	})
	f.ps.db.Create(&models.Task{TaskID: "orbit-t", Status: "success", Port: &inst.Port, InstanceID: &inst.ID, ResultFiles: string(files)})
	take := models.SceneOrbitTake{ProjectID: scene.ProjectID, SceneID: scene.ID, SourceImage: "board.png", TaskID: "orbit-t", AdoptedFrame: -1}
	f.ps.db.Create(&take)

	if !f.ps.syncSceneOrbits() {
		t.Fatal("finished orbit must be synced")
	}
	f.ps.db.First(&take, take.ID)
	frames := orbitFrames(&take)
	if len(frames) != 3 || take.Error != "" || take.TaskID != "orbit-t" {
		t.Fatalf("take=%+v", take)
	}
	for i, name := range frames {
		data, err := os.ReadFile(filepath.Join(f.upload.InputDir(), fmt.Sprint(scene.ProjectID), name))
		if err != nil || !bytes.Equal(data, bodies[fmt.Sprintf("orbit-t_%05d_.png", i+1)]) {
			t.Fatalf("frame %d (%s) not saved in orbit order: %v", i, name, err)
		}
	}
	if f.ps.syncSceneOrbits() {
		t.Fatal("a synced orbit must not be downloaded again")
	}
	var saved models.Scene
	f.ps.db.First(&saved, scene.ID)
	if saved.ImageFile != "board.png" {
		t.Fatalf("sync must not replace the storyboard: %q", saved.ImageFile)
	}

	if _, err := f.ps.AdoptSceneOrbitFrame(&saved, &take, 3); err == nil {
		t.Fatal("an out-of-range frame must be rejected")
	}
	candidate, err := f.ps.AdoptSceneOrbitFrame(&saved, &take, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !candidate.IsCurrent || candidate.MediaType != "image" || candidate.File != frames[1] || !strings.HasPrefix(candidate.TaskID, "orbit-image-") {
		t.Fatalf("candidate=%+v", candidate)
	}
	var provenance map[string]any
	if err := json.Unmarshal([]byte(candidate.ProvenanceJSON), &provenance); err != nil {
		t.Fatal(err)
	}
	if provenance["source"] != "orbit_keyframe" || provenance["orbit_task_id"] != "orbit-t" || fmt.Sprint(provenance["frame_index"]) != "1" || provenance["source_image"] != "board.png" {
		t.Fatalf("provenance=%v", provenance)
	}
	var old models.GenerationCandidate
	f.ps.db.Where("task_id = ?", "board-task").First(&old)
	if old.IsCurrent {
		t.Fatal("the previous storyboard must be demoted to history, not dropped")
	}
	f.ps.db.First(&saved, scene.ID)
	f.ps.db.First(&take, take.ID)
	if saved.ImageFile != frames[1] || take.AdoptedFrame != 1 {
		t.Fatalf("scene image=%q adopted=%d", saved.ImageFile, take.AdoptedFrame)
	}
}

func TestSyncSceneOrbitsRecordsFailedTask(t *testing.T) {
	f, scene := newOrbitFixture(t)
	f.ps.db.Create(&models.Task{TaskID: "orbit-bad", Status: "failed", Error: "LoRA 文件不存在"})
	take := models.SceneOrbitTake{ProjectID: scene.ProjectID, SceneID: scene.ID, SourceImage: "board.png", TaskID: "orbit-bad", AdoptedFrame: -1}
	f.ps.db.Create(&take)
	if !f.ps.syncSceneOrbits() {
		t.Fatal("failed orbit must be recorded")
	}
	f.ps.db.First(&take, take.ID)
	if take.Error != "LoRA 文件不存在" || take.FramesJSON != "" {
		t.Fatalf("take=%+v", take)
	}
	if _, err := f.ps.AdoptSceneOrbitFrame(&scene, &take, 0); err == nil {
		t.Fatal("a failed orbit has no frame to adopt")
	}
}

func TestOrbitKeyframesTemplateRendersSameImageAsFirstAndLastFrame(t *testing.T) {
	tpl := loadTemplateForTest(t, "minimax_h3_orbit_keyframes.json")
	params := map[string]any{"prompt": orbitKeyframesPrompt, "seed": float64(7), "_task_id": "orbit-task"}
	if err := normalizeTemplateFiles(&tpl, params, map[string][]FileMeta{"source_image": {{TaskID: "12", Name: "scene.png"}}}); err != nil {
		t.Fatal(err)
	}
	workflow, err := (&TaskService{}).RenderWorkflow(&tpl, params)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(workflow)
	if strings.Contains(string(raw), "{{") {
		t.Fatalf("unrendered placeholder: %s", raw)
	}
	node := func(id string) map[string]any { return workflow[id].(map[string]any) }
	inputs := func(id string) map[string]any { return node(id)["inputs"].(map[string]any) }
	if inputs("100")["image"] != "12/scene.png" {
		t.Fatalf("source image=%v", inputs("100"))
	}
	cond := inputs("6")
	if fmt.Sprint(cond["first_frame"]) != "[100 0]" || fmt.Sprint(cond["last_frame"]) != "[100 0]" {
		t.Fatalf("first and last frame must both be the source image: %v", cond)
	}
	if fmt.Sprint(cond["width"]) != "768" || fmt.Sprint(cond["height"]) != "768" || fmt.Sprint(cond["length"]) != "73" || cond["prompt"] != orbitKeyframesPrompt {
		t.Fatalf("conditioning=%v", cond)
	}
	lora := inputs("2")
	if node("2")["class_type"] != "LoraLoaderModelOnly" || lora["lora_name"] != `minimax-h3\minimax_h3_flf2v_lora_v1.safetensors` || fmt.Sprint(lora["strength_model"]) != "1" {
		t.Fatalf("lora=%v", node("2"))
	}
	sampler := inputs("7")
	if fmt.Sprint(sampler["model"]) != "[2 0]" || fmt.Sprint(sampler["steps"]) != "28" || fmt.Sprint(sampler["cfg"]) != "1" || sampler["sampler_name"] != "res_multistep" || fmt.Sprint(sampler["seed"]) != "7" {
		t.Fatalf("sampler=%v", sampler)
	}
	if node("9")["class_type"] != "SaveImage" || inputs("9")["filename_prefix"] != "orbit/orbit-task" {
		t.Fatalf("save=%v", node("9"))
	}
}
