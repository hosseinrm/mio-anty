package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
)

func commandTestEnv(t *testing.T, key string) string {
	t.Helper()
	value := os.Getenv(key)
	if path := os.Getenv(key + "_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		value = strings.TrimSpace(string(b))
	}
	return value
}

type commandFixture struct {
	engine        *Engine
	scope         model.Scope
	owner, target int64
	next          atomic.Int64
}

func fixture(t *testing.T) *commandFixture {
	t.Helper()
	database := commandTestEnv(t, "TEST_DATABASE_URL")
	migration := commandTestEnv(t, "TEST_MIGRATION_DATABASE_URL")
	redis := commandTestEnv(t, "TEST_REDIS_ADDR")
	if database == "" || migration == "" || redis == "" {
		t.Skip("requires isolated PostgreSQL and Redis command test services")
	}
	ctx := context.Background()
	if err := store.Migrate(ctx, migration); err != nil {
		t.Fatal(err)
	}
	databaseStore, err := store.Open(ctx, database, 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(databaseStore.Close)
	if err = databaseStore.SetEncryptionKey(bytes.Repeat([]byte{7}, 32)); err != nil {
		t.Fatal(err)
	}
	bot := time.Now().UnixNano()%1000000000000000 + 1000
	f := &commandFixture{scope: model.Scope{BotID: bot, ChatID: -bot}, owner: bot + 1, target: bot + 2}
	if err = databaseStore.EnsureBot(ctx, bot, "command-fixture"); err != nil {
		t.Fatal(err)
	}
	if err = databaseStore.Register(ctx, f.scope, model.User{ID: f.owner, FirstName: "Owner"}, "Command fixture", map[string]bool{"DELETE_MESSAGES": true, "RESTRICT_MEMBERS": true, "INVITE_USERS": true, "PIN_MESSAGES": true, "CHANGE_INFO": true}); err != nil {
		t.Fatal(err)
	}
	runtime := redisstate.New(redis, commandTestEnv(t, "TEST_REDIS_USER"), commandTestEnv(t, "TEST_REDIS_PASSWORD"), 8)
	t.Cleanup(func() { _ = runtime.Close() })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]json.RawMessage
		if json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("invalid Telegram request")
			http.Error(w, "bad", 400)
			return
		}
		var result any
		switch method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]; method {
		case "getMe":
			result = model.User{ID: bot, IsBot: true, Username: "fixture_test_bot"}
		case "getChatMember":
			var user int64
			_ = json.Unmarshal(payload["user_id"], &user)
			status := "member"
			if user == f.owner {
				status = "creator"
			}
			if user == bot {
				status = "administrator"
			}
			result = map[string]any{"user": model.User{ID: user, FirstName: "Known"}, "status": status}
		case "getChat":
			result = map[string]any{"id": f.scope.ChatID, "type": "supergroup", "title": "Command fixture", "permissions": map[string]bool{"can_send_messages": true, "can_send_photos": false}}
		case "getUserProfilePhotos":
			result = map[string]any{"total_count": 3, "photos": [][]map[string]string{{{"file_id": "telegram-photo-small"}, {"file_id": "telegram-photo-large"}}}}
		default:
			t.Errorf("unexpected Telegram read %s", method)
			http.Error(w, "unsupported", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(server.Close)
	client := telegram.New("fixture-token", server.URL)
	t.Cleanup(client.Close)
	f.engine = &Engine{Store: databaseStore, Redis: runtime, Telegram: client, BotID: bot}
	f.next.Store(100)
	return f
}
func (f *commandFixture) message(text string) telegram.Update {
	id := f.next.Add(1)
	return telegram.Update{ID: id, Message: &telegram.Message{ID: id, Date: time.Now().Unix(), Chat: telegram.Chat{ID: f.scope.ChatID, Type: "supergroup"}, From: &model.User{ID: f.owner}, Text: text}}
}
func (f *commandFixture) handle(t *testing.T, u telegram.Update) Result {
	t.Helper()
	r, err := f.engine.Handle(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Handled {
		t.Fatalf("unhandled update %+v", u)
	}
	return r
}
func commandReply(t *testing.T, r Result) string {
	t.Helper()
	if len(r.Actions) == 0 {
		return ""
	}
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(r.Actions[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	return p.Text
}
func TestCommandsPostgresPolicyModerationUtilities(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	for _, text := range []string{"Lock Link", "LimitCount 3", "LimitTime 30", "Limit On", "SetRules Be kind", "SetWelcome Hello !firstname!", "Welcome On", "SetWelcomeTime 25", "SetNickname Captain", "SetWarn 4", "SetWarnMute", "Exempt " + fmt.Sprint(f.target), "AddFilter CAFÉ", "FilterWarn cafe\u0301"} {
		r := f.handle(t, f.message(text))
		if !r.Saved {
			t.Fatalf("mutation %q failed: %s", text, commandReply(t, r))
		}
	}
	p, err := f.engine.Store.LoadPolicy(ctx, f.scope)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Locks["LINK"].Enabled || p.Limit.Count != 3 || !p.Limit.Enabled || len(p.Filters) != 1 || p.Filters[0].Action != "WARN" {
		t.Fatalf("policy mutation mismatch: %+v", p)
	}
	var welcome store.WelcomeConfig
	if err = json.Unmarshal(p.Settings["WELCOME"], &welcome); err != nil || !welcome.Enabled || welcome.Text != "Hello !firstname!" || welcome.DeleteAfterSeconds != 25 {
		t.Fatalf("canonical welcome mismatch: %+v %v", welcome, err)
	}
	var warning store.WarningConfig
	if err = json.Unmarshal(p.Settings["WARNING"], &warning); err != nil || warning.Threshold != 4 || warning.Action != "MUTE" {
		t.Fatalf("warning mismatch: %+v %v", warning, err)
	}
	if got := commandReply(t, f.handle(t, f.message("ExemptList"))); !strings.Contains(got, fmt.Sprint(f.target)) {
		t.Fatal("persisted feature exemptions missing from ExemptList:", got)
	}
	if r := f.handle(t, f.message("Clean ExemptList")); !r.Saved {
		t.Fatal(commandReply(t, r))
	}
	if got := commandReply(t, f.handle(t, f.message("Nickname"))); got != "Captain" {
		t.Fatal(got)
	}
	for _, text := range []string{"Clean FilterList", "Clean Nicknames", "DelRules"} {
		if r := f.handle(t, f.message(text)); !r.Saved {
			t.Fatal(commandReply(t, r))
		}
	}
	for _, text := range []string{"Font Hello", "Date", "Time", "Stats", "Stats 30", "WeeklyStats", "TotalStats", "AddStats"} {
		if got := commandReply(t, f.handle(t, f.message(text))); got == "" {
			t.Fatalf("empty %s", text)
		}
	}
	u := f.message("Ban " + fmt.Sprint(f.target))
	f.handle(t, u)
	f.handle(t, u)
	rows, err := f.engine.Store.ListRestrictions(ctx, f.scope, "BAN")
	if err != nil || len(rows) != 1 || rows[0].UserID != f.target {
		t.Fatalf("durable ban/dedup mismatch: %+v %v", rows, err)
	}
	f.handle(t, f.message("UnBan "+fmt.Sprint(f.target)))
	f.handle(t, f.message("Warn "+fmt.Sprint(f.target)))
	warnings, err := f.engine.Store.ListWarnings(ctx, f.scope)
	if err != nil || len(warnings) != 1 || warnings[0].Count != 1 {
		t.Fatalf("warning record missing %+v %v", warnings, err)
	}
	f.handle(t, f.message("Clean WarnList"))
	warnings, err = f.engine.Store.ListWarnings(ctx, f.scope)
	if err != nil || len(warnings) != 0 {
		t.Fatal(warnings, err)
	}
	link := "https://t.me/+fixture-invitation"
	f.handle(t, f.message("SetLink "+link))
	if got := commandReply(t, f.handle(t, f.message("Link"))); got != link {
		t.Fatal(got)
	}
	f.handle(t, f.message("DelLink"))
	photo := f.message("GetPro 3")
	r := f.handle(t, photo)
	if len(r.Actions) != 1 || r.Actions[0].Method != "sendPhoto" || !bytes.Contains(r.Actions[0].Payload, []byte("telegram-photo-large")) {
		t.Fatalf("profile read/send mismatch %+v", r)
	}
	convert := f.message("ToPhoto")
	convert.Message.Reply = &telegram.Message{Sticker: &telegram.Sticker{ID: "static-webp"}}
	r = f.handle(t, convert)
	if len(r.Actions) != 1 || r.Actions[0].Method != "sendPhoto" || !bytes.Contains(r.Actions[0].Payload, []byte("sticker_file_id")) {
		t.Fatal("static sticker conversion intent missing", r)
	}
	convert.ID = f.next.Add(1)
	convert.Message.Reply.Sticker.Animated = true
	if got := commandReply(t, f.handle(t, convert)); !strings.Contains(got, "frame renderer") {
		t.Fatal(got)
	}
	setPhoto := f.message("SetPhoto")
	setPhoto.Message.Reply = &telegram.Message{Photo: []telegram.File{{ID: "desired-photo"}}}
	r = f.handle(t, setPhoto)
	if len(r.Actions) != 2 || r.Actions[1].Method != "setChatPhoto" || !bytes.Contains(r.Actions[1].Payload, []byte("photo_file_id")) {
		t.Fatalf("photo workflow mismatch %+v", r)
	}
	pin := f.message("Pin 2")
	pin.Message.Reply = &telegram.Message{ID: 77, Chat: pin.Message.Chat}
	r = f.handle(t, pin)
	if len(r.Jobs) != 1 || r.Jobs[0].Type != "UNPIN_MESSAGE" {
		t.Fatalf("timed pin job mismatch: %+v", r)
	}
}
func TestCommandsRedisUPanelCASAndFreshAuthorization(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	if _, err := f.engine.Store.ChangePolicy(ctx, f.scope, f.owner, "fixture-mod", func(p *model.Policy) error { p.Members[f.target] = model.Member{Role: "MODERATOR"}; return nil }); err != nil {
		t.Fatal(err)
	}
	f.handle(t, f.message("UPanel "+fmt.Sprint(f.target)))
	s, err := f.engine.Redis.GetSession(ctx, f.scope.BotID, f.owner, f.scope.ChatID)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := f.engine.Store.LoadPolicy(ctx, f.scope)
	before := p.Revision
	data := callbackData(s, "p", "0")
	callback := func(id int64) telegram.Update {
		return telegram.Update{ID: id, Callback: &telegram.Callback{ID: fmt.Sprint(id), From: model.User{ID: f.owner}, Message: &telegram.Message{ID: 90, Chat: telegram.Chat{ID: f.scope.ChatID, Type: "supergroup"}}, Data: data}}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := int64(0); i < 2; i++ {
		wg.Add(1)
		go func(id int64) { defer wg.Done(); _, err := f.engine.Handle(ctx, callback(id)); errs <- err }(500 + i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err = f.engine.Store.LoadPolicy(ctx, f.scope)
	if err != nil || p.Revision != before+1 || !p.Members[f.target].Permissions["MANAGE_GROUP"] {
		t.Fatalf("CAS did not enforce single mutation: %+v %v", p, err)
	}
	f.handle(t, callback(503))
	p, _ = f.engine.Store.LoadPolicy(ctx, f.scope)
	if p.Revision != before+1 {
		t.Fatal("replayed callback mutated PG")
	}
	// A forged owner-only panel belonging to a Moderator never grants authority.
	fake, err := f.engine.Redis.StartSession(ctx, redisstate.Session{Scope: f.scope, UserID: f.target, ContextChatID: f.scope.ChatID, Kind: "UPANEL", Step: "EDIT", Data: json.RawMessage(fmt.Sprintf(`{"target":%d}`, f.target))})
	if err != nil {
		t.Fatal(err)
	}
	forged := callback(504)
	forged.Callback.From.ID = f.target
	forged.Callback.Data = callbackData(fake, "p", "1")
	if got := commandReply(t, f.handle(t, forged)); got != "Permission denied." {
		t.Fatal(got)
	}
	p, _ = f.engine.Store.LoadPolicy(ctx, f.scope)
	if p.Revision != before+1 {
		t.Fatal("forged Moderator panel mutated PG")
	}
}
func TestCommandsRedisAnswerWorkflowAndIsolation(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	f.handle(t, f.message("SetAnswer"))
	s, err := f.engine.Redis.GetSession(ctx, f.scope.BotID, f.owner, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	callback := telegram.Update{ID: 600, Callback: &telegram.Callback{ID: "audience", From: model.User{ID: f.owner}, Message: &telegram.Message{Chat: telegram.Chat{ID: f.owner, Type: "private"}}, Data: callbackData(s, "audience", "owners")}}
	forged := callback
	forged.Callback = &telegram.Callback{ID: "forged", From: model.User{ID: f.target}, Message: callback.Callback.Message, Data: callback.Callback.Data}
	f.handle(t, forged)
	after, _ := f.engine.Redis.GetSession(ctx, f.scope.BotID, f.owner, f.owner)
	if after.Version != s.Version || after.Step != "AUDIENCE" {
		t.Fatal("foreign user changed answer session")
	}
	f.handle(t, callback)
	trigger := f.message("time")
	trigger.Message.Chat = telegram.Chat{ID: f.owner, Type: "private"}
	f.handle(t, trigger)
	after, _ = f.engine.Redis.GetSession(ctx, f.scope.BotID, f.owner, f.owner)
	if after.Step != "RESPONSE" {
		t.Fatal("known command was not accepted as trigger text")
	}
	wrong := callback
	wrong.ID = 601
	wrong.Callback = &telegram.Callback{ID: "wrong-step", From: model.User{ID: f.owner}, Message: callback.Callback.Message, Data: callbackData(after, "audience", "all")}
	f.handle(t, wrong)
	unchanged, _ := f.engine.Redis.GetSession(ctx, f.scope.BotID, f.owner, f.owner)
	if unchanged.Version != after.Version || unchanged.Step != "RESPONSE" {
		t.Fatal("wrong-step audience advanced answer session")
	}
	response := f.message("Font hello")
	response.Message.Chat = trigger.Message.Chat
	f.handle(t, response)
	p, err := f.engine.Store.LoadPolicy(ctx, f.scope)
	if err != nil {
		t.Fatal(err)
	}
	var answers []store.AutoAnswer
	if err = json.Unmarshal(p.Settings["AUTO_ANSWERS"], &answers); err != nil || len(answers) != 1 || answers[0].Audience != "OWNERS_ONLY" || answers[0].Trigger != "time" || answers[0].Responses[0].Text != "Font hello" {
		t.Fatalf("canonical answer mismatch: %+v %v", answers, err)
	}
}

func TestCommandsStickerPackDurabilityAndOwnership(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	finish := func(method, status string) {
		t.Helper()
		for i := 0; i < 20; i++ {
			actions, err := f.engine.Store.ClaimActions(ctx, "pack-test", time.Minute, 1)
			if err != nil {
				t.Fatal(err)
			}
			if len(actions) == 0 {
				t.Fatalf("no queued %s action", method)
			}
			action := actions[0]
			attempt, err := f.engine.Store.StartAttempt(ctx, action)
			if err != nil {
				t.Fatal(err)
			}
			outcome := store.ActionOutcome{Status: "SUCCEEDED"}
			if action.Method == method {
				outcome.Status = status
				outcome.StickerFileID = "known-sticker"
				outcome.StickerUniqueID = "known-unique"
			}
			if err = f.engine.Store.FinishAction(ctx, action, attempt, outcome); err != nil {
				t.Fatal(err)
			}
			if action.Method == method {
				return
			}
		}
		t.Fatal("pack action not reached")
	}
	create := f.message("CreatePack")
	create.Message.Reply = &telegram.Message{Sticker: &telegram.Sticker{ID: "known-sticker", UniqueID: "known-unique", Emoji: "🙂"}}
	f.handle(t, create)
	f.handle(t, create)
	packs, err := f.engine.Store.ListPacks(ctx, f.scope.BotID, f.owner)
	if err != nil || len(packs) != 1 || packs[0].Status != "CREATING" {
		t.Fatalf("pack intent/dedup mismatch: %+v %v", packs, err)
	}
	name := packs[0].Name
	finish("createNewStickerSet", "SUCCEEDED")
	packs, err = f.engine.Store.ListPacks(ctx, f.scope.BotID, f.owner)
	if err != nil || packs[0].Status != "ACTIVE" {
		t.Fatalf("pack not active after confirmation: %+v %v", packs, err)
	}
	if got := commandReply(t, f.handle(t, f.message("PackList"))); !strings.Contains(got, name) {
		t.Fatal(got)
	}
	add := f.message("AddSticker")
	add.Message.Reply = create.Message.Reply
	f.handle(t, add)
	finish("addStickerToSet", "SUCCEEDED")
	packs, err = f.engine.Store.ListPacks(ctx, f.scope.BotID, f.owner)
	if err != nil || len(packs) != 1 {
		t.Fatal("AddSticker failed to reuse default pack", packs, err)
	}
	remove := f.message("DelSticker")
	remove.Message.Reply = &telegram.Message{Sticker: &telegram.Sticker{ID: "known-sticker", UniqueID: "known-unique", SetName: name}}
	f.handle(t, remove)
	finish("deleteStickerFromSet", "SUCCEEDED")
	invalid := f.message("DelPack")
	invalid.Message.Reply = &telegram.Message{Sticker: &telegram.Sticker{ID: "unowned", UniqueID: "unowned", SetName: "foreign_pack_by_other_bot"}}
	if got := commandReply(t, f.handle(t, invalid)); !strings.Contains(got, "not owned") {
		t.Fatal(got)
	}
	removePack := f.message("DelPack")
	removePack.Message.Reply = remove.Message.Reply
	f.handle(t, removePack)
	finish("deleteStickerSet", "SUCCEEDED")
	packs, err = f.engine.Store.ListPacks(ctx, f.scope.BotID, f.owner)
	if err != nil || packs[0].Status != "DISABLED" {
		t.Fatalf("deleted pack state: %+v %v", packs, err)
	}
	photo := f.message("AddSticker")
	photo.Message.Reply = &telegram.Message{Photo: []telegram.File{{ID: "photo-id", UniqueID: "photo-unique"}}}
	f.handle(t, photo)
	finish("createNewStickerSet", "UNKNOWN")
	packs, err = f.engine.Store.ListPacks(ctx, f.scope.BotID, f.owner)
	if err != nil || packs[0].Status != "UNKNOWN" {
		t.Fatalf("ambiguous create was not quarantined: %+v %v", packs, err)
	}
	if got := commandReply(t, f.handle(t, f.message("PackList"))); !strings.Contains(got, "UNKNOWN") {
		t.Fatal(got)
	}
}

func TestCommandsPermissionDenialsAndASLErasure(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	firstUser := f.message("Font hello")
	firstUser.Message.From = &model.User{ID: f.owner + 5000}
	if got := commandReply(t, f.handle(t, firstUser)); got != "Permission denied." {
		t.Fatal("first-user denial audit failed", got)
	}

	if _, err := f.engine.Store.ChangePolicy(ctx, f.scope, f.owner, "grant-engagement-only", func(p *model.Policy) error {
		p.Members[f.target] = model.Member{Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_ENGAGEMENT": true}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	attempt := f.message("SetWarn 99")
	attempt.Message.From = &model.User{ID: f.target}
	if got := commandReply(t, f.handle(t, attempt)); got != "Permission denied." {
		t.Fatal(got)
	}
	p, err := f.engine.Store.LoadPolicy(ctx, f.scope)
	if err != nil {
		t.Fatal(err)
	}
	var warning store.WarningConfig
	if err = json.Unmarshal(p.Settings["WARNING"], &warning); err != nil || warning.Threshold == 99 {
		t.Fatal("engagement permission changed punishment", warning, err)
	}
	temporary := f.message("FloodMode TMute")
	if got := commandReply(t, f.handle(t, temporary)); !strings.Contains(got, "does not define") {
		t.Fatal(got)
	}
	erase := f.message("DelASL")
	erase.Message.Chat = telegram.Chat{ID: f.owner, Type: "private"}
	if got := commandReply(t, f.handle(t, erase)); !strings.Contains(got, "Deleted 0") {
		t.Fatal(got)
	}
}

func TestCommandsUPanelReservedUpdateRecoversBeforeCommit(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	if _, err := f.engine.Store.ChangePolicy(ctx, f.scope, f.owner, "recover-target", func(p *model.Policy) error { p.Members[f.target] = model.Member{Role: "MODERATOR"}; return nil }); err != nil {
		t.Fatal(err)
	}
	f.handle(t, f.message("UPanel "+fmt.Sprint(f.target)))
	s, err := f.engine.Redis.GetSession(ctx, f.scope.BotID, f.owner, f.scope.ChatID)
	if err != nil {
		t.Fatal(err)
	}
	old := callbackData(s, "p", "1")
	reserved, _ := json.Marshal(panelState{Target: f.target, Pending: &panelEvent{UpdateID: 900, Callback: old}})
	if _, err = f.engine.Redis.Advance(ctx, s, s.Step, reserved); err != nil {
		t.Fatal(err)
	}
	// This is the durable inbox retry after a process died just after Redis CAS.
	retry := telegram.Update{ID: 900, Callback: &telegram.Callback{ID: "resume", From: model.User{ID: f.owner}, Message: &telegram.Message{Chat: telegram.Chat{ID: f.scope.ChatID, Type: "supergroup"}}, Data: old}}
	f.handle(t, retry)
	p, err := f.engine.Store.LoadPolicy(ctx, f.scope)
	if err != nil || !p.Members[f.target].Permissions["MANAGE_LOCKS"] {
		t.Fatal("reserved callback did not finish", p, err)
	}
	revision := p.Revision
	// A crash after PG commit and session clear can replay its completed panel,
	// but cannot toggle the permission a second time.
	f.handle(t, retry)
	p, err = f.engine.Store.LoadPolicy(ctx, f.scope)
	if err != nil || p.Revision != revision || !p.Members[f.target].Permissions["MANAGE_LOCKS"] {
		t.Fatal("completed callback toggled twice", p, err)
	}
}
