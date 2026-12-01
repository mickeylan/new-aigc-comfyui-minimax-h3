package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// 用户点停止：任务立即结束并释放实例；执行中只按 prompt_id 中断自己，不发全局 interrupt。
func TestStopTaskEndsTaskAndInterruptsOnlyItsPrompt(t *testing.T) {
	for _, state := range []string{"running", "pending", "absent", "unreachable"} {
		t.Run(state, func(t *testing.T) {
			var globalInterrupts, targeted, deletes atomic.Int32
			s, task, _ := recoveryFixture(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/interrupt":
					body, _ := io.ReadAll(r.Body)
					var req map[string]any
					_ = json.Unmarshal(body, &req)
					if req["prompt_id"] == "original" {
						targeted.Add(1)
					} else {
						globalInterrupts.Add(1)
					}
					w.WriteHeader(200)
				case r.URL.Path == "/queue" && r.Method == "POST":
					deletes.Add(1)
					fmt.Fprint(w, `{}`)
				case r.URL.Path == "/queue":
					switch state {
					case "running":
						fmt.Fprint(w, `{"queue_running":[[1,"original"]],"queue_pending":[]}`)
					case "pending":
						fmt.Fprint(w, `{"queue_running":[[1,"other"]],"queue_pending":[[2,"original"]]}`)
					case "unreachable":
						http.Error(w, "offline", 503)
					default:
						fmt.Fprint(w, `{"queue_running":[],"queue_pending":[]}`)
					}
				default:
					http.NotFound(w, r)
				}
			})
			if err := s.StopTask(task.TaskID); err != nil {
				t.Fatal(err)
			}
			got := readRecoveryTask(t, s, task.TaskID)
			if got.Status != "cancelled" || got.FinishedAt == nil || got.ProviderOutcome != "" {
				t.Fatalf("停止后任务必须结束: %+v", got)
			}
			if s.platformInstanceBusy(*task.InstanceID) {
				t.Fatal("停止后实例仍被占用")
			}
			if globalInterrupts.Load() != 0 {
				t.Fatal("不得发送全局 interrupt")
			}
			if want := int32(0); state == "running" {
				want = 1
				if targeted.Load() != want {
					t.Fatalf("执行中应只中断本任务: %d", targeted.Load())
				}
			} else if targeted.Load() != 0 {
				t.Fatalf("未在执行的任务不应发 interrupt: %d", targeted.Load())
			}
			if (state == "pending") != (deletes.Load() == 1) {
				t.Fatalf("排队中才应删除: deletes=%d", deletes.Load())
			}
			if state == "unreachable" && !strings.Contains(got.Error, "未能通知") {
				t.Fatalf("应说明未能通知上游: %q", got.Error)
			}
		})
	}
}

// ComfyUI 已出错/已消失时，核查必须结束任务并释放实例，而不是一直挂着。
func TestReconcileSettlesPromptsThatLeftTheQueue(t *testing.T) {
	errorHistory := `{"original":{"status":{"status_str":"error","completed":false,"messages":[["execution_start",{"prompt_id":"original"}],["execution_error",{"prompt_id":"original","node_type":"WanVideoSampler","exception_message":"CUDA out of memory"}]]},"outputs":{}}}`
	for _, tc := range []struct {
		name, history, outcome, status, errPart string
	}{
		{"error", errorHistory, "accepted", "failed", "CUDA out of memory"},
		{"error-after-stop", errorHistory, "cancel_requested", "cancelled", "已确认停止"},
		{"vanished", `{}`, "accepted", "failed", "队列和历史中都已没有该任务"},
		{"vanished-after-stop", `{}`, "cancel_requested", "cancelled", "已确认停止"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, task, _ := recoveryFixture(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/history/original":
					fmt.Fprint(w, tc.history)
				case "/queue":
					fmt.Fprint(w, `{"queue_running":[],"queue_pending":[]}`)
				default:
					http.NotFound(w, r)
				}
			})
			if err := s.db.Model(task).Update("provider_outcome", tc.outcome).Error; err != nil {
				t.Fatal(err)
			}
			s.reconcile(task.TaskID)
			got := readRecoveryTask(t, s, task.TaskID)
			if got.Status != tc.status || !strings.Contains(got.Error, tc.errPart) || got.FinishedAt == nil {
				t.Fatalf("want %s containing %q, got %+v", tc.status, tc.errPart, got)
			}
			if s.platformInstanceBusy(*task.InstanceID) {
				t.Fatal("结束后实例仍被占用")
			}
		})
	}
}

// 仍在 ComfyUI 队列里执行的任务不能被核查误结束。
func TestReconcileKeepsPromptStillRunning(t *testing.T) {
	s, task, _ := recoveryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/history/original":
			fmt.Fprint(w, `{}`)
		case "/queue":
			fmt.Fprint(w, `{"queue_running":[[1,"original"]],"queue_pending":[]}`)
		default:
			http.NotFound(w, r)
		}
	})
	s.reconcile(task.TaskID)
	if got := readRecoveryTask(t, s, task.TaskID); got.Status != "running" {
		t.Fatalf("执行中任务被误结束: %+v", got)
	}
}
