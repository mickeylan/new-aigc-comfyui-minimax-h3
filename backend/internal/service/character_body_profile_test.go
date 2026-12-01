package service

import (
	"strings"
	"testing"

	"comfyui-console/internal/models"
)

func TestUpdateCharacterBodyProfileKeepsApprovedVisuals(t *testing.T) {
	ps := newTestProjectService(t)
	ch := models.Character{ProjectID: 1, Name: "林夏", Trait: "长发", ReferencePrompt: "旧提示词", Portrait: "old.png", Sheet: "sheet.png", ProfileStatus: models.ProfileStatusApproved, ProfileVersion: 3}
	ps.db.Create(&ch)
	if err := ps.UpdateCharacterBodyProfile(&ch, characterBodyProfile{Height: 1.684, Build: " Strong ", AgeGroup: "adult", Proportion: "ANIME"}); err != nil {
		t.Fatal(err)
	}
	var got models.Character
	ps.db.First(&got, ch.ID)
	if got.BodyHeight != 1.68 || got.BodyBuild != "strong" || got.BodyAgeGroup != "adult" || got.BodyProportion != "anime" {
		t.Fatalf("体型档案未按规范保存: %+v", got)
	}
	if got.Portrait != "old.png" || got.Sheet != "sheet.png" || got.ReferencePrompt != "旧提示词" || got.ProfileStatus != models.ProfileStatusApproved || got.ProfileVersion != 3 {
		t.Fatalf("体型档案不应使形象派生状态失效: %+v", got)
	}
	// 整体替换：清空即恢复未设定。
	if err := ps.UpdateCharacterBodyProfile(&ch, characterBodyProfile{}); err != nil {
		t.Fatal(err)
	}
	ps.db.First(&got, ch.ID)
	if got.BodyHeight != 0 || got.BodyBuild != "" || got.BodyAgeGroup != "" || got.BodyProportion != "" {
		t.Fatalf("清空体型档案失败: %+v", got)
	}
}

func TestUpdateCharacterBodyProfileRejectsInvalidValues(t *testing.T) {
	ps := newTestProjectService(t)
	ch := models.Character{ProjectID: 1, Name: "阿月", BodyHeight: 1.6, BodyBuild: "slim"}
	ps.db.Create(&ch)
	for _, bad := range []characterBodyProfile{
		{Height: 0.3},
		{Height: 3.2},
		{Height: -1},
		{Build: "巨人"},
		{AgeGroup: "baby"},
		{Proportion: "chibi"},
	} {
		if err := ps.UpdateCharacterBodyProfile(&ch, bad); err == nil {
			t.Fatalf("非法体型档案被接受: %+v", bad)
		}
	}
	var got models.Character
	ps.db.First(&got, ch.ID)
	if got.BodyHeight != 1.6 || got.BodyBuild != "slim" {
		t.Fatalf("被拒绝的写入改动了档案: %+v", got)
	}
}

func TestCreateCharacterValidatesBodyProfile(t *testing.T) {
	ps := newTestProjectService(t)
	if _, err := ps.CreateCharacter(models.Character{ProjectID: 1, Name: "甲", BodyBuild: "giant"}); err == nil || !strings.Contains(err.Error(), "体型") {
		t.Fatalf("创建时非法体型应被拒绝: %v", err)
	}
	ch, err := ps.CreateCharacter(models.Character{ProjectID: 1, Name: "乙", BodyHeight: 1.755, BodyBuild: "Heavy", BodyProportion: "realistic"})
	if err != nil {
		t.Fatal(err)
	}
	if ch.BodyHeight != 1.76 || ch.BodyBuild != "heavy" || ch.BodyProportion != "realistic" {
		t.Fatalf("创建时体型档案未规范化: %+v", ch)
	}
}

func TestUpdateCharacterDoesNotTouchBodyProfile(t *testing.T) {
	ps := newTestProjectService(t)
	ch := models.Character{ProjectID: 1, Name: "丙", BodyHeight: 1.82, BodyBuild: "strong", BodyProportion: "anime"}
	ps.db.Create(&ch)
	// 旧客户端的整卡编辑不带体型字段，不应把人工确认的体型清空。
	if err := ps.UpdateCharacter(&ch, models.Character{Name: "丙", Trait: "短发"}); err != nil {
		t.Fatal(err)
	}
	var got models.Character
	ps.db.First(&got, ch.ID)
	if got.BodyHeight != 1.82 || got.BodyBuild != "strong" || got.BodyProportion != "anime" {
		t.Fatalf("角色卡编辑清空了体型档案: %+v", got)
	}
}

func TestProjectBodyProportion(t *testing.T) {
	ps := newTestProjectService(t)
	p, err := ps.CreateProject(models.Project{Title: "比例", Synopsis: "x", BodyProportion: "Anime"})
	if err != nil {
		t.Fatal(err)
	}
	if p.BodyProportion != "anime" {
		t.Fatalf("创建项目未规范化默认比例: %q", p.BodyProportion)
	}
	if _, err := ps.CreateProject(models.Project{Title: "坏", Synopsis: "x", BodyProportion: "q版"}); err == nil {
		t.Fatal("非法项目比例被接受")
	}
	if err := ps.UpdateProjectBodyProportion(p, "realistic"); err != nil {
		t.Fatal(err)
	}
	if err := ps.UpdateProjectBodyProportion(p, "bad"); err == nil {
		t.Fatal("非法项目比例更新被接受")
	}
	var got models.Project
	ps.db.First(&got, p.ID)
	if got.BodyProportion != "realistic" {
		t.Fatalf("项目默认比例未保存: %q", got.BodyProportion)
	}
}
