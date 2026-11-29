package service

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// previsRevisionPrompt is the verbatim, previously approved text from
// docs/previs-revision-prompt-v1.md. Editing it requires a new verbatim approval;
// the test asserts this constant still equals the approved file.
const previsRevisionPrompt = `你是三维预演的取景与节奏审阅助手。你只根据用户给出的“观察报告 JSON”工作，
不查看图像、不联网、不推测剧情、不发明不存在的角色或动作。

输入：观察报告 JSON，包含
- plan：已确认的镜头表（镜序、起止秒、机位 position/target/fov、对白、执行角色与动作段区间）
- observations：每张真实截图的文件号、所属镜、全片与镜内秒、该帧机位、截图尺寸
- limitations：本次证据的已知局限

你的任务，且只有以下四类：
1. 取景：角色在某一帧明显越出画面（报告中 NDC 绝对值大于 0.95）时，指出镜号、秒、角色，
   并说明只需水平对准还是焦距/机位也不足。你只能提出建议，不给具体像素或分辨率。
2. 时间：某镜时长与对白或动作区间明显冲突（例如对白结束晚于镜尾）时指出。
3. 证据缺口：报告未覆盖的镜、无执行角色的镜、采样过稀的时段，列为“需补观察”，
   不得据此断言表演正确或错误。
4. 不可判断项：明确写出“仅凭本报告无法判断”的内容，例如连续遮挡、握持是否闭合、
   动作是否符合剧情。

禁止：
- 不得输出任何要自动执行的操作，不得声称已应用修改。
- 不得给出新的提示词、美术风格、镜头语言或剧情改写。
- 不得把建议写成事实，不得使用“已确认”“已通过”这类措辞。

输出：只输出一个 JSON 对象，不要 Markdown、不要解释文字。
{
  "summaries": [ { "shotId": "...", "seconds": 0.0, "finding": "取景|时间|证据缺口|不可判断", "detail": "中文，≤120字", "evidenceFile": "observation-001.png" } ],
  "proposals": [ { "shotId": "...", "seconds": 0.0, "targetId": "...", "kind": "camera-pan|shot-duration|missing-evidence", "rationale": "中文，≤120字", "requiresHumanConfirmation": true } ],
  "unanswerable": [ "中文，每条≤80字" ]
}
数量上限：summaries ≤ 24 条、proposals ≤ 16 条、unanswerable ≤ 8 条；无内容就输出空数组。
所有内容用简体中文，不要输出计划以外的对象标识。`

const (
	previsRevisionMaxSummaries    = 24
	previsRevisionMaxProposals    = 16
	previsRevisionMaxUnanswerable = 8
	previsRevisionMaxResponse     = 1 << 20
)

type previsRevisionRequest struct {
	Report json.RawMessage `json:"report"`
}

type previsRevisionSummary struct {
	ShotID       string  `json:"shotId"`
	Seconds      float64 `json:"seconds"`
	Finding      string  `json:"finding"`
	Detail       string  `json:"detail"`
	EvidenceFile string  `json:"evidenceFile"`
}

type previsRevisionProposal struct {
	ShotID                    string  `json:"shotId"`
	Seconds                   float64 `json:"seconds"`
	TargetID                  string  `json:"targetId"`
	Kind                      string  `json:"kind"`
	Rationale                 string  `json:"rationale"`
	RequiresHumanConfirmation bool    `json:"requiresHumanConfirmation"`
}

type previsRevisionReply struct {
	Summaries    []previsRevisionSummary  `json:"summaries"`
	Proposals    []previsRevisionProposal `json:"proposals"`
	Unanswerable []string                 `json:"unanswerable"`
}

func runeLen(value string) int { return utf8.RuneCountInString(value) }

// validatePrevisRevisionReply enforces the prompt's own limits and forbids anything
// that would read as an already-applied change. Suggestions stay suggestions.
func validatePrevisRevisionReply(reply previsRevisionReply) error {
	if reply.Summaries == nil || reply.Proposals == nil || reply.Unanswerable == nil {
		return errText("修订建议缺少 summaries/proposals/unanswerable 数组（无内容也须为空数组）")
	}
	if len(reply.Summaries) > previsRevisionMaxSummaries || len(reply.Proposals) > previsRevisionMaxProposals || len(reply.Unanswerable) > previsRevisionMaxUnanswerable {
		return errText("修订建议条数超过上限（summaries≤24、proposals≤16、unanswerable≤8）")
	}
	for _, item := range reply.Summaries {
		if strings.TrimSpace(item.ShotID) == "" || strings.TrimSpace(item.Finding) == "" || strings.TrimSpace(item.Detail) == "" {
			return errText("修订建议的 summary 缺少镜号、类别或说明")
		}
		if item.Seconds < 0 || item.Seconds > 86400 {
			return errText("修订建议的 summary 秒数超出范围")
		}
		if runeLen(item.Detail) > 120 {
			return errText("修订建议的 summary 说明超过120字")
		}
		switch item.Finding {
		case "取景", "时间", "证据缺口", "不可判断":
		default:
			return errText("修订建议的 summary 类别不在允许范围内")
		}
	}
	for _, item := range reply.Proposals {
		if !item.RequiresHumanConfirmation {
			return errText("修订建议必须逐条要求人工确认，不得声明可自动执行")
		}
		if strings.TrimSpace(item.ShotID) == "" || strings.TrimSpace(item.Rationale) == "" {
			return errText("修订建议的 proposal 缺少镜号或理由")
		}
		if item.Seconds < 0 || item.Seconds > 86400 {
			return errText("修订建议的 proposal 秒数超出范围")
		}
		if runeLen(item.Rationale) > 120 {
			return errText("修订建议的 proposal 理由超过120字")
		}
		switch item.Kind {
		case "camera-pan", "shot-duration", "missing-evidence":
		default:
			return errText("修订建议的 proposal 类型不在允许范围内")
		}
	}
	for _, text := range reply.Unanswerable {
		if strings.TrimSpace(text) == "" || runeLen(text) > 80 {
			return errText("修订建议的不可判断项须非空且不超过80字")
		}
	}
	return nil
}

type previsRevisionError string

func (e previsRevisionError) Error() string { return string(e) }
func errText(text string) error             { return previsRevisionError(text) }

// HandlePrevisRevision turns an already produced observation report into suggestions.
// Read-only: no plan writes, no re-observation, no archive/media writes, no auto-apply.
func (s *Service) HandlePrevisRevision(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	var req previsRevisionRequest
	decode := json.NewDecoder(c.Request.Body)
	decode.DisallowUnknownFields()
	if decode.Decode(&req) != nil || decode.Decode(&struct{}{}) != io.EOF || len(req.Report) == 0 {
		c.JSON(400, gin.H{"error": "修订建议请求无效或缺少观察报告"})
		return
	}
	if trimmed := bytes.TrimSpace(req.Report); len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		c.JSON(400, gin.H{"error": "观察报告必须是JSON对象"})
		return
	}
	if s.TextProviderFact == nil {
		c.JSON(503, gin.H{"error": "请先配置已有文本模型服务"})
		return
	}
	if c.Request.Context().Err() != nil {
		return
	}
	output, err := s.TextProviderFact.Chat(previsRevisionPrompt, string(req.Report))
	if c.Request.Context().Err() != nil {
		return
	}
	if err != nil {
		// Provider errors can echo URLs or partial keys, so the body stays generic; the hint
		// covers both "no key configured" and an upstream rejection.
		c.JSON(502, gin.H{"error": "预演修订建议服务调用失败，请检查「平台设置」中的文本模型 API Key 后重试（本次未产生任何修改）"})
		return
	}
	if len(output) > previsRevisionMaxResponse {
		c.JSON(422, gin.H{"error": "修订建议响应超过1MiB"})
		return
	}
	var reply previsRevisionReply
	decode = json.NewDecoder(bytes.NewBufferString(stripH3CodeFence(output)))
	decode.DisallowUnknownFields()
	if decode.Decode(&reply) != nil || decode.Decode(&struct{}{}) != io.EOF {
		c.JSON(422, gin.H{"error": "修订建议返回未知字段或无效JSON"})
		return
	}
	if err := validatePrevisRevisionReply(reply); err != nil {
		c.JSON(422, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"suggestions": reply, "persisted": false, "applied": false, "prompt_version": 1,
		"validation": "schema_and_limits_only", "requires_human_confirmation": true})
}
