package service

import (
	"strings"
	"testing"

	"comfyui-console/internal/models"
)

func TestH3StoryboardBodyKeepsPictureBindingsInChinese(t *testing.T) {
	lines := []string{
		"- <Picture 1>：角色「三毛」四视图",
		"- <Picture 2>：道具「砍刀」参考图",
		"- <Picture 3>：场景「大铁桥商业街」参考图",
	}
	sc := &models.Scene{ImagePrompt: "[Shot 1] 摄影机位于大铁桥商业街街口，三毛右手握住砍刀高举过肩。"}
	sc.ImagePrompt = useSubjectTags(sc.ImagePrompt, lines)
	prompt := buildH3StoryboardPrompt(sc, &models.Project{}, lines)
	detail := h3PromptSection(prompt, "detailed_description:")
	for _, english := range []string{"the environment established by", "the prop shown in", "the full-frame environment", "the prop matching"} {
		if strings.Contains(detail, english) {
			t.Fatalf("Chinese storyboard body kept English binding %q: %s", english, detail)
		}
	}
	for _, want := range []string{"<Picture 3> 所示环境", "<Picture 2> 中的道具", "<Subject 1>"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("storyboard body missing %q: %s", want, detail)
		}
	}
	if err := validateH3StoryboardPrompt(prompt, lines); err != nil {
		t.Fatalf("localized storyboard rejected: %v", err)
	}
}

func TestLocalizeH3StoryboardPictureBindingsLeavesEnglishBodiesAlone(t *testing.T) {
	english := "<Subject 1> grips the prop shown in <Picture 3> beside the environment established by <Picture 2>."
	if got := localizeH3StoryboardPictureBindings(english); got != english {
		t.Fatalf("English body was rewritten: %s", got)
	}
}

func TestH3StoryboardSkipsStyleLineWhenBodyAlreadyNamesStyle(t *testing.T) {
	lines := []string{"- <Picture 1>：角色「三毛」四视图"}
	sc := &models.Scene{ImagePrompt: "[Shot 1] 真人写实电影化的固定中景，三毛站在街口。"}
	detail := h3PromptSection(buildH3StoryboardPrompt(sc, &models.Project{Style: "真人写实"}, lines), "detailed_description:")
	if strings.Count(detail, "真人写实") != 1 || strings.Contains(detail, "视觉风格：") {
		t.Fatalf("style repeated in storyboard body: %s", detail)
	}
	sc.ImagePrompt = "[Shot 1] 固定中景，三毛站在街口。"
	detail = h3PromptSection(buildH3StoryboardPrompt(sc, &models.Project{Style: "真人写实"}, lines), "detailed_description:")
	if strings.Count(detail, "视觉风格：真人写实") != 1 {
		t.Fatalf("missing style line was not appended: %s", detail)
	}
}
