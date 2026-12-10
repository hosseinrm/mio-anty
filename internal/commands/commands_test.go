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
func TestGroupLockParameters(t *testing.T) {
	first := json.RawMessage(`{"can_send_messages":true,"can_send_polls":true}`)
	second := json.RawMessage(`{"can_send_messages":true,"can_send_polls":false}`)

	// Initial lock on an existing DB row with empty `{}` parameters must capture fresh permissions.
	lock := model.Lock{Enabled: true, Parameters: json.RawMessage(`{}`)}
	if err := updateGroupLockParameters(&lock, true, false, first); err != nil {
		t.Fatal(err)
	}
	if !hasSavedGroupPermissions(lock.Parameters) || !strings.Contains(string(lock.Parameters), `"can_send_polls":true`) {
		t.Fatalf("expected fresh previous_permissions, got %s", lock.Parameters)
	}

	// Unlock succeeds when previous_permissions exists, and rejects missing/null states.
	if err := updateGroupLockParameters(&lock, false, true, nil); err != nil {
		t.Fatal(err)
	}
	empty := model.Lock{Parameters: json.RawMessage(`{}`)}
	if err := updateGroupLockParameters(&empty, false, true, nil); err == nil {
		t.Fatal("unlock accepted empty saved permissions")
	}
	nullPrev := model.Lock{Parameters: json.RawMessage(`{"previous_permissions":null}`)}
	if err := updateGroupLockParameters(&nullPrev, false, true, nil); err == nil {
		t.Fatal("unlock accepted null saved permissions")
	}

	// Re-locking after unlock (wasEnabled=false) must overwrite stale previous_permissions with current group state.
	if err := updateGroupLockParameters(&lock, true, false, second); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lock.Parameters), `"can_send_polls":false`) {
		t.Fatalf("re-lock retained stale previous_permissions: %s", lock.Parameters)
	}

	// Updating an already-locked group (wasEnabled=true) must keep existing pre-lock permissions.
	lockedAgain := json.RawMessage(`{"can_send_messages":false}`)
	if err := updateGroupLockParameters(&lock, true, true, lockedAgain); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lock.Parameters), `"can_send_polls":false`) {
		t.Fatalf("already-locked update overwrote saved previous_permissions: %s", lock.Parameters)
	}
}

func TestParserUndocumentedCommandsAndDurationBounds(t *testing.T) {
	for _, unknown := range []string{"", "   ", "/unknown", "LockDown all", "panel", "fortune", "autoclean", "hello world"} {
		if c, ok := Parse(unknown); ok {
			t.Fatalf("undocumented command accepted: %q -> %+v", unknown, c)
		}
	}
	for input, want := range map[string]string{
		"AUTOCLEAN   STATS":      "autoclean stats",
		"Fortune\tTelling extra": "fortune telling",
		"/START":                 "/start",
		"  gpid  ":               "gpid",
	} {
		c, ok := Parse(input)
		if !ok || c.Name != want {
			t.Fatalf("Parse(%q) = (%+v, %t), want %q", input, c, ok, want)
		}
	}
	for value, want := range map[string]time.Duration{
		"1m":        time.Minute,
		"5 minutes": 5 * time.Minute,
		"1 hours":   time.Hour,
		"366 days":  366 * 24 * time.Hour,
		"52 w":      52 * 7 * 24 * time.Hour,
	} {
		got, err := Duration(strings.Fields(value))
		if err != nil || got != want {
			t.Fatalf("Duration(%q) = (%v, %v), want %v", value, got, err, want)
		}
	}
}

func TestExpiredTemporaryRolesOverlaysAndUPanel(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Minute)
	future := now.Add(time.Hour)

	if got := effectiveRole(model.Member{}, now); got != "REGULAR" {
		t.Fatalf("empty role = %q, want REGULAR", got)
	}
	if got := effectiveRole(model.Member{Role: "MODERATOR", ExpiresAt: &past}, now); got != "REGULAR" {
		t.Fatalf("expired moderator = %q, want REGULAR", got)
	}
	if got := effectiveRole(model.Member{Role: "MODERATOR", ExpiresAt: &now}, now); got != "REGULAR" {
		t.Fatalf("boundary-expired moderator = %q, want REGULAR", got)
	}
	if got := effectiveRole(model.Member{Role: "MODERATOR", ExpiresAt: &future}, now); got != "MODERATOR" {
		t.Fatalf("active temp moderator = %q, want MODERATOR", got)
	}

	p := testPolicy()
	p.Members[10] = model.Member{
		Role:              "MODERATOR",
		ExpiresAt:         &past,
		Permissions:       map[string]bool{"MANAGE_LOCKS": true},
		PermissionExpires: map[string]time.Time{"MANAGE_LOCKS": future},
	}
	p.Members[11] = model.Member{
		Role:              "MODERATOR",
		ExpiresAt:         &future,
		Permissions:       map[string]bool{"MANAGE_LOCKS": true, "MANAGE_FILTERS": true},
		PermissionExpires: map[string]time.Time{"MANAGE_LOCKS": past, "MANAGE_FILTERS": future},
	}
	p.Members[12] = model.Member{
		Role:      "VIP",
		ExpiresAt: &past,
	}
	p.Members[13] = model.Member{
		Role:      "VIP",
		ExpiresAt: &future,
	}
	p.Members[14] = model.Member{
		Role:             "REGULAR",
		Exemptions:       map[string]bool{"MESSAGE_LIMIT": true},
		ExemptionExpires: map[string]time.Time{"MESSAGE_LIMIT": past},
	}
	p.Members[15] = model.Member{
		Role:             "REGULAR",
		Exemptions:       map[string]bool{"MESSAGE_LIMIT": true},
		ExemptionExpires: map[string]time.Time{"MESSAGE_LIMIT": future},
	}

	if authorizedAt(p, 10, "MANAGE_LOCKS", now) {
		t.Fatal("expired temp moderator remained authorized")
	}
	if authorizedAt(p, 11, "MANAGE_LOCKS", now) {
		t.Fatal("expired permission overlay remained authorized")
	}
	if !authorizedAt(p, 11, "MANAGE_FILTERS", now) {
		t.Fatal("active temp moderator permission denied")
	}
	if authorizedAt(p, 12, "USE_ENTERTAINMENT", now) {
		t.Fatal("expired VIP retained entertainment access")
	}
	if !authorizedAt(p, 13, "USE_ENTERTAINMENT", now) || authorizedAt(p, 13, "MANAGE_LOCKS", now) {
		t.Fatal("active VIP authorization mismatch")
	}
	if hasActiveExemptions(p.Members[14], now) {
		t.Fatal("expired exemption reported active")
	}
	if !hasActiveExemptions(p.Members[15], now) {
		t.Fatal("active exemption reported inactive")
	}

	// Expired temporary moderator can transition directly to VIP and must have stale moderator permissions cleared.
	if err := mutateRoleAt(&p, "setvip", 10, nil, now); err != nil {
		t.Fatalf("expired temp mod to VIP failed: %v", err)
	}
	if p.Members[10].Role != "VIP" || len(p.Members[10].Permissions) != 0 || len(p.Members[10].PermissionExpires) != 0 {
		t.Fatalf("stale moderator permissions retained on VIP transition: %+v", p.Members[10])
	}

	// Demoting an active moderator must clear Permissions and PermissionExpires.
	if err := mutateRoleAt(&p, "demote", 11, nil, now); err != nil {
		t.Fatalf("demote failed: %v", err)
	}
	if p.Members[11].Role != "REGULAR" || p.Members[11].ExpiresAt != nil || len(p.Members[11].Permissions) != 0 || len(p.Members[11].PermissionExpires) != 0 {
		t.Fatalf("demote left residual state: %+v", p.Members[11])
	}

	// RemExempt must clear Exemptions and ExemptionExpires.
	if err := mutateRoleAt(&p, "remexempt", 15, nil, now); err != nil {
		t.Fatalf("remexempt failed: %v", err)
	}
	if len(p.Members[15].Exemptions) != 0 || len(p.Members[15].ExemptionExpires) != 0 {
		t.Fatalf("remexempt left residual state: %+v", p.Members[15])
	}

	// UPanel for an expired temporary moderator must not render moderator management permission toggles.
	p.Members[20] = model.Member{Role: "MODERATOR", ExpiresAt: &past}
	engine := Engine{BotID: 100}
	s := redisstate.Session{ID: strings.Repeat("c", 32), Version: 1}
	k := commandContext{scope: p.Scope, m: &telegram.Message{Chat: telegram.Chat{ID: p.ChatID}}}
	res := engine.upanel(k, s, p, 20)
	var payload struct {
		Text   string `json:"text"`
		Markup struct {
			Rows [][]struct {
				Data string `json:"callback_data"`
			} `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	if err := json.Unmarshal(res.Actions[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload.Text, "(REGULAR)") {
		t.Fatalf("expected expired moderator UPanel header to show REGULAR, got %q", payload.Text)
	}
	for _, row := range payload.Markup.Rows {
		for _, btn := range row {
			if strings.Contains(btn.Data, ":p:") {
				t.Fatalf("expired moderator UPanel exposed management permission toggle: %s", btn.Data)
			}
		}
	}
}

func TestEngineNilDependenciesAndEdgeSafeguards(t *testing.T) {
	ctx := context.Background()
	var nilEngine *Engine
	if r, err := nilEngine.Handle(ctx, telegram.Update{ID: 1}); err != nil || r.Handled {
		t.Fatalf("nil engine Handle = (%+v, %v)", r, err)
	}
	zeroBot := &Engine{BotID: 0}
	if r, err := zeroBot.Handle(ctx, telegram.Update{ID: 2, Message: &telegram.Message{ID: 1, Text: "gpid", From: &model.User{ID: 2}, Chat: telegram.Chat{ID: -100, Type: "supergroup"}}}); err != nil || r.Handled {
		t.Fatalf("zero BotID Handle = (%+v, %v)", r, err)
	}

	// Private /start and registration with nil Redis/Telegram fail safely without panicking.
	e := &Engine{BotID: 10}
	startRes, err := e.Handle(ctx, telegram.Update{ID: 3, Message: &telegram.Message{ID: 2, Text: "/start", From: &model.User{ID: 7}, Chat: telegram.Chat{ID: 7, Type: "private"}}})
	if err != nil || !startRes.Handled || !strings.Contains(commandReply(t, startRes), "temporarily unavailable") {
		t.Fatalf("nil Redis /start = (%+v, %v)", startRes, err)
	}
	regRes, err := e.Handle(ctx, telegram.Update{ID: 4, Message: &telegram.Message{ID: 3, Text: "-100999", From: &model.User{ID: 7}, Chat: telegram.Chat{ID: 7, Type: "private"}}})
	if err != nil || !regRes.Handled || !strings.Contains(commandReply(t, regRes), "verification failed") {
		t.Fatalf("nil Telegram register = (%+v, %v)", regRes, err)
	}
	delASLRes, err := e.Handle(ctx, telegram.Update{ID: 5, Message: &telegram.Message{ID: 4, Text: "DelASL", From: &model.User{ID: 7}, Chat: telegram.Chat{ID: 7, Type: "private"}}})
	if err == nil || delASLRes.Handled {
		t.Fatalf("nil Store DelASL expected error, got (%+v, %v)", delASLRes, err)
	}
	if _, _, err := e.target(ctx, commandContext{scope: model.Scope{BotID: 10, ChatID: -100}, m: &telegram.Message{Reply: &telegram.Message{From: &model.User{ID: 9}}}}); err == nil {
		t.Fatal("nil Telegram target verification succeeded")
	}
	if _, err := e.groupPermissions(ctx, commandContext{scope: model.Scope{BotID: 10, ChatID: -100}}); err == nil {
		t.Fatal("nil Telegram groupPermissions succeeded")
	}

	// guidePage rejects out-of-bounds categories cleanly.
	gp := e.guidePage(commandContext{m: &telegram.Message{Chat: telegram.Chat{ID: 7}}}, redisstate.Session{ID: "x", Version: 1}, -1, 0)
	if !strings.Contains(commandReply(t, gp), "Invalid help category") {
		t.Fatalf("unexpected negative category reply: %s", commandReply(t, gp))
	}
	gp = e.guidePage(commandContext{m: &telegram.Message{Chat: telegram.Chat{ID: 7}}}, redisstate.Session{ID: "x", Version: 1}, 999, 0)
	if !strings.Contains(commandReply(t, gp), "Invalid help category") {
		t.Fatalf("unexpected overflow category reply: %s", commandReply(t, gp))
	}

	// telegramTextChunks handles degenerate limits and empty strings without looping.
	if chunks := telegramTextChunks("", 3500); len(chunks) != 1 || chunks[0] != "No text is available." {
		t.Fatalf("empty chunks = %+v", chunks)
	}
	if chunks := telegramTextChunks("🙂abc", 0); strings.Join(chunks, "") != "🙂abc" {
		t.Fatalf("zero-limit chunks = %+v", chunks)
	}
	if chunks := telegramTextChunks("🙂abc", 1); strings.Join(chunks, "") != "🙂abc" {
		t.Fatalf("one-limit chunks = %+v", chunks)
	}
}

func TestPolicyHelpersFiltersLinksAndDeletableWindow(t *testing.T) {
	if n, err := integer([]string{"42"}, 1, 100); err != nil || n != 42 {
		t.Fatalf("integer(42) = (%d, %v)", n, err)
	}
	for _, bad := range [][]string{{}, {"1", "2"}, {"0"}, {"101"}, {"abc"}} {
		if _, err := integer(bad, 1, 100); err == nil {
			t.Fatalf("integer(%v) unexpectedly succeeded", bad)
		}
	}
	if on, err := onoff([]string{"ON"}); err != nil || !on {
		t.Fatalf("onoff(ON) = (%t, %v)", on, err)
	}
	if on, err := onoff([]string{"off"}); err != nil || on {
		t.Fatalf("onoff(off) = (%t, %v)", on, err)
	}
	for _, bad := range [][]string{{}, {"yes"}, {"on", "off"}} {
		if _, err := onoff(bad); err == nil {
			t.Fatalf("onoff(%v) unexpectedly succeeded", bad)
		}
	}

	p := testPolicy()
	if err := mutateFilter(&p, "filterban", "spamword"); err != nil || p.Filters[0].Action != "BAN" {
		t.Fatalf("filterban failed: %+v %v", p.Filters, err)
	}
	if err := mutateFilter(&p, "filtermute", "SPAMWORD"); err != nil || len(p.Filters) != 1 || p.Filters[0].Action != "MUTE" {
		t.Fatalf("filtermute failed: %+v %v", p.Filters, err)
	}
	if err := mutateFilter(&p, "unknownfilter", "spamword"); err == nil {
		t.Fatal("invalid filter action accepted")
	}
	if err := mutateFilter(&p, "addfilter", "   "); err == nil {
		t.Fatal("blank filter term accepted")
	}

	for _, unsafe := range []string{"https://t.me/+foo bar", "https://t.me/+foo\nbar", "https://t.me/joinchat/a\tb"} {
		if validInviteLink(unsafe) {
			t.Fatalf("whitespace invite link accepted: %q", unsafe)
		}
	}

	now := time.Now()
	if !messageDeletable(&telegram.Message{ID: 1, Date: now.Add(-time.Hour).Unix()}) {
		t.Fatal("recent message should be deletable")
	}
	if messageDeletable(&telegram.Message{ID: 1, Date: now.Add(-49 * time.Hour).Unix()}) {
		t.Fatal("message older than 48h should not be deletable")
	}
	if messageDeletable(&telegram.Message{ID: 1, Date: now.Add(5 * time.Minute).Unix()}) {
		t.Fatal("far-future message should not be deletable")
	}
	if messageDeletable(nil) || messageDeletable(&telegram.Message{ID: 0, Date: now.Unix()}) {
		t.Fatal("invalid message should not be deletable")
	}

	for _, kind := range []string{"FILTER", "WELCOME_TEXT", "FORCE_ADD_TEXT", "FORCE_JOIN_TEXT", "RULES", "LINK", "WELCOME_MEDIA", "ANSWER"} {
		if !inputSession(kind) {
			t.Fatalf("expected inputSession(%q) == true", kind)
		}
	}
	for _, kind := range []string{"MENU", "UPANEL", "GROUP", ""} {
		if inputSession(kind) {
			t.Fatalf("expected inputSession(%q) == false", kind)
		}
	}
}

func TestExemptTransitionCleanupAndPrivateSessionPriority(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)

	// T-F03: transitioning EXEMPT -> MODERATOR clears stale Exemptions and ExemptionExpires.
	p := testPolicy()
	if err := mutateRoleAt(&p, "exempt", 5, nil, now); err != nil {
		t.Fatalf("exempt failed: %v", err)
	}
	m := p.Members[5]
	m.ExemptionExpires = map[string]time.Time{"MESSAGE_LIMIT": future}
	p.Members[5] = m
	if err := mutateRoleAt(&p, "promote", 5, nil, now); err != nil {
		t.Fatalf("promote from exempt failed: %v", err)
	}
	if p.Members[5].Role != "MODERATOR" || len(p.Members[5].Exemptions) != 0 || len(p.Members[5].ExemptionExpires) != 0 {
		t.Fatalf("promote retained stale exemptions: %+v", p.Members[5])
	}

	// T-F03: transitioning EXEMPT -> VIP clears stale Exemptions and ExemptionExpires.
	if err := mutateRoleAt(&p, "exempt", 6, nil, now); err != nil {
		t.Fatalf("exempt user 6 failed: %v", err)
	}
	m6 := p.Members[6]
	m6.ExemptionExpires = map[string]time.Time{"FORCE_ADD": future}
	p.Members[6] = m6
	if err := mutateRoleAt(&p, "setvip", 6, nil, now); err != nil {
		t.Fatalf("setvip from exempt failed: %v", err)
	}
	if p.Members[6].Role != "VIP" || len(p.Members[6].Exemptions) != 0 || len(p.Members[6].ExemptionExpires) != 0 {
		t.Fatalf("setvip retained stale exemptions: %+v", p.Members[6])
	}

	// T-G03: active input sessions in private chat must NOT be hijacked by group registration.
	if group, ok := shouldRegisterPrivateGroup("private", "-100123456", true); ok || group != 0 {
		t.Fatalf("active input session hijacked by private group registration: (%d, %v)", group, ok)
	}
	if group, ok := shouldRegisterPrivateGroup("private", " -100123456 ", false); !ok || group != -100123456 {
		t.Fatalf("private registration without session = (%d, %v), want (-100123456, true)", group, ok)
	}
	if _, ok := shouldRegisterPrivateGroup("supergroup", "-100123456", false); ok {
		t.Fatal("supergroup negative integer triggered private registration")
	}
	if _, ok := shouldRegisterPrivateGroup("private", "12345", false); ok {
		t.Fatal("positive integer triggered private registration")
	}
}
