package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMiniMaxReasoningEffortSentOnlyWhenConfigured(t *testing.T) {
	var got []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
	}))
	defer server.Close()
	getter := miniMaxStreamGetter(server.URL)
	for _, effort := range []string{"", "low", "none"} {
		getter.settings[SettingMiniMaxReasoningEffort] = effort
		if _, err := NewMiniMaxCodingProvider(getter).Chat("s", "u"); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := got[0]["reasoning_effort"]; ok {
		t.Fatalf("empty setting must not send reasoning_effort: %#v", got[0])
	}
	if got[1]["reasoning_effort"] != "low" {
		t.Fatalf("reasoning_effort = %#v, want low", got[1]["reasoning_effort"])
	}
	// none 会被 MiniMax 以 400 拒绝；非法存量值不发送，而不是让每次调用都失败。
	if _, ok := got[2]["reasoning_effort"]; ok {
		t.Fatalf("invalid setting must not be sent: %#v", got[2])
	}
}

func TestMiniMaxIdleTimeoutStopsWithReasonAndDoesNotRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"思考\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	p := NewMiniMaxCodingProvider(miniMaxStreamGetter(server.URL))
	p.idle, p.total = 150*time.Millisecond, 10*time.Second
	started := time.Now()
	_, err := p.Chat("s", "u")
	if err == nil || !strings.Contains(err.Error(), "没有返回任何数据") {
		t.Fatalf("err = %v, want readable idle timeout", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("timeout was retried: %d calls", calls.Load())
	}
	if time.Since(started) > 3*time.Second {
		t.Fatalf("idle timeout took %s", time.Since(started))
	}
}

func TestMiniMaxActiveStreamIsNotCutByIdleTimeoutButHitsTotalCap(t *testing.T) {
	var calls atomic.Int32
	finish := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		tick := time.NewTicker(40 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-finish:
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\n")
				w.(http.Flusher).Flush()
				return
			case <-tick.C:
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\".\"}}]}\n\n")
				w.(http.Flusher).Flush()
			}
		}
	}))
	defer server.Close()
	defer close(finish)

	// 持续有思考片段：总时长远超 idle 也不能被切断。
	p := NewMiniMaxCodingProvider(miniMaxStreamGetter(server.URL))
	p.idle, p.total = 150*time.Millisecond, 10*time.Second
	go func() { time.Sleep(600 * time.Millisecond); finish <- struct{}{} }()
	got, err := p.Chat("s", "u")
	if err != nil || got != "done" {
		t.Fatalf("active stream was cut: %q %v", got, err)
	}

	calls.Store(0)
	p.total = 400 * time.Millisecond
	_, err = p.Chat("s", "u")
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("err = %v, want total cap", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("total timeout was retried: %d calls", calls.Load())
	}
}

func TestMiniMaxChatContextCancelStopsRequestWithoutRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// 读完请求体后服务端才会后台探测连接断开，r.Context() 才能结束。
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer server.Close()
	p := NewMiniMaxCodingProvider(miniMaxStreamGetter(server.URL))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	started := time.Now()
	_, err := p.ChatContext(ctx, "s", "u")
	if err != context.Canceled {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if calls.Load() != 1 || time.Since(started) > 3*time.Second {
		t.Fatalf("calls=%d elapsed=%s", calls.Load(), time.Since(started))
	}
}

func TestMiniMaxTotalCapStaysBelowFrontendWait(t *testing.T) {
	p := NewMiniMaxCodingProvider(&mockGetter{settings: map[string]string{}})
	// 前端最长等待 5 分钟（api/index.js 中英文稿/翻译 300000ms）；后端必须先给出原因。
	if p.total <= 0 || p.total >= 300*time.Second || p.idle <= 0 || p.idle >= p.total {
		t.Fatalf("idle=%s total=%s", p.idle, p.total)
	}
	if p.httpc.Timeout != 0 {
		t.Fatalf("whole-request client timeout cuts active streams: %s", p.httpc.Timeout)
	}
}
