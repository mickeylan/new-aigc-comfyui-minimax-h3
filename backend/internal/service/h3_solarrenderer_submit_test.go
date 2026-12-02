package service

import (
	"strings"
	"testing"

	"comfyui-console/internal/models"
)

// 选了 SolarRenderer 与 3D 结构视频：不得被改成 ref2v_3d，缺首帧/结构视频或结构不是 24fps 时
// 在提交任何任务之前明确拒绝，场景状态不变。
func TestSolarRendererSubmissionFailsClosed(t *testing.T) {
	cases := []struct {
		name    string
		updates map[string]any
		want    string
	}{
		{"missing first frame", map[string]any{"video_3d_ref_video": "studio-shots-a.webm"}, "SolarRenderer 模板缺少首帧"},
		{"missing structure video", map[string]any{"video_first_frame_img": "start.png"}, "SolarRenderer 模板需要 3D 结构视频"},
		{"non-24fps structure", map[string]any{"video_3d_ref_video": "studio-shots-a.webm", "video_first_frame_img": "start.png"}, "24fps"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTranslationHTTPFixture(t)
			configureDefaultRef2VFixture(t, f)
			if err := f.db.AutoMigrate(&models.Task{}, &models.Setting{}, &models.Material{}); err != nil {
				t.Fatal(err)
			}
			tpl := loadTemplateForTest(t, "minimax_h3_solarrenderer.json")
			if err := f.db.Create(&models.Template{Name: tpl.Name, Code: tpl.Code, WorkflowJSON: tpl.WorkflowJSON, InputsJSON: tpl.InputsJSON, Enabled: true}).Error; err != nil {
				t.Fatal(err)
			}
			if strings.Contains(tc.want, "24fps") {
				manifest := materialDerivationFixture(t) // 1fps Studio 清单
				if err := f.db.Create(&models.Material{Name: "a", Type: "video", Path: "materials/studio-shots-a.webm", DerivationManifest: manifest}).Error; err != nil {
					t.Fatal(err)
				}
			}
			updates := map[string]any{"video_template": h3SolarRendererTemplate, "status": "image_ready", "duration": 5}
			for k, v := range tc.updates {
				updates[k] = v
			}
			if err := f.db.Model(&models.Scene{}).Where("id = ?", f.sc.ID).Updates(updates).Error; err != nil {
				t.Fatal(err)
			}
			err := f.svc.Projects.GenerateSceneVideo(&f.p, &f.sc)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			var count int64
			if err := f.db.Model(&models.Task{}).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("unexpected tasks=%d err=%v", count, err)
			}
			var saved models.Scene
			if err := f.db.First(&saved, f.sc.ID).Error; err != nil {
				t.Fatal(err)
			}
			if saved.Status != "image_ready" || saved.VideoTemplate != h3SolarRendererTemplate || saved.VideoTaskID != "" {
				t.Fatalf("rejection changed scene: status=%s template=%s task=%s", saved.Status, saved.VideoTemplate, saved.VideoTaskID)
			}
		})
	}
}
