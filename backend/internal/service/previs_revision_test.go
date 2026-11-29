package service

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type revisionProvider struct {
	response string
	failure  error
	calls    int
	system   string
	user     string
}

func (p *revisionProvider) Name() string                      { return "revision" }
func (p *revisionProvider) HealthCheck(context.Context) error { return nil }
func (p *revisionProvider) Chat(system, user string) (string, error) {
	p.calls++
	p.system, p.user = system, user
	if p.failure != nil {
		return "", p.failure
	}
	return p.response, nil
}

func revisionService(t *testing.T, provider TextProvider) *Service {
	t.Helper()
	s := &Service{}
	useExecutionProvider(t, s, provider)
	return s
}

func previsRevisionHTTP(s *Service, raw string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/suggest", s.HandlePrevisRevision)
	request := httptest.NewRequest("POST", "/suggest", bytes.NewReader([]byte(raw)))
	request.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, request)
	return w
}

const revisionReport = `{"report":{"plan":{"shots":[]},"observations":[],"limitations":["未覆盖第3镜"]}}`

const validRevisionReply = `{"summaries":[{"shotId":"s1","seconds":1.5,"finding":"取景","detail":"角色越出画面右侧","evidenceFile":"observation-001.png"}],` +
	`"proposals":[{"shotId":"s1","seconds":1.5,"targetId":"a","kind":"camera-pan","rationale":"水平对准即可","requiresHumanConfirmation":true}],` +
	`"unanswerable":["仅凭本报告无法判断握持是否闭合"]}`

func TestPrevisRevisionUsesApprovedPromptVerbatim(t *testing.T) {
	approved, err := os.ReadFile("../../../docs/previs-revision-prompt-v1.md")
	if err != nil {
		t.Skip("approved prompt file unavailable")
	}
	text := string(approved)
	start := strings.Index(text, "```text\n")
	end := strings.Index(text[start+8:], "```")
	if start < 0 || end < 0 {
		t.Fatal("approved prompt block missing")
	}
	verbatim := strings.TrimRight(text[start+8:start+8+end], "\n")
	if previsRevisionPrompt != verbatim {
		t.Fatal("previsRevisionPrompt drifted from the approved verbatim text; re-approval required")
	}
}

func TestPrevisRevisionReturnsSuggestionsWithoutApplying(t *testing.T) {
	provider := &revisionProvider{response: validRevisionReply}
	s := revisionService(t, provider)
	w := previsRevisionHTTP(s, revisionReport)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var reply struct {
		Suggestions struct {
			Summaries    []previsRevisionSummary  `json:"summaries"`
			Proposals    []previsRevisionProposal `json:"proposals"`
			Unanswerable []string                 `json:"unanswerable"`
		} `json:"suggestions"`
		Persisted                 bool   `json:"persisted"`
		Applied                   bool   `json:"applied"`
		PromptVersion             int    `json:"prompt_version"`
		Validation                string `json:"validation"`
		RequiresHumanConfirmation bool   `json:"requires_human_confirmation"`
	}
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil {
		t.Fatal("invalid json")
	}
	if reply.Persisted || reply.Applied || reply.PromptVersion != 1 || reply.Validation != "schema_and_limits_only" || !reply.RequiresHumanConfirmation {
		t.Fatalf("unexpected envelope %+v", reply)
	}
	if len(reply.Suggestions.Proposals) != 1 || reply.Suggestions.Proposals[0].Kind != "camera-pan" || !reply.Suggestions.Proposals[0].RequiresHumanConfirmation {
		t.Fatal("proposal not returned as a suggestion")
	}
	if provider.calls != 1 || !strings.Contains(provider.user, "observations") || !strings.Contains(provider.system, "三维预演的取景与节奏审阅助手") {
		t.Fatal("provider did not receive the approved prompt and the report")
	}
}

func TestPrevisRevisionRejectsInvalidInput(t *testing.T) {
	provider := &revisionProvider{response: validRevisionReply}
	s := revisionService(t, provider)
	cases := []struct{ name, body, want string }{
		{"array report", `{"report":[]}`, "观察报告必须是JSON对象"},
		{"missing report", `{}`, "修订建议请求无效或缺少观察报告"},
		{"unknown field", `{"report":{},"extra":1}`, "修订建议请求无效或缺少观察报告"},
		{"trailing garbage", revisionReport + `x`, "修订建议请求无效或缺少观察报告"},
	}
	for _, item := range cases {
		w := previsRevisionHTTP(s, item.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), item.want) {
			t.Fatalf("%s: %d %s", item.name, w.Code, w.Body.String())
		}
	}
	if provider.calls != 0 {
		t.Fatal("provider must not be called for invalid input")
	}
}

func TestPrevisRevisionRequiresConfiguredProvider(t *testing.T) {
	w := previsRevisionHTTP(&Service{}, revisionReport)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "文本模型服务") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestPrevisRevisionRejectsUnsafeOrOversizedSuggestions(t *testing.T) {
	cases := []struct{ name, reply, want string }{
		{"auto apply", `{"summaries":[],"proposals":[{"shotId":"s1","seconds":1,"targetId":"a","kind":"camera-pan","rationale":"x","requiresHumanConfirmation":false}],"unanswerable":[]}`, "必须逐条要求人工确认"},
		{"unknown kind", `{"summaries":[],"proposals":[{"shotId":"s1","seconds":1,"targetId":"a","kind":"auto-apply","rationale":"x","requiresHumanConfirmation":true}],"unanswerable":[]}`, "类型不在允许范围内"},
		{"unknown finding", `{"summaries":[{"shotId":"s1","seconds":0,"finding":"已通过","detail":"x","evidenceFile":""}],"proposals":[],"unanswerable":[]}`, "类别不在允许范围内"},
		{"too many summaries", `{"summaries":[` + strings.TrimSuffix(strings.Repeat(`{"shotId":"s1","seconds":0,"finding":"时间","detail":"x","evidenceFile":""},`, 25), ",") + `],"proposals":[],"unanswerable":[]}`, "条数超过上限"},
		{"long detail", `{"summaries":[{"shotId":"s1","seconds":0,"finding":"时间","detail":"` + strings.Repeat("字", 121) + `","evidenceFile":""}],"proposals":[],"unanswerable":[]}`, "超过120字"},
		{"missing arrays", `{"summaries":[],"proposals":[]}`, "缺少 summaries/proposals/unanswerable 数组"},
		{"unknown output field", `{"summaries":[],"proposals":[],"unanswerable":[],"applied":true}`, "未知字段或无效JSON"},
		{"not json", `好的`, "未知字段或无效JSON"},
	}
	for _, item := range cases {
		s := revisionService(t, &revisionProvider{response: item.reply})
		w := previsRevisionHTTP(s, revisionReport)
		if w.Code != 422 || !strings.Contains(w.Body.String(), item.want) {
			t.Fatalf("%s: %d %s", item.name, w.Code, w.Body.String())
		}
	}
}

func TestPrevisRevisionAcceptsFencedJSONAndEmptyArrays(t *testing.T) {
	provider := &revisionProvider{response: "```json\n{\"summaries\":[],\"proposals\":[],\"unanswerable\":[]}\n```"}
	s := revisionService(t, provider)
	w := previsRevisionHTTP(s, revisionReport)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"proposals":[]`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
func TestPrevisRevisionKeepsProviderFailureGeneric(t *testing.T) {
	provider := revisionService(t, &revisionProvider{failure: errText("dial tcp: connection refused Bearer sk-secret")})
	w := previsRevisionHTTP(provider, revisionReport)
	if w.Code != 502 || !strings.Contains(w.Body.String(), "文本模型 API Key") || strings.Contains(w.Body.String(), "sk-secret") {
		t.Fatalf("provider failure must stay generic: %d %s", w.Code, w.Body.String())
	}
}
