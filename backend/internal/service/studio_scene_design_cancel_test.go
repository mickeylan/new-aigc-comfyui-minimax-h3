package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestStudioSceneDesignBrowserCancelAbortsModelCall(t *testing.T) {
	upstreamDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
		close(upstreamDone)
	}))
	defer server.Close()
	s := &Service{TextProviderFact: NewTextProviderFactory(&mockGetter{settings: map[string]string{
		SettingTextProvider: "minimax_coding", SettingMiniMaxBaseURL: server.URL + "/v1", SettingMiniMaxModel: "m", SettingMiniMaxAPIKey: "k",
	}})}
	raw, _ := json.Marshal(designRequestFixture())
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/plan", s.HandlePlanStudioSceneDesign)
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("POST", "/plan", bytes.NewReader(raw)).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
	time.AfterFunc(150*time.Millisecond, cancel)
	finished := make(chan struct{})
	go func() { r.ServeHTTP(httptest.NewRecorder(), request); close(finished) }()
	for name, ch := range map[string]chan struct{}{"upstream model request": upstreamDone, "handler": finished} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s kept running after browser cancel", name)
		}
	}
}
