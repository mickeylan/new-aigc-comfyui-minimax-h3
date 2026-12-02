package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"comfyui-console/internal/models"
)

// SolarRenderer（Enderfga/SolarRenderer）：H3 Ref2VA + 控制/四步 LoRA，把 3D 结构视频渲染成成片。
// 结构视频是 <Video 1>，首帧是 <Video 2>；定义与保留句必须逐字使用其训练时的句子
// （skills/solarrenderer-caption/conditions.py），所以这里确定性写入，不交给模型改写。
const h3SolarRendererTemplate = "minimax_h3_solarrenderer"

const (
	solarRendererFPS = 24
	// SolarRendererModel 的静音音轨只覆盖 170 帧；17k+5 网格上不超过它的最大值是 158（训练长度）。
	solarRendererMaxFrames = 158
	solarRendererMinFrames = 22
)

type solarRendererCondition struct{ what, kept string }

// 训练用的 scene_graybox 原句：多人、未贴图的灰模，最接近 Studio 的白模导出。
var solarRendererGraybox = solarRendererCondition{
	what: "an untextured grey block-out of the scene, rendered from the same camera as the target video, giving the layout, the large geometry, the characters' bodies, their motion and the camera of every frame",
	kept: "(frame-by-frame layout, geometry, motion and camera): attribute_transfer - the layout, large shapes, character bodies, motion and camera are followed exactly; small objects, materials, colours and lighting are not given by {v} and are the target video's own; the grey look of {v} is not shown",
}

// solarRendererCustomCondition 对应 conditions.py 的 custom_condition：训练外的结构用同一句式描述。
func solarRendererCustomCondition(looksLike, notShown string) solarRendererCondition {
	return solarRendererCondition{
		what: looksLike + ", from the same camera as the target video",
		kept: "(frame-by-frame layout, shapes, character poses and motion, camera): attribute_transfer - the layout, shapes, poses, motion and camera are followed exactly; materials, colours and lighting are not given by {v} and are the target video's own; " + notShown + " of {v} is not shown",
	}
}

// solarRendererConditionForMode 按 Studio 导出清单的 mode 选句子。没有清单的旧白模序列按灰模处理。
// Studio 深度是近黑远白，与训练的 near_depth（近灰远黑）相反，不能冒用那句。
func solarRendererConditionForMode(mode string) solarRendererCondition {
	switch mode {
	case "depth":
		return solarRendererCustomCondition("a greyscale depth rendering of the scene from the 3D editor, near surfaces dark and far surfaces light", "the greyscale depth shading")
	case "normal":
		return solarRendererCustomCondition("a surface-normal rendering of the scene from the 3D editor, every surface coloured by the direction it faces", "the normal-map colours")
	case "viewport":
		return solarRendererCustomCondition("a plain preview rendering of the scene from the 3D editor, with simple untextured characters and set pieces", "the plain preview shading")
	default:
		return solarRendererGraybox
	}
}

// solarRendererVideoSize 训练分辨率只有 1344×768 与 768×1344；方形画幅保持同等像素量级。
func solarRendererVideoSize(aspect string) (int, int) {
	switch aspect {
	case "9:16":
		return 768, 1344
	case "1:1":
		return 1024, 1024
	default:
		return 1344, 768
	}
}

// solarRendererFrameCount 与 RenderWorkflow 相同：时长×24 向上对齐到 17k+5。
func solarRendererFrameCount(duration float64) int {
	length := int(duration*solarRendererFPS + 0.5)
	if length < 5 {
		length = 5
	}
	for length%17 != 5 {
		length++
	}
	return length
}

type solarRendererStructure struct {
	Mode       string
	FPS        int
	FrameCount int
	Known      bool
}

// solarRendererStructureInfo 读结构视频在素材库登记的派生清单（Studio 逐镜 WebM）。旧视频没有清单，Known=false。
func (s *ProjectService) solarRendererStructureInfo(files map[string][]FileMeta) solarRendererStructure {
	refs := files["ref_videos"]
	if len(refs) == 0 || !s.db.Migrator().HasTable(&models.Material{}) {
		return solarRendererStructure{}
	}
	var material models.Material
	if err := s.db.Where("path = ? AND type = ?", refs[0].TaskID+"/"+refs[0].Name, "video").Order("id DESC").Limit(1).Find(&material).Error; err != nil || material.ID == 0 {
		return solarRendererStructure{}
	}
	manifest, err := validateMaterialDerivation(material.DerivationManifest, "video")
	if err != nil || manifest == "" {
		return solarRendererStructure{}
	}
	var doc struct {
		Mode       string `json:"mode"`
		FPS        int    `json:"fps"`
		FrameCount int    `json:"frameCount"`
	}
	if json.Unmarshal([]byte(manifest), &doc) != nil {
		return solarRendererStructure{}
	}
	return solarRendererStructure{Mode: doc.Mode, FPS: doc.FPS, FrameCount: doc.FrameCount, Known: true}
}

// validateSolarRendererInputs 只拦节点必然报错或必然悄悄截短的情况，不按配置的时长上限拦截。
func validateSolarRendererInputs(order int, length int, structure solarRendererStructure) error {
	if length > solarRendererMaxFrames {
		return fmt.Errorf("场景 %d 时长需要 %d 帧，SolarRenderer 四步流程最多 %d 帧（24fps 约 6.6 秒，节点的静音音轨只覆盖 170 帧）；请缩短场景或拆成多段", order, length, solarRendererMaxFrames)
	}
	if !structure.Known {
		return nil
	}
	if structure.FPS != solarRendererFPS {
		return fmt.Errorf("场景 %d 的 3D 结构视频是 %dfps，SolarRenderer 需要逐帧对齐的 24fps 结构视频；请在 3D 编辑器选 24fps 重新导出", order, structure.FPS)
	}
	if structure.FrameCount < length {
		return fmt.Errorf("场景 %d 的 3D 结构视频只有 %d 帧，不够本场景需要的 %d 帧（不足部分会被节点直接截掉）；请导出更长的结构视频或缩短场景", order, structure.FrameCount, length)
	}
	return nil
}

var (
	solarRendererPictureSentence = regexp.MustCompile(`[^.。!?！？\n\[\]]*<Picture\s+[0-9]+>[^.。!?！？\n]*[.。!?！？]?`)
	solarRendererSubjectTag      = regexp.MustCompile(`<Subject\s+([0-9]+)>`)
	solarRendererSpeakerID       = regexp.MustCompile(`\s*\(S[0-9]+\)`)
	solarRendererShot1           = regexp.MustCompile(`\[Shot 1\]\s*`)
)

func isSolarRendererPrompt(prompt string) bool {
	return strings.Contains(prompt, "<Video 2> is the first frame of [Shot 1], held still.")
}

// buildSolarRendererPrompt 把场景已有的（已审核的）H3 提示词改写成 SolarRenderer 六段格式。
// 这个模板没有参考图通路，也只出静音画面：<Picture N> 句子删除，<Subject N> 换回角色名，
// 台词与声音段不写；外观只来自首帧，所以这里不添加任何视觉细节。已是该格式的提示词原样返回。
func buildSolarRendererPrompt(source string, condition solarRendererCondition, referenceLines []string, dubs []models.Dialogue) string {
	source = strings.TrimSpace(source)
	if isSolarRendererPrompt(source) {
		return source
	}
	body := h3PromptSection(source, "detailed_description:")
	if body == "" {
		body = h3IntegratedDescription(source)
	}
	if body == "" {
		body = normalizeVideoActionPrompt(source)
	}
	body = stripStructuredDialogueFromAction(body, dubs)
	body = dialogueBlockRE.ReplaceAllString(body, "")
	body = solarRendererPictureSentence.ReplaceAllString(body, "")
	body = solarRendererSubjectTag.ReplaceAllStringFunc(body, func(tag string) string {
		m := solarRendererSubjectTag.FindStringSubmatch(tag)
		var n int
		fmt.Sscan(m[1], &n)
		if n >= 1 && n <= len(referenceLines) {
			if name := storyboardCharacterReferenceName(referenceLines[n-1]); name != "" {
				return "「" + name + "」"
			}
		}
		return "the character"
	})
	body = solarRendererSpeakerID.ReplaceAllString(body, "")
	body = strings.NewReplacer("<scenetrans>", "", "<cutoff>", "").Replace(body)
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}
	body = strings.TrimSpace(strings.Join(lines, "\n"))
	// 与 conditions.py assemble 相同：开场镜从首帧开始。
	const opening = "[Shot 1] The shot begins from <Video 2>. "
	if loc := solarRendererShot1.FindStringIndex(body); loc != nil {
		body = body[:loc[0]] + opening + body[loc[1]:]
	} else {
		body = opening + body
	}
	body = strings.TrimSpace(body)
	kept := strings.ReplaceAll(condition.kept, "{v}", "<Video 1>")
	return "subject_definitions:\n" +
		"<Video 1> is " + condition.what + ".\n" +
		"<Video 2> is the first frame of [Shot 1], held still.\n\n" +
		"summary:\n[keyframe completion + reference generation] The target video begins from <Video 2> and follows the frame-by-frame structure and motion of <Video 1>.\n\n" +
		"retention_analysis:\n" +
		"<Video 1> " + kept + ".\n" +
		"<Video 2> ([Shot 1] first frame): fully_preserved - the composition, subjects, materials, colours and lighting of <Video 2> are the target video's first frame.\n\n" +
		"detailed_description:\n" + body + "\n\n" +
		"overall_soundscape:\nN/A\n\nnon_diegetic_music:\nN/A"
}
