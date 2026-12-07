package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestUpdateSettingsRejectsUnknownReasoningEffortBeforeSaving(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, value := range []string{"none", "fast", "MAXX"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"minimax_coding_reasoning_effort":"`+value+`"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		// Volc 为 nil：若校验放行就会在保存时 panic，所以这里同时证明了非法值没有被写入。
		(&Service{}).HandleUpdateSettings(c)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "思考深度") {
			t.Fatalf("%q: code=%d body=%s", value, w.Code, w.Body.String())
		}
	}
	for _, value := range []string{"", "low", "medium", "high", "xhigh", "max"} {
		if !ValidReasoningEffort(value) {
			t.Fatalf("%q should be valid", value)
		}
	}
}
