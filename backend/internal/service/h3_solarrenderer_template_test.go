package service

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestH3SolarRendererTemplateRendersOfficialGraph 守住 SolarRenderer 模板与官方工作流同构：
// 结构视频 → GetVideoComponents → Conditioning.structure，首帧进 first_frame，
// 两个 LoRA 串联、四步 lcm、seed/length/尺寸全部来自任务参数。
func TestH3SolarRendererTemplateRendersOfficialGraph(t *testing.T) {
	tpl := loadTemplateForTest(t, "minimax_h3_solarrenderer.json")
	if !isVideoTemplateCode(tpl.Code) {
		t.Fatalf("%s must be classified as a video template", tpl.Code)
	}
	params := map[string]any{"prompt": "p", "_task_id": "task-s", "width": 1344, "height": 768, "duration": 6.6, "fps": 24.0, "seed": 7}
	files := map[string][]FileMeta{
		"first_frame": {{TaskID: "1", Name: "start.png"}},
		"ref_videos":  {{TaskID: "materials", Name: "studio-shots-a.webm"}},
	}
	if err := normalizeTemplateFiles(&tpl, params, files); err != nil {
		t.Fatal(err)
	}
	rendered, err := (&TaskService{}).RenderWorkflow(&tpl, params)
	if err != nil {
		t.Fatal(err)
	}
	inputsOf := func(id string) map[string]any {
		node, ok := rendered[id].(map[string]any)
		if !ok {
			t.Fatalf("node %s missing: %v", id, keysOf(rendered))
		}
		return node["inputs"].(map[string]any)
	}
	linked := func(id, key, from string) {
		link, _ := inputsOf(id)[key].([]any)
		if len(link) != 2 || link[0] != from {
			t.Fatalf("node %s.%s = %v, want link from %s", id, key, inputsOf(id)[key], from)
		}
	}
	if got := inputsOf("7")["file"]; got != "materials/studio-shots-a.webm" {
		t.Fatalf("structure video file = %v", got)
	}
	if got := inputsOf("9")["image"]; got != "1/start.png" {
		t.Fatalf("first frame file = %v", got)
	}
	linked("8", "video", "7")
	linked("10", "structure", "8")
	linked("10", "first_frame", "9")
	linked("2", "model", "1")
	linked("3", "model", "2")
	linked("21", "model", "3")
	linked("4", "model", "21")
	linked("14", "model", "4")
	linked("15", "latent_image", "10")
	linked("16", "av_latent", "15")
	linked("18", "samples", "16")
	if !strings.Contains(inputsOf("2")["lora_name"].(string), "solarrenderer_4step_lora") || !strings.Contains(inputsOf("3")["lora_name"].(string), "solarrenderer_control_lora") {
		t.Fatalf("LoRA chain must be 4step then control: %v / %v", inputsOf("2")["lora_name"], inputsOf("3")["lora_name"])
	}
	if inputsOf("11")["sampler_name"] != "lcm" || inputsOf("12")["steps"] != float64(4) {
		t.Fatalf("sampler must be lcm with 4 SolarRenderer sigmas: %v %v", inputsOf("11"), inputsOf("12"))
	}
	cond := inputsOf("10")
	// 6.6s × 24fps = 158.4 → 17k+5 网格上的 158 正好是训练长度。
	if cond["length"] != "158" || cond["width"] != "1344" || cond["height"] != "768" || cond["prompt"] != "p" {
		t.Fatalf("conditioning params = %v", cond)
	}
	if inputsOf("4")["seed"] != "7" || inputsOf("13")["noise_seed"] != "7" {
		t.Fatalf("seed must reach both the held soundtrack and the noise: %v %v", inputsOf("4"), inputsOf("13"))
	}
	if inputsOf("19")["filename_prefix"] != "minimax/task-s" {
		t.Fatalf("output prefix = %v", inputsOf("19")["filename_prefix"])
	}
	raw, _ := json.Marshal(rendered)
	if strings.Contains(string(raw), "{{") {
		t.Fatalf("unresolved placeholder: %s", raw)
	}
}
