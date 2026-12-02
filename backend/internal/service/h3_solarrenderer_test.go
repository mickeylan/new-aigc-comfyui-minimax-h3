package service

import (
	"strings"
	"testing"

	"comfyui-console/internal/models"
)

// TestBuildSolarRendererPromptUsesTrainedSentences 守住 SolarRenderer 提示词：
// 定义/保留句逐字取自训练句，<Picture N> 句与台词删掉（该模板没有参考图、只出静音画面），
// <Subject N> 换回角色名，不添加任何视觉细节。
func TestBuildSolarRendererPromptUsesTrainedSentences(t *testing.T) {
	refs := []string{"- 图1：角色「阿青」四视图", "- 图2：场景「竹林」"}
	dubs := []models.Dialogue{{Character: "阿青", Text: "走吧。"}}
	source := "subject_definitions:\n<Subject 1> is 「阿青」 from <Picture 1>.\n\nsummary:\n[reference generation] x\n\nretention_analysis:\n<Subject 1> (where explicitly shown): fully_preserved.\n\n" +
		"detailed_description:\nThe target video uses a 2D animation style.\n[Shot 1] <Subject 1> walks through the bamboo grove shown in <Picture 2>. <Subject 1> stops and turns. <Subject 1> (S1) says: <d>[Chinese] 走吧。</d>.\n[Shot 2] At 00:03.000, the camera pushes in on <Subject 1>.\n\n" +
		"overall_soundscape:\nWind.\n\nnon_diegetic_music:\nN/A"
	got := buildSolarRendererPrompt(source, solarRendererConditionForMode("white"), refs, dubs)
	for _, want := range []string{
		"<Video 1> is an untextured grey block-out of the scene, rendered from the same camera as the target video, giving the layout, the large geometry, the characters' bodies, their motion and the camera of every frame.",
		"<Video 2> is the first frame of [Shot 1], held still.",
		"[keyframe completion + reference generation] The target video begins from <Video 2> and follows the frame-by-frame structure and motion of <Video 1>.",
		"<Video 1> (frame-by-frame layout, geometry, motion and camera): attribute_transfer - the layout, large shapes, character bodies, motion and camera are followed exactly; small objects, materials, colours and lighting are not given by <Video 1> and are the target video's own; the grey look of <Video 1> is not shown.",
		"<Video 2> ([Shot 1] first frame): fully_preserved - the composition, subjects, materials, colours and lighting of <Video 2> are the target video's first frame.",
		"[Shot 1] The shot begins from <Video 2>. 「阿青」 stops and turns.",
		"[Shot 2] At 00:03.000, the camera pushes in on 「阿青」.",
		"overall_soundscape:\nN/A\n\nnon_diegetic_music:\nN/A",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	for _, banned := range []string{"<Picture", "<Subject", "<d>", "走吧", "(S1)", "Wind."} {
		if strings.Contains(got, banned) {
			t.Fatalf("prompt must not contain %q:\n%s", banned, got)
		}
	}
	if strings.Count(got, "The shot begins from <Video 2>") != 1 {
		t.Fatalf("opening sentence must appear exactly once:\n%s", got)
	}
	if again := buildSolarRendererPrompt(got, solarRendererConditionForMode("white"), refs, dubs); again != got {
		t.Fatalf("an existing SolarRenderer prompt must be kept verbatim")
	}
	depth := buildSolarRendererPrompt(source, solarRendererConditionForMode("depth"), refs, dubs)
	if strings.Contains(depth, "game engine's depth") || !strings.Contains(depth, "near surfaces dark and far surfaces light, from the same camera as the target video") {
		t.Fatalf("Studio depth (near dark) must use a custom condition, not near_depth:\n%s", depth)
	}
}

func TestSolarRendererLimits(t *testing.T) {
	if got := solarRendererFrameCount(6.6); got != 158 {
		t.Fatalf("6.6s frames = %d, want 158", got)
	}
	if err := validateSolarRendererInputs(1, solarRendererFrameCount(8), solarRendererStructure{}); err == nil || !strings.Contains(err.Error(), "最多 158 帧") {
		t.Fatalf("8s must exceed the 170-frame silence, got %v", err)
	}
	if err := validateSolarRendererInputs(1, 158, solarRendererStructure{Known: true, FPS: 12, FrameCount: 400}); err == nil || !strings.Contains(err.Error(), "24fps") {
		t.Fatalf("12fps structure must be rejected, got %v", err)
	}
	if err := validateSolarRendererInputs(1, 158, solarRendererStructure{Known: true, FPS: 24, FrameCount: 100}); err == nil || !strings.Contains(err.Error(), "只有 100 帧") {
		t.Fatalf("short structure must be rejected, got %v", err)
	}
	if err := validateSolarRendererInputs(1, 124, solarRendererStructure{Known: true, FPS: 24, FrameCount: 130}); err != nil {
		t.Fatalf("valid structure rejected: %v", err)
	}
	if w, h := solarRendererVideoSize("9:16"); w != 768 || h != 1344 {
		t.Fatalf("9:16 size = %dx%d", w, h)
	}
}
