package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"comfyui-console/internal/models"
	"github.com/gin-gonic/gin"
)

func (s *TaskService) recoveryState(task *models.Task, outcome, note string) {
	now := time.Now()
	updates := map[string]any{"provider_outcome": outcome, "recovery_note": note, "last_reconciled_at": now}
	// Recovery evidence must never resurrect a terminal task.
	query := s.db.Model(&models.Task{}).Where("id = ? AND status IN ?", task.ID, []string{"pending", "queued", "running"})
	// A query failure or queue acknowledgement must not erase an explicit stop
	// request. Only confirmed completion/cancellation supersedes that request.
	if outcome == "unknown" || outcome == "accepted" || outcome == "submitting" {
		query = query.Where("COALESCE(provider_outcome, '') != 'cancel_requested'")
	}
	result := query.Updates(updates)
	if result.Error == nil && result.RowsAffected > 0 {
		if s.db.First(task, task.ID).Error == nil {
			s.push(task)
		}
	}
}

// settleAbsentPrompt 上游队列里已没有该 prompt 时收尾并释放实例。
// ComfyUI 出队与写 history 在同一把锁内完成，"队列没有、history 也没有结论"只会是
// 执行异常、实例重启或历史被清理；继续保持活动状态会让平台永远认为实例在忙。
func (s *TaskService) settleAbsentPrompt(task *models.Task, c *ComfyClient) {
	// 之前那次 history 查询早于队列查询，任务可能恰好在两次查询之间结束；以出队后的 history 为准。
	hist, err := c.GetHistory(task.ComfyPromptID)
	if err != nil {
		s.recoveryState(task, "unknown", "历史查询失败且队列中未发现任务；不会自动重提交")
		return
	}
	if historyHasPrompt(hist, task.ComfyPromptID) {
		s.finishTask(task)
		return
	}
	item, _ := hist[task.ComfyPromptID].(map[string]any)
	if item == nil {
		item = hist
	}
	status, _ := item["status"].(map[string]any)
	if status["completed"] == true || status["status_str"] == "success" {
		s.recoveryState(task, "awaiting_result", "上游已完成，等待可用输出；查询不会重提交")
		return
	}
	if s.tryRecoverTaskOutput(task) {
		return
	}
	if task.ProviderOutcome == "cancel_requested" {
		s.confirmCancelled(task, "已确认停止：上游队列和历史中都已没有该任务")
		return
	}
	s.failTask(task, "ComfyUI 队列和历史中都已没有该任务（执行异常或实例重启），也未找到输出；已结束并释放实例")
}

// confirmCancelled 上游已确认不再执行时写入取消终态。
func (s *TaskService) confirmCancelled(task *models.Task, reason string) {
	now := time.Now()
	res := s.db.Model(&models.Task{}).Where("id = ? AND status IN ?", task.ID, []string{"pending", "queued", "running"}).
		Updates(map[string]any{"status": "cancelled", "error": reason, "finished_at": now, "provider_outcome": "", "recovery_note": ""})
	if res.Error != nil || res.RowsAffected == 0 {
		return
	}
	task.Status, task.Error, task.FinishedAt = "cancelled", reason, &now
	task.ProviderOutcome, task.RecoveryNote = "", ""
	s.push(task)
	s.stopListener(task.TaskID)
}

// historyErrorMessage 从 history 的 status.messages 中取出执行失败原因。
func historyErrorMessage(item map[string]any) string {
	status, _ := item["status"].(map[string]any)
	messages, _ := status["messages"].([]any)
	for _, raw := range messages {
		pair, _ := raw.([]any)
		if len(pair) < 2 {
			continue
		}
		event, _ := pair[0].(string)
		data, _ := pair[1].(map[string]any)
		switch event {
		case "execution_error":
			node, _ := data["node_type"].(string)
			msg, _ := data["exception_message"].(string)
			msg = strings.TrimSpace(msg)
			if node != "" {
				return node + ": " + msg
			}
			return msg
		case "execution_interrupted":
			return "执行被中断"
		}
	}
	return ""
}

// promptQueueState queries this exact upstream identity, not global queue counts.
func promptQueueState(c *ComfyClient, id string) (string, error) {
	resp, err := c.HTTP.Get(c.baseURL() + "/queue")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询队列 HTTP %d", resp.StatusCode)
	}
	var queue map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&queue); err != nil {
		return "", err
	}
	for _, key := range []string{"queue_running", "queue_pending"} {
		raw, ok := queue[key]
		if !ok {
			return "", fmt.Errorf("上游不支持按任务查询队列")
		}
		var entries [][]json.RawMessage
		if err := json.Unmarshal(raw, &entries); err != nil {
			return "", err
		}
		for _, entry := range entries {
			if len(entry) < 2 {
				return "", fmt.Errorf("无法识别上游队列身份")
			}
			var prompt string
			if json.Unmarshal(entry[1], &prompt) != nil {
				return "", fmt.Errorf("无法识别上游任务身份")
			}
			if prompt == id {
				return key, nil
			}
		}
	}
	return "absent", nil
}

func (s *Service) HandleReconcileTask(c *gin.Context) {
	id := c.Param("id")
	var task models.Task
	if s.DB.Where("task_id = ?", id).First(&task).Error != nil {
		c.JSON(404, gin.H{"error": "任务不存在"})
		return
	}
	if task.Status == "pending" || task.Status == "queued" || task.Status == "running" {
		s.Tasks.reconcile(id)
	} else if task.Status != "cancelled" {
		s.Tasks.RefreshTaskResult(id)
	}
	if err := s.DB.Where("task_id = ?", id).First(&task).Error; err != nil {
		c.JSON(500, gin.H{"error": "无法读取任务"})
		return
	}
	c.JSON(200, task)
}
