package service

import (
	"strings"
	"testing"

	"comfyui-console/internal/models"
)

func storyboardRoleShots() []models.Shot {
	return []models.Shot{
		{Order: 1, Duration: 2, Description: "林青推门入店", StartState: "林青站在门外", EndState: "林青跨过门槛", PromptSubject: "林青在门口", PromptAction: "右手推门"},
		{Order: 2, Duration: 3, Description: "赵武拔刀相向", StartState: "赵武坐在桌边", EndState: "赵武刀尖指向林青", PromptSubject: "赵武起身", PromptAction: "拔刀"},
		{Order: 3, Duration: 2, Description: "两人对峙", StartState: "两人相隔三步", EndState: "林青后退半步按住剑柄", PromptSubject: "两人对峙", PromptAction: "林青按剑"},
	}
}

func TestResolveStoryboardFrameFollowsVideoRole(t *testing.T) {
	shots := storyboardRoleShots()
	at := 3.0
	late := 99.0
	cases := []struct {
		name  string
		scene models.Scene
		label string
		shot  int
	}{
		{"start uses first shot", models.Scene{StoryboardVideoRole: "start"}, "起始帧", 0},
		{"end uses last shot", models.Scene{StoryboardVideoRole: "end"}, "结束帧", 2},
		{"timed keyframe uses covering shot", models.Scene{StoryboardVideoRole: "keyframe", StoryboardVideoTime: &at}, "关键帧", 1},
		{"late keyframe clamps to last shot", models.Scene{StoryboardVideoRole: "keyframe", StoryboardVideoTime: &late}, "关键帧", 2},
		{"untimed keyframe leaves the choice open", models.Scene{StoryboardVideoRole: "keyframe"}, "关键帧", -1},
		{"empty role is a keyframe", models.Scene{}, "关键帧", -1},
		{"none leaves the choice open", models.Scene{StoryboardVideoRole: "none"}, "分镜图", -1},
	}
	for _, tc := range cases {
		frame := resolveStoryboardFrame(&tc.scene, shots)
		if frame.Label != tc.label || frame.Shot != tc.shot || frame.Brief == "" {
			t.Fatalf("%s: got label=%q shot=%d brief=%q", tc.name, frame.Label, frame.Shot, frame.Brief)
		}
	}
	if frame := resolveStoryboardFrame(&models.Scene{StoryboardVideoRole: "keyframe"}, shots); strings.Contains(frame.Brief, "开场关键帧") || !strings.Contains(frame.Brief, "不默认画开场") {
		t.Fatalf("untimed keyframe still assumes the opening: %s", frame.Brief)
	}
	// Shots without durations cannot place a time; the moment stays open.
	if got := shotIndexAt([]models.Shot{{Order: 1}, {Order: 2}}, 1); got != -1 {
		t.Fatalf("undated shots resolved to %d", got)
	}
}

func TestStoryboardDirectorFactsOfferOnlyTheRoleState(t *testing.T) {
	shots := storyboardRoleShots()
	end := storyboardDirectorFacts(resolveStoryboardFrame(&models.Scene{StoryboardVideoRole: "end"}, shots), shots, true)
	if !strings.Contains(end, "林青后退半步按住剑柄") || strings.Contains(end, "两人相隔三步") || strings.Contains(end, "林青站在门外") {
		t.Fatalf("end frame facts must carry only the last shot's end state: %s", end)
	}
	start := storyboardDirectorFacts(resolveStoryboardFrame(&models.Scene{StoryboardVideoRole: "start"}, shots), shots, true)
	if !strings.Contains(start, "林青站在门外") || strings.Contains(start, "林青跨过门槛") || strings.Contains(start, "赵武") {
		t.Fatalf("start frame facts must carry only the first shot's start state: %s", start)
	}
	open := resolveStoryboardFrame(&models.Scene{StoryboardVideoRole: "keyframe"}, shots)
	if got := storyboardDirectorFacts(open, shots, false); got != "" {
		t.Fatalf("submit-time append must not pile up candidate shots: %s", got)
	}
	if got := storyboardDirectorFacts(open, shots, true); strings.Count(got, "镜头") < 3 || !strings.Contains(got, "只选其中一个镜头") {
		t.Fatalf("designer should see every shot as a candidate: %s", got)
	}
}

func storyboardRoleScene(t *testing.T, ps *ProjectService, engine, role string, at *float64) models.Scene {
	t.Helper()
	project := models.Project{Title: "客栈", Genre: "武侠", Style: "写实", AspectRatio: "16:9"}
	if err := ps.db.Create(&project).Error; err != nil {
		t.Fatal(err)
	}
	scene := models.Scene{ProjectID: project.ID, Title: "客栈对峙", Content: "林青推门入店，赵武拔刀，两人对峙。", ImageEngine: engine, StoryboardVideoRole: role, StoryboardVideoTime: at, Duration: 7}
	if err := ps.db.Create(&scene).Error; err != nil {
		t.Fatal(err)
	}
	for _, shot := range storyboardRoleShots() {
		shot.SceneID = scene.ID
		if err := ps.db.Create(&shot).Error; err != nil {
			t.Fatal(err)
		}
	}
	return scene
}

func TestRedesignH3StoryboardPromptUsesSelectedFrameRole(t *testing.T) {
	for _, tc := range []struct {
		role      string
		want      []string
		forbidden []string
	}{
		{"start", []string{"分镜图用途（决定定格哪一刻，必须遵守）：起始帧", "林青站在门外"}, []string{"林青后退半步按住剑柄", "赵武拔刀相向"}},
		{"end", []string{"分镜图用途（决定定格哪一刻，必须遵守）：结束帧", "林青后退半步按住剑柄", "不回到开场姿势"}, []string{"林青站在门外", "静态开场关键帧"}},
		{"keyframe", []string{"分镜图用途（决定定格哪一刻，必须遵守）：关键帧", "不默认画开场姿势", "赵武拔刀相向", "两人对峙"}, []string{"静态开场关键帧只定格镜头1"}},
	} {
		ps := newTestProjectService(t)
		provider := &captureTextProvider{response: "[Shot 1] 中景固定平视，林青位于画面左侧，赵武位于画面右侧，暖色侧光。"}
		ps.textProvider = provider
		scene := storyboardRoleScene(t, ps, ImageEngineMiniMaxH3, tc.role, nil)
		if _, err := ps.RedesignSceneImagePrompt(&scene); err != nil {
			t.Fatalf("%s: %v", tc.role, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(provider.user, want) {
				t.Fatalf("%s: request missing %q:\n%s", tc.role, want, provider.user)
			}
		}
		for _, forbidden := range tc.forbidden {
			if strings.Contains(provider.user, forbidden) {
				t.Fatalf("%s: request carried %q:\n%s", tc.role, forbidden, provider.user)
			}
		}
	}
}

func TestRedesignQwenStoryboardPromptUsesSelectedFrameRole(t *testing.T) {
	ps := newTestProjectService(t)
	provider := &captureTextProvider{response: `{"rewritten_prompt":"写实武侠画面中，林青位于画面左侧后退半步，右手按住剑柄，赵武位于画面右侧，刀尖指向林青，暖色侧光，中景平视构图。","wh_ratio":"16:9","ratio_follow":""}`}
	ps.textProvider = provider
	scene := storyboardRoleScene(t, ps, ImageEngineQwen21, "end", nil)
	if _, err := ps.RedesignSceneImagePrompt(&scene); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"输出一个静止结束帧的最终画面描述", "林青按剑", "定格时可见状态：林青后退半步按住剑柄"} {
		if !strings.Contains(provider.user, want) {
			t.Fatalf("Qwen end-frame request missing %q:\n%s", want, provider.user)
		}
	}
	for _, forbidden := range []string{"输出一个静止首帧", "林青在门口", "林青站在门外"} {
		if strings.Contains(provider.user, forbidden) {
			t.Fatalf("Qwen end-frame request still carries opening fact %q:\n%s", forbidden, provider.user)
		}
	}
	if strings.Contains(provider.system, "opening-keyframe") {
		t.Fatalf("Qwen contract still forces the opening keyframe: %s", provider.system)
	}
}

func TestQwenBindingHeaderFollowsRoleAndStaysIdempotent(t *testing.T) {
	refs := []string{"- <Picture 1>：角色「林青」四视图", "- <Picture 2>：角色「赵武」四视图"}
	body := "林青位于画面左侧，赵武位于画面右侧，暖色侧光。"
	end := ensureQwenSceneReferenceBindingsAs(body, refs, qwenSceneBindingHeaderFor("end"))
	if !strings.HasPrefix(end, "静止剧情结束帧。参考绑定：") {
		t.Fatalf("end header missing: %s", end)
	}
	// A prompt bound under one role and rebound under another keeps one header.
	rebound := ensureQwenSceneReferenceBindingsAs(end, refs, qwenSceneBindingHeaderFor("keyframe"))
	if strings.Count(rebound, "参考绑定：") != 1 || !strings.HasPrefix(rebound, "静止剧情关键帧。参考绑定：") {
		t.Fatalf("role change stacked headers: %s", rebound)
	}
	if ensureQwenSceneReferenceBindingsAs(rebound, refs, qwenSceneBindingHeaderFor("keyframe")) != rebound {
		t.Fatal("rebinding under the same role is not idempotent")
	}
	if err := validateQwenScenePrompt(rebound, len(refs)); err != nil {
		t.Fatalf("role header fails the gate: %v", err)
	}
}

func TestBuildSceneImagePromptLabelsDirectorFrameByRole(t *testing.T) {
	ps := newTestProjectService(t)
	scene := storyboardRoleScene(t, ps, ImageEngineMiniMaxH3, "end", nil)
	prompt := ps.buildSceneImagePrompt(&scene)
	if !strings.Contains(prompt, "【已审核导演分镜结束帧】") || !strings.Contains(prompt, "林青后退半步按住剑柄") {
		t.Fatalf("end frame director block missing: %s", prompt)
	}
	if strings.Contains(prompt, "开场关键帧") || strings.Contains(prompt, "林青站在门外") {
		t.Fatalf("end frame still appends the opening: %s", prompt)
	}
}
