package service

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"comfyui-console/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type storyFixture struct {
	db                         *gorm.DB
	project                    models.Project
	primary, related, other    models.Scene
	archived, nearName, oldGen models.Scene
	chapter                    models.Chapter
}

func newStoryFixture(t *testing.T) storyFixture {
	t.Helper()
	db := newTestDBWithNewModels(t)
	if err := db.AutoMigrate(&models.Chapter{}, &models.EpisodeAdaptation{}); err != nil {
		t.Fatal(err)
	}
	f := storyFixture{db: db, project: models.Project{Title: "雨夜客栈"}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&f.project).Error)
	scene := func(order int, location, content string, gen uint) models.Scene {
		return models.Scene{ProjectID: f.project.ID, EpisodeN: 1, Order: order, Generation: gen, Title: fmt.Sprintf("第%d场", order), LocationName: location, Content: content, Props: "油灯", VisibleCharacters: "韩立,掌柜", CharacterRolesSet: true}
	}
	f.primary = scene(1, "客栈", "雨夜，韩立推开客栈木门，柜台后掌柜抬头。", 2)
	f.related = scene(3, "客栈", "掌柜引韩立上楼梯，二楼走廊尽头是客房。", 2)
	f.other = scene(2, "渡口", "渡口的木船在雨里摇晃。", 2)
	f.archived = scene(4, "客栈", "已归档的旧场：客栈失火。", 2)
	f.archived.Archived = true
	f.nearName = scene(5, "客栈大堂", "客栈大堂里坐满了人。", 2)
	f.oldGen = scene(6, "客栈", "旧版本场次：客栈有地窖。", 1)
	for _, sc := range []*models.Scene{&f.primary, &f.related, &f.other, &f.archived, &f.nearName, &f.oldGen} {
		must(db.Create(sc).Error)
	}
	must(db.Model(&models.Scene{}).Where("id = ?", f.archived.ID).Update("archived", true).Error)
	must(db.Create(&models.Episode{ProjectID: f.project.ID, Number: 1, Title: "初到", Summary: "韩立夜宿客栈，与掌柜结识。"}).Error)
	f.chapter = models.Chapter{ProjectID: f.project.ID, Order: 1, Title: "第一章", Content: "山路泥泞。\n客栈门前挂着两盏红灯笼，檐下积水。\n夜里无事。"}
	must(db.Create(&f.chapter).Error)
	must(db.Create(&models.EpisodeAdaptation{ProjectID: f.project.ID, EpisodeN: 1, SourceChapterIDs: fmt.Sprintf("[%d]", f.chapter.ID)}).Error)
	return f
}

func TestStudioDesignStoryReadsSceneLocationAndChapterLayers(t *testing.T) {
	f := newStoryFixture(t)
	s := &Service{DB: f.db}
	story, err := s.loadStudioDesignStory(studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID})
	if err != nil {
		t.Fatal(err)
	}
	if story.Primary == nil || story.Primary.Content != f.primary.Content || story.Location != "客栈" || story.EpisodeN != 1 || story.Primary.VisibleCharacters != "韩立,掌柜" || !story.Primary.CharactersConfirmed {
		t.Fatalf("primary layer wrong: %+v", story.Primary)
	}
	// Same exact location, same generation, not archived: only scene 3.
	if len(story.Related) != 1 || story.Related[0].ID != f.related.ID {
		t.Fatalf("related layer wrong: %+v", story.Related)
	}
	if story.EpisodeSummary != "韩立夜宿客栈，与掌柜结识。" {
		t.Fatalf("summary %q", story.EpisodeSummary)
	}
	if len(story.Chapters) != 1 || len(story.Chapters[0].Paragraphs) != 1 || story.Chapters[0].Paragraphs[0] != "客栈门前挂着两盏红灯笼，檐下积水。" {
		t.Fatalf("chapter layer wrong: %+v", story.Chapters)
	}
	if len(story.Revision) != 64 || len(story.Omitted) != 0 {
		t.Fatalf("revision=%q omitted=%v", story.Revision, story.Omitted)
	}
	again, _ := s.loadStudioDesignStory(studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID})
	if again.Revision != story.Revision {
		t.Fatal("revision not stable")
	}
	if err := f.db.Model(&models.Scene{}).Where("id = ?", f.related.ID).Update("content", "掌柜改口说客满。").Error; err != nil {
		t.Fatal(err)
	}
	changed, _ := s.loadStudioDesignStory(studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID})
	if changed.Revision == story.Revision {
		t.Fatal("related text change did not change revision")
	}
	byLocation, err := s.loadStudioDesignStory(studioDesignSource{ProjectID: f.project.ID, EpisodeN: 1, Location: "客栈"})
	if err != nil || byLocation.Primary != nil || len(byLocation.Related) != 2 {
		t.Fatalf("episode+location source: %v %+v", err, byLocation)
	}
}

func TestStudioDesignStoryRejectsForeignArchivedEmptyAndStaleSummary(t *testing.T) {
	f := newStoryFixture(t)
	s := &Service{DB: f.db}
	other := models.Project{Title: "别的项目"}
	f.db.Create(&other)
	empty := models.Scene{ProjectID: f.project.ID, EpisodeN: 1, Order: 9, Generation: 2, LocationName: "客栈"}
	f.db.Create(&empty)
	for name, src := range map[string]studioDesignSource{
		"foreign":       {ProjectID: other.ID, SceneID: f.primary.ID},
		"archived":      {ProjectID: f.project.ID, SceneID: f.archived.ID},
		"empty":         {ProjectID: f.project.ID, SceneID: empty.ID},
		"no-location":   {ProjectID: f.project.ID, EpisodeN: 1, Location: "皇宫"},
		"both":          {ProjectID: f.project.ID, SceneID: f.primary.ID, EpisodeN: 1},
		"neither":       {ProjectID: f.project.ID},
		"missing-proj":  {ProjectID: 9999, SceneID: f.primary.ID},
		"blank-locname": {ProjectID: f.project.ID, EpisodeN: 1, Location: "  "},
	} {
		if _, err := s.loadStudioDesignStory(src); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	f.db.Model(&models.Episode{}).Where("project_id = ?", f.project.ID).Update("summary_stale", true)
	story, err := s.loadStudioDesignStory(studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID})
	if err != nil || story.EpisodeSummary != "" || !strings.Contains(strings.Join(story.Omitted, "|"), "集梗概已过期") {
		t.Fatalf("stale summary leaked: %v %+v", err, story)
	}
}

func TestStudioDesignStoryBudgetIsReportedNotSilent(t *testing.T) {
	f := newStoryFixture(t)
	long := strings.Repeat("客栈的雨夜很长。", 3000)
	f.db.Model(&models.Scene{}).Where("id = ?", f.primary.ID).Update("content", long)
	s := &Service{DB: f.db}
	story, err := s.loadStudioDesignStory(studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !story.Primary.Truncated || len(story.Primary.Content) > studioStoryPrimaryBytes || !strings.HasPrefix(long, story.Primary.Content) || len(story.Omitted) == 0 {
		t.Fatalf("truncation not reported: %d %v", len(story.Primary.Content), story.Omitted)
	}
	if !json.Valid([]byte(`"` + story.Primary.Content + `"`)) {
		t.Fatal("cut inside utf8 rune")
	}
}

func TestStudioDesignSourceFactsMustQuoteReadText(t *testing.T) {
	f := newStoryFixture(t)
	s := &Service{DB: f.db}
	story, _ := s.loadStudioDesignStory(studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID})
	ok := []studioDesignSourceFact{
		{Quote: "柜台后掌柜抬头", Source: fmt.Sprintf("scene:%d", f.primary.ID)},
		{Quote: "二楼走廊尽头是客房", Source: fmt.Sprintf("scene:%d", f.related.ID)},
		{Quote: "两盏红灯笼", Source: fmt.Sprintf("chapter:%d", f.chapter.ID)},
	}
	if err := validateStudioDesignSourceFacts(ok, story); err != nil {
		t.Fatal(err)
	}
	for name, fact := range map[string]studioDesignSourceFact{
		"fabricated":      {Quote: "掌柜穿红衣", Source: fmt.Sprintf("scene:%d", f.primary.ID)},
		"wrong-source":    {Quote: "柜台后掌柜抬头", Source: fmt.Sprintf("scene:%d", f.related.ID)},
		"unread-scene":    {Quote: "渡口的木船", Source: fmt.Sprintf("scene:%d", f.other.ID)},
		"summary-as-fact": {Quote: "与掌柜结识", Source: fmt.Sprintf("scene:%d", f.primary.ID)},
		"title-as-fact":   {Quote: "第1场", Source: fmt.Sprintf("scene:%d", f.primary.ID)},
		"bad-ref":         {Quote: "柜台", Source: "episode:1"},
		"blank":           {Quote: " ", Source: fmt.Sprintf("scene:%d", f.primary.ID)},
	} {
		if validateStudioDesignSourceFacts([]studioDesignSourceFact{fact}, story) == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if validateStudioDesignSourceFacts(ok[:1], nil) == nil {
		t.Fatal("source fact accepted without story")
	}
}

func TestStudioSceneDesignHTTPWithStorySource(t *testing.T) {
	f := newStoryFixture(t)
	s := &Service{DB: f.db}
	plan := designPlanFixture()
	plan.Facts = []string{}
	plan.SourceFacts = []studioDesignSourceFact{{Quote: "柜台后掌柜抬头", Source: fmt.Sprintf("scene:%d", f.primary.ID)}}
	response, _ := json.Marshal(plan)
	provider := &captureTextProvider{response: string(response)}
	useExecutionProvider(t, s, provider)
	req := designRequestFixture()
	req.Command = "根据本场内容生成场景"
	req.Source = &studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID}
	raw, _ := json.Marshal(req)
	w := designHTTP(s, raw, false)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	for _, text := range []string{f.primary.Content, f.related.Content, "两盏红灯笼", "韩立夜宿客栈"} {
		if !strings.Contains(provider.user, text) {
			t.Fatalf("model did not receive story text %q", text)
		}
	}
	for _, leaked := range []string{f.other.Content, f.archived.Content, f.nearName.Content, f.oldGen.Content} {
		if strings.Contains(provider.user, leaked) {
			t.Fatalf("unrelated scene leaked into model input: %q", leaked)
		}
	}
	for _, rule := range []string{"不要求用户粘贴剧本", "source_facts只能逐字摘录", "与原文不同", "布景不等于剧情表演"} {
		if !strings.Contains(provider.system, rule) {
			t.Fatalf("missing story rule %q", rule)
		}
	}
	var reply struct {
		Story struct {
			Revision string `json:"revision"`
			Location string `json:"location"`
			Related  int    `json:"related"`
		} `json:"story"`
	}
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || len(reply.Story.Revision) != 64 || reply.Story.Location != "客栈" || reply.Story.Related != 1 {
		t.Fatalf("story echo: %s", w.Body.String())
	}
	// Stale reviewed revision is refused before the model is called.
	provider.user = ""
	req.StoryRevision = strings.Repeat("0", 64)
	raw, _ = json.Marshal(req)
	if w := designHTTP(s, raw, false); w.Code != 409 || provider.user != "" {
		t.Fatalf("stale story revision: %d called=%v", w.Code, provider.user != "")
	}
	// A fabricated source quote is rejected even though the model returned it.
	plan.SourceFacts[0].Quote = "掌柜穿红衣"
	response, _ = json.Marshal(plan)
	provider.response = string(response)
	req.StoryRevision = ""
	raw, _ = json.Marshal(req)
	if w := designHTTP(s, raw, false); w.Code != 422 {
		t.Fatalf("fabricated quote: %d", w.Code)
	}
	// Archived source never reaches the model.
	provider.user = ""
	req.Source = &studioDesignSource{ProjectID: f.project.ID, SceneID: f.archived.ID}
	raw, _ = json.Marshal(req)
	if w := designHTTP(s, raw, false); w.Code != 409 || provider.user != "" {
		t.Fatalf("archived: %d", w.Code)
	}
}

func TestStudioSceneDesignTruncationAppendedToLimitations(t *testing.T) {
	f := newStoryFixture(t)
	f.db.Model(&models.Scene{}).Where("id = ?", f.primary.ID).Update("content", strings.Repeat("客栈的雨夜很长。", 3000))
	s := &Service{DB: f.db}
	plan := designPlanFixture()
	plan.Facts = []string{}
	response, _ := json.Marshal(plan)
	useExecutionProvider(t, s, &captureTextProvider{response: string(response)})
	req := designRequestFixture()
	req.Source = &studioDesignSource{ProjectID: f.project.ID, SceneID: f.primary.ID}
	raw, _ := json.Marshal(req)
	w := designHTTP(s, raw, false)
	var reply struct {
		Plan studioDesignPlan `json:"plan"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || !strings.Contains(strings.Join(reply.Plan.Limitations, "|"), "剧情读取截断") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestStudioDesignStoryPreviewAndLocationsHTTP(t *testing.T) {
	f := newStoryFixture(t)
	s := &Service{DB: f.db}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/projects/:id/studio-design/story", s.HandlePreviewStudioDesignStory)
	r.GET("/api/projects/:id/studio-design/locations", s.HandleListStudioDesignLocations)
	get := func(url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		return w
	}
	w := get(fmt.Sprintf("/api/projects/%d/studio-design/story?scene_id=%d", f.project.ID, f.primary.ID))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "柜台后掌柜抬头") || !strings.Contains(w.Body.String(), `"persisted":false`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{"?scene_id=x", "?episode_n=0&location=客栈", "?scene_id=-1", ""} {
		if w := get(fmt.Sprintf("/api/projects/%d/studio-design/story%s", f.project.ID, bad)); w.Code != 400 {
			t.Fatalf("%q -> %d", bad, w.Code)
		}
	}
	w = get(fmt.Sprintf("/api/projects/%d/studio-design/locations", f.project.ID))
	var out struct {
		Episodes []studioDesignEpisodeLocations `json:"episodes"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Episodes) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	names := map[string]int{}
	for _, location := range out.Episodes[0].Locations {
		names[location.Name] = len(location.Scenes)
	}
	// Archived and older-generation scenes are excluded; near names stay separate.
	if names["客栈"] != 2 || names["渡口"] != 1 || names["客栈大堂"] != 1 || len(names) != 3 || out.Episodes[0].Title != "初到" {
		t.Fatalf("locations %+v", names)
	}
}
