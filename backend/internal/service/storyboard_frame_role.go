package service

import (
	"fmt"
	"strings"

	"comfyui-console/internal/models"
)

// storyboardFrame is the Scene moment a storyboard image freezes. It follows the
// storyboard's video role so the image agrees with how the video later uses it:
// a start frame is the 0-second state, an end frame the final state, and a
// keyframe an important moment rather than the opening.
type storyboardFrame struct {
	Role  string
	Label string
	// Shot indexes the director Shot that owns the moment; -1 leaves the choice
	// among the Shots to the prompt designer.
	Shot  int
	Brief string
}

func resolveStoryboardFrame(sc *models.Scene, shots []models.Shot) storyboardFrame {
	frame := storyboardFrame{Role: storyboardVideoRole(sc), Shot: -1}
	switch frame.Role {
	case "start":
		frame.Label = "起始帧"
		frame.Brief = "本分镜图用作视频起始帧（0秒开始画面）：只定格本场开始那一刻的表演状态，不提前表现之后的动作或结果。"
		if len(shots) > 0 {
			frame.Shot = 0
		}
	case "end":
		frame.Label = "结束帧"
		frame.Brief = "本分镜图用作视频结束帧：只定格本场结束时的最终状态，人物位置、姿态、道具归属与环境变化都已完成，不回到开场姿势；上一场继承状态只说明本场开始时的情况。"
		if len(shots) > 0 {
			frame.Shot = len(shots) - 1
		}
	case "none":
		frame.Label = "分镜图"
		frame.Brief = "本分镜图不用于视频：选择本场最有叙事信息量的一个瞬间定格。"
		if len(shots) == 1 {
			frame.Shot = 0
		}
	default:
		frame.Label = "关键帧"
		if sc != nil && sc.StoryboardVideoTime != nil {
			frame.Brief = fmt.Sprintf("本分镜图用作视频约%.2f秒处的关键帧：只定格该时刻的表演瞬间，不默认画开场，也不提前表现之后的结果。", *sc.StoryboardVideoTime)
			frame.Shot = shotIndexAt(shots, *sc.StoryboardVideoTime)
		} else {
			frame.Brief = "本分镜图用作视频关键帧（时间未指定）：选择本场最能代表剧情的一个重要瞬间定格，例如冲突、转折或高潮，不默认画开场姿势，也不画成全部结束后的结果。"
			if len(shots) == 1 {
				frame.Shot = 0
			}
		}
	}
	return frame
}

// shotIndexAt finds the Shot whose running duration covers at. Times past the
// planned total land on the last Shot; without durations the moment stays open.
func shotIndexAt(shots []models.Shot, at float64) int {
	elapsed := 0.0
	for i, shot := range shots {
		if shot.Duration > 0 {
			elapsed += shot.Duration
		}
		if at < elapsed {
			return i
		}
	}
	if elapsed <= 0 {
		return -1
	}
	return len(shots) - 1
}

// storyboardShotFacts lists one Shot's reviewed facts. Only the state matching
// the frame's role is offered, so an end frame is not pulled back to the Shot's
// starting pose.
func storyboardShotFacts(frame storyboardFrame, shot models.Shot) string {
	type field struct{ label, value string }
	fields := []field{{"画面内容", shot.Description}, {"景别", shot.ShotType}, {"机位", shot.CameraAngle}, {"主要视觉焦点", shot.FocusSubject}, {"人物调度", shot.Blocking}}
	switch frame.Role {
	case "start":
		fields = append(fields, field{"可见触发前状态", shot.StartState})
	case "end":
		fields = append(fields, field{"结束时可见状态", shot.EndState})
	default:
		fields = append(fields, field{"镜头起点", shot.StartState}, field{"镜头终点（定格瞬间可在起点与终点之间）", shot.EndState})
	}
	fields = append(fields, field{"视线", shot.EyeLine}, field{"演员姿态与表情", shot.Performance}, field{"构图", shot.PromptCamera}, field{"光线", shot.PromptLighting})
	parts := []string{fmt.Sprintf("镜头%d", shot.Order)}
	for _, f := range fields {
		if value := strings.TrimSpace(f.value); value != "" {
			parts = append(parts, f.label+"："+value)
		}
	}
	return strings.Join(parts, "；")
}

// storyboardDirectorFacts returns the reviewed Shot facts for the frame. An open
// moment lists every Shot as a candidate only when a designer will choose; a
// submit-time append must not pile up Shots that contradict the designed frame.
func storyboardDirectorFacts(frame storyboardFrame, shots []models.Shot, allowChoice bool) string {
	if frame.Shot >= 0 && frame.Shot < len(shots) {
		return fmt.Sprintf("只定格镜头%d内的一个静止瞬间，不表现切镜或镜头运动；", shots[frame.Shot].Order) + storyboardShotFacts(frame, shots[frame.Shot])
	}
	if !allowChoice || len(shots) == 0 {
		return ""
	}
	lines := []string{"候选镜头如下，只选其中一个镜头内的一个静止瞬间，不表现切镜或镜头运动："}
	for _, shot := range shots {
		lines = append(lines, "- "+storyboardShotFacts(frame, shot))
	}
	return strings.Join(lines, "\n")
}

func (s *ProjectService) sceneStoryboardFrame(sc *models.Scene) (storyboardFrame, []models.Shot) {
	shots, err := s.currentSceneDirectorShots(sc)
	if err != nil {
		shots = nil
	}
	return resolveStoryboardFrame(sc, shots), shots
}

// sceneStoryboardDirectorContext is the reviewed director block appended to a
// storyboard image prompt when no designer is in the loop. It is empty when the
// frame's Shot is not determined.
func (s *ProjectService) sceneStoryboardDirectorContext(sc *models.Scene) (heading, body string) {
	frame, shots := s.sceneStoryboardFrame(sc)
	facts := storyboardDirectorFacts(frame, shots, false)
	if facts == "" {
		return "", ""
	}
	return "【已审核导演分镜" + frame.Label + "】", frame.Brief + facts
}
