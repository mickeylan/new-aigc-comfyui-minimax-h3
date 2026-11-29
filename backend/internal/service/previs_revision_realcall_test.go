package service

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// realSettingsGetter reads settings from an existing database in read-only mode.
// It exists so a manual verification run can use credentials the operator already
// configured, without copying keys into this repository or into a test fixture.
type realSettingsGetter struct {
	values map[string]string
}

func (g realSettingsGetter) GetSetting(key, def string) string {
	if value, ok := g.values[key]; ok && value != "" {
		return value
	}
	return def
}

// TestPrevisRevisionRealModelCall is an opt-in manual check:
//
//	PREVIS_REAL_DB="f:/test/aa/console.db" go test ./internal/service -run PrevisRevisionRealModelCall -v -count=1
//
// It is skipped unless that variable is set, opens the database with mode=ro so the
// operator's data cannot be modified, and prints the model's suggestions (never the key).
func TestPrevisRevisionRealModelCall(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("PREVIS_REAL_DB"))
	if dsn == "" {
		t.Skip("set PREVIS_REAL_DB to an existing database to run the real model call")
	}
	db, err := gorm.Open(sqlite.Open("file:"+dsn+"?mode=ro"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open read-only database: %v", err)
	}
	rows, err := db.Raw("select key, value from settings").Rows()
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	values := map[string]string{}
	for rows.Next() {
		var key, value string
		if rows.Scan(&key, &value) == nil {
			values[key] = value
		}
	}
	rows.Close()
	if values["text_provider"] == "" {
		t.Skip("no text_provider configured in that database")
	}
	t.Logf("db=%s text_provider=%s key_present=%t", dsn, values["text_provider"], values[keyForProvider(values["text_provider"])] != "")
	s := &Service{TextProviderFact: NewTextProviderFactory(realSettingsGetter{values: values})}
	report, err := os.ReadFile("../../../.rscode/revision-request.json")
	if err != nil {
		t.Skip("report fixture missing")
	}
	w := previsRevisionHTTP(s, string(report))
	t.Logf("status=%d body=%s", w.Code, w.Body.String())
	if w.Code != 200 {
		t.Fatalf("real model call failed: %d %s", w.Code, w.Body.String())
	}
	var reply struct {
		Suggestions previsRevisionReply `json:"suggestions"`
	}
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil {
		t.Fatal("invalid json")
	}
	t.Logf("summaries=%d proposals=%d unanswerable=%d", len(reply.Suggestions.Summaries), len(reply.Suggestions.Proposals), len(reply.Suggestions.Unanswerable))
	out, _ := json.MarshalIndent(reply.Suggestions, "", "  ")
	if err := os.WriteFile("../../../.rscode/a-revision-real-call.json", out, 0o644); err != nil {
		t.Logf("evidence write failed: %v", err)
	}
}

func keyForProvider(provider string) string {
	switch provider {
	case "minimax_coding":
		return SettingMiniMaxAPIKey
	case "volcano":
		return SettingVolcAPIKey
	default:
		return ""
	}
}