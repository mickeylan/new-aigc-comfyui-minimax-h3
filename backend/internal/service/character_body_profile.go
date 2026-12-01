package service

import (
	"fmt"
	"math"
	"strings"

	"github.com/gin-gonic/gin"

	"comfyui-console/internal/models"
)

// 3D 白模体型档案。只描述预演人物的身高、体型、年龄段和比例，由人工在角色卡确认后保存；
// 它不改变角色形象设定，因此不会使标准像、四视图或档案审核失效。
const (
	minCharacterBodyHeight = 0.5
	maxCharacterBodyHeight = 2.6
)

var (
	characterBodyBuilds      = map[string]bool{"slim": true, "average": true, "strong": true, "heavy": true}
	characterBodyAgeGroups   = map[string]bool{"child": true, "teen": true, "adult": true, "elder": true}
	characterBodyProportions = map[string]bool{"realistic": true, "anime": true}
)

type characterBodyProfile struct {
	Height     float64 `json:"body_height"`
	Build      string  `json:"body_build"`
	AgeGroup   string  `json:"body_age_group"`
	Proportion string  `json:"body_proportion"`
}

func normalizeBodyProportion(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value != "" && !characterBodyProportions[value] {
		return "", fmt.Errorf("白模比例只能是写实(realistic)或动漫(anime)")
	}
	return value, nil
}

func normalizeCharacterBodyProfile(p characterBodyProfile) (characterBodyProfile, error) {
	if math.IsNaN(p.Height) || math.IsInf(p.Height, 0) || p.Height < 0 || (p.Height > 0 && (p.Height < minCharacterBodyHeight || p.Height > maxCharacterBodyHeight)) {
		return p, fmt.Errorf("身高需在 %.1f–%.1f 米之间，或留空", minCharacterBodyHeight, maxCharacterBodyHeight)
	}
	p.Height = math.Round(p.Height*100) / 100
	p.Build = strings.ToLower(strings.TrimSpace(p.Build))
	if p.Build != "" && !characterBodyBuilds[p.Build] {
		return p, fmt.Errorf("体型只能是瘦(slim)/匀称(average)/壮(strong)/胖(heavy)")
	}
	p.AgeGroup = strings.ToLower(strings.TrimSpace(p.AgeGroup))
	if p.AgeGroup != "" && !characterBodyAgeGroups[p.AgeGroup] {
		return p, fmt.Errorf("年龄段只能是儿童(child)/少年(teen)/成年(adult)/老年(elder)")
	}
	proportion, err := normalizeBodyProportion(p.Proportion)
	if err != nil {
		return p, err
	}
	p.Proportion = proportion
	return p, nil
}

func characterBodyProfileOf(ch models.Character) characterBodyProfile {
	return characterBodyProfile{Height: ch.BodyHeight, Build: ch.BodyBuild, AgeGroup: ch.BodyAgeGroup, Proportion: ch.BodyProportion}
}

// UpdateCharacterBodyProfile 保存人工确认的白模体型档案；整体替换四个字段，不触碰形象派生状态。
func (s *ProjectService) UpdateCharacterBodyProfile(ch *models.Character, req characterBodyProfile) error {
	p, err := normalizeCharacterBodyProfile(req)
	if err != nil {
		return err
	}
	if err := s.db.Model(ch).Updates(map[string]any{
		"body_height":     p.Height,
		"body_build":      p.Build,
		"body_age_group":  p.AgeGroup,
		"body_proportion": p.Proportion,
	}).Error; err != nil {
		return err
	}
	s.pushProject(nil)
	return nil
}

// UpdateProjectBodyProportion 保存项目级默认白模比例（角色未单独设定时使用）。
func (s *ProjectService) UpdateProjectBodyProportion(p *models.Project, value string) error {
	proportion, err := normalizeBodyProportion(value)
	if err != nil {
		return err
	}
	if err := s.db.Model(p).Update("body_proportion", proportion).Error; err != nil {
		return err
	}
	s.pushProject(nil)
	return nil
}

func (s *Service) HandleUpdateCharacterBodyProfile(c *gin.Context) {
	ch, ok := s.loadCharacter(c)
	if !ok {
		return
	}
	var req characterBodyProfile
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "参数错误"})
		return
	}
	if err := s.Projects.UpdateCharacterBodyProfile(ch, req); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	var updated models.Character
	s.DB.First(&updated, ch.ID)
	c.JSON(200, updated)
}

func (s *Service) HandleUpdateProjectBodyProportion(c *gin.Context) {
	p, ok := s.loadProject(c)
	if !ok {
		return
	}
	var req struct {
		BodyProportion string `json:"body_proportion"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "参数错误"})
		return
	}
	if err := s.Projects.UpdateProjectBodyProportion(p, req.BodyProportion); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"body_proportion": strings.ToLower(strings.TrimSpace(req.BodyProportion))})
}
