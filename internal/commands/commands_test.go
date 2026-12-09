package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"groupmanager/internal/telemetry"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/telegram"
)

func testPolicy() model.Policy {
	p := model.Policy{Scope: model.Scope{BotID: 100, ChatID: -100}, SchemaVersion: 1, Revision: 1, Lifecycle: "ACTIVE", OwnerID: 1, Members: map[int64]model.Member{}, Locks: map[string]model.Lock{}, Strict: map[string]bool{}, Settings: map[string]json.RawMessage{}}
	_ = p.Seal()
	return p
}
func TestParserCatalogAndDurations(t *testing.T) {
	for _, entry := range guideCatalog {
		command, ok := Parse(entry.Syntax)
		if !ok || command.Name == "" {
			t.Errorf("catalog command unroutable: %q", entry.Syntax)
		}
	}
	c, ok := Parse("  PaNeL\tPv  ")
	if !ok || c.Name != "panel pv" || c.RawArgs != "" {
		t.Fatalf("multi-word parse: %+v %t", c, ok)
	}
	c, ok = Parse("SeTWelcome Hello  world")
	if !ok || c.RawArgs != "Hello  world" {
		t.Fatalf("text arguments changed: %+v", c)
	}
	for _, value := range []string{"0", "-1", "1 second", "367 days", "99999999999999999", "1 d extra"} {
		if _, err := Duration(strings.Fields(value)); err == nil {
			t.Errorf("accepted duration %q", value)
		}
	}
	for value, want := range map[string]time.Duration{"1": time.Minute, "2h": 2 * time.Hour, "3 weeks": 21 * 24 * time.Hour} {
		got, err := Duration(strings.Fields(value))
		if err != nil || got != want {
			t.Fatalf("duration %q: %v %v", value, got, err)
		}
	}
}
func TestRoleAndPermissionBoundaries(t *testing.T) {
	p := testPolicy()
	if err := mutateRole(&p, "demote", p.OwnerID, nil); err == nil {
		t.Fatal("owner demoted")
	}
	p.Members[2] = model.Member{Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_GROUP": true, "MANAGE_ROLES": true, "MANAGE_PERMISSIONS": true}}
	p.Members[3] = model.Member{Role: "VIP"}
	if !authorized(p, 2, "MANAGE_GROUP") || authorized(p, 2, "MANAGE_ROLES") || authorized(p, 2, "MANAGE_PERMISSIONS") {
		t.Fatal("Moderator owner-only grant boundary failed")
	}
	if !authorized(p, 3, "USE_ENTERTAINMENT") || authorized(p, 3, "MANAGE_GROUP") || authorized(p, 99, "MANAGE_GROUP") {
		t.Fatal("VIP/regular authorization failed")
	}
	if err := mutateRole(&p, "setvip", 2, nil); err == nil {
		t.Fatal("Moderator overwritten with VIP")
	}
	if err := mutateRole(&p, "exempt", 5, nil); err != nil {
		t.Fatal(err)
	}
	if !p.Members[5].Exemptions["MESSAGE_LIMIT"] || p.Members[5].Exemptions["LINK"] {
		t.Fatal("exemption scope wrong")
	}
	if err := mutateRole(&p, "remexempt", 5, nil); err != nil || len(p.Members[5].Exemptions) != 0 {
		t.Fatal("exemption removal failed")
	}
}
func TestFilterNormalizationAndMutation(t *testing.T) {
	p := testPolicy()
	if err := mutateFilter(&p, "addfilter", "  CAFÉ  "); err != nil {
		t.Fatal(err)
	}
	if err := mutateFilter(&p, "filterwarn", "cafe\u0301"); err != nil {
		t.Fatal(err)
	}
	if len(p.Filters) != 1 || p.Filters[0].Action != "WARN" || !p.Filters[0].Enabled {
		t.Fatalf("normalized update not reused: %+v", p.Filters)
	}
	if err := mutateFilter(&p, "remfilter", "Café"); err != nil || p.Filters[0].Enabled {
		t.Fatal("remove failed")
	}
	if err := mutateFilter(&p, "addfilter", strings.Repeat("a", 257)); err == nil {
		t.Fatal("unbounded term accepted")
	}
}
func TestCallbackVersionsAndTelegramSize(t *testing.T) {
	s := redisstate.Session{ID: strings.Repeat("a", 32), Version: 10000}
	for _, op := range []string{"finish", "guide", "help"} {
		data := callbackData(s, op, "123")
		if len(data) > 64 {
			t.Fatalf("callback exceeds Bot API limit: %s", data)
		}
		if _, _, ok := parseCallback(data, s); !ok {
			t.Fatal("valid callback rejected")
		}
	}
	p := testPolicy()
	p.Members[2] = model.Member{Role: "MODERATOR"}
	engine := Engine{}
	k := commandContext{scope: p.Scope, m: &telegram.Message{Chat: telegram.Chat{ID: p.ChatID}}}
	result := engine.upanel(k, s, p, 2)
	var payload struct {
		Markup struct {
			Rows [][]struct {
				Data string `json:"callback_data"`
			} `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	if err := json.Unmarshal(result.Actions[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	for _, row := range payload.Markup.Rows {
		for _, b := range row {
			if len(b.Data) > 64 {
				t.Fatalf("oversized panel callback %d: %s", len(b.Data), b.Data)
			}
		}
	}
	data := callbackData(s, "p", "0")
	s.Version++
	if _, _, ok := parseCallback(data, s); ok {
		t.Fatal("stale button accepted")
	}
	if _, _, ok := parseCallback("s:foreign:1:finish", s); ok {
		t.Fatal("foreign session accepted")
	}
}
func TestGuideNavigatesEveryCategory(t *testing.T) {
	e := Engine{}
	k := commandContext{m: &telegram.Message{Chat: telegram.Chat{ID: 1}}}
	s := redisstate.Session{ID: strings.Repeat("b", 32), Version: 1}
	for i, category := range guideCategories() {
		r := e.guidePage(k, s, i, 0)
		var payload struct {
			Text   string `json:"text"`
			Markup struct {
				Rows [][]struct {
					Text string `json:"text"`
					Data string `json:"callback_data"`
				} `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.Unmarshal(r.Actions[0].Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(payload.Text, category) {
			t.Fatalf("category %q missing", category)
		}
		back := false
		for _, row := range payload.Markup.Rows {
			for _, b := range row {
				if b.Text == "Back" {
					back = true
				}
				if len(b.Data) > 64 {
					t.Fatal("oversized guide callback")
				}
			}
		}
		if !back {
			t.Fatalf("category %q missing Back", category)
		}
	}
}
func TestUtilitiesCalendarFontsAndInviteValidation(t *testing.T) {
	calendar := monthCalendar(time.Date(2026, 2, 20, 12, 0, 0, 0, time.UTC))
	if !strings.Contains(calendar, "February 2026") || !strings.Contains(calendar, "23 24 25 26 27 28") || strings.Contains(calendar, "29") {
		t.Fatal(calendar)
	}
	fonts := fontVariants("Ab9 فارسی")
	if !strings.Contains(fonts, "𝐀𝐛𝟗") || strings.Count(fonts, "فارسی") != 3 {
		t.Fatal(fonts)
	}
	for _, link := range []string{"https://t.me/+secret", "https://telegram.me/joinchat/secret"} {
		if !validInviteLink(link) {
			t.Fatal(link)
		}
	}
	for _, link := range []string{"http://t.me/+secret", "https://evil.test/+a", "https://t.me.evil.test/+a", "https://user@t.me/+a", "https://t.me/+a#secret", "https://t.me/", "https://t.me/+a?x=1"} {
		if validInviteLink(link) {
			t.Fatal("unsafe link accepted:", link)
		}
	}
}
func TestUnregisteredIdentityRepliesUseUnscopedActions(t *testing.T) {
	e := Engine{BotID: 1}
	u := telegram.Update{ID: 5, Message: &telegram.Message{ID: 5, Text: "gpid", From: &model.User{ID: 2}, Chat: telegram.Chat{ID: -1000, Type: "supergroup"}}}
	r, err := e.Handle(context.Background(), u)
	if err != nil || len(r.Actions) != 1 || r.Actions[0].ChatID != 0 {
		t.Fatalf("gpid action references unregistered group: %+v %v", r, err)
	}
	u.Message.Text = "time"
	u.Message.Chat = telegram.Chat{ID: 2, Type: "private"}
	r, err = e.Handle(context.Background(), u)
	if err != nil || len(r.Actions) != 1 || r.Actions[0].ChatID != 0 {
		t.Fatalf("private action references group assignment: %+v %v", r, err)
	}
}

func TestPackNameStableAndBounded(t *testing.T) {
	username := strings.Repeat("a", 28) + "_bot"
	first, err := packName(1, 2, 3, username)
	if err != nil {
		t.Fatal(err)
	}
	again, err := packName(1, 2, 3, username)
	if err != nil || first != again || len(first) != 64 {
		t.Fatal(first, again, err)
	}
	other, _ := packName(1, 2, 4, username)
	if first == other {
		t.Fatal("new command reuses previous pack name")
	}
	for _, invalid := range []string{"", "abc", "evil/bot", strings.Repeat("a", 33)} {
		if _, err := packName(1, 2, 3, invalid); err == nil {
			t.Fatal("invalid bot username accepted")
		}
	}
}

func TestDenialObservabilityOmitsMessageAndIdentityDetails(t *testing.T) {
	var logs bytes.Buffer
	metrics := &telemetry.Metrics{}
	e := Engine{Logger: telemetry.Logger(&logs, "INFO"), Metrics: metrics}
	k := commandContext{scope: model.Scope{BotID: 100, ChatID: -100}, actor: 42, u: telegram.Update{ID: 22}, m: &telegram.Message{Chat: telegram.Chat{ID: -100}, Text: "SECRET private message"}, c: Command{Name: "SetRules", RawArgs: "SECRET private rules"}}
	r, err := e.deniedOrError(context.Background(), k, errDenied)
	if err != nil || commandReply(t, r) != "Permission denied." {
		t.Fatal(r, err)
	}
	text := logs.String()
	if !strings.Contains(text, "command.authorization.denied") || strings.Contains(text, "SECRET") || strings.Contains(text, "SetRules") || strings.Contains(text, "actor") {
		t.Fatal(text)
	}
	recorder := httptest.NewRecorder()
	metrics.ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(recorder.Body.String(), "command_authorization_denials_total 1") {
		t.Fatal(recorder.Body.String())
	}
}
func TestTelegramTextChunksRespectUTF16Limit(t *testing.T) {
	input := strings.Repeat("🙂", 5000) + strings.Repeat("a", 3000)
	chunks := telegramTextChunks(input, 3500)
	if strings.Join(chunks, "") != input {
		t.Fatal("text content lost")
	}
	for _, chunk := range chunks {
		units := 0
		for _, r := range chunk {
			units++
			if r > 0xFFFF {
				units++
			}
		}
		if units > 3500 {
			t.Fatal("Telegram text limit exceeded", units)
		}
	}
}
