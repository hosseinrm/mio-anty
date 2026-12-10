package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/telegram"
	"groupmanager/internal/telemetry"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type fakeGroupFilterStore struct {
	policy        model.Policy
	upsertCalls   []string
	deleteCalls   []string
	toggleCalls   []bool
	defaultFilter bool
	rows          map[string]model.Filter
}

func newFakeGroupFilterStore(scope model.Scope, ownerID int64) *fakeGroupFilterStore {
	enabled := true
	p := model.Policy{
		Scope:            scope,
		SchemaVersion:    1,
		Revision:         1,
		Lifecycle:        "ACTIVE",
		OwnerID:          ownerID,
		Members:          map[int64]model.Member{},
		Locks:            map[string]model.Lock{},
		Strict:           map[string]bool{},
		UseDefaultFilter: &enabled,
		Settings:         map[string]json.RawMessage{},
	}
	_ = p.Seal()
	return &fakeGroupFilterStore{
		policy:        p,
		defaultFilter: true,
		rows:          map[string]model.Filter{},
	}
}

func (f *fakeGroupFilterStore) LoadPolicy(_ context.Context, sc model.Scope) (model.Policy, error) {
	p := f.policy
	p.Scope = sc
	useDef := f.defaultFilter
	p.UseDefaultFilter = &useDef
	p.Filters = make([]model.Filter, 0, len(f.rows))
	p.CustomAllow = nil
	p.CustomDeny = nil
	keys := make([]string, 0, len(f.rows))
	for k := range f.rows {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		row := f.rows[k]
		p.Filters = append(p.Filters, row)
		if row.Enabled {
			if row.Action == "ALLOW" {
				p.CustomAllow = append(p.CustomAllow, row.Normalized)
			} else {
				p.CustomDeny = append(p.CustomDeny, row.Normalized)
			}
		}
	}
	_ = p.Seal()
	return p, nil
}

func (f *fakeGroupFilterStore) UpsertGroupFilterWord(_ context.Context, _ model.Scope, rawWord, normWord, action string) error {
	f.upsertCalls = append(f.upsertCalls, normWord+":"+action)
	displayAction := action
	if action == "DENY" {
		displayAction = "DELETE"
	}
	f.rows[normWord] = model.Filter{
		Term:       rawWord,
		Normalized: normWord,
		MatchMode:  "SUBSTRING",
		Action:     displayAction,
		Enabled:    true,
	}
	f.policy.Revision++
	return nil
}

func (f *fakeGroupFilterStore) DeleteGroupFilterWord(_ context.Context, _ model.Scope, normWord string) error {
	f.deleteCalls = append(f.deleteCalls, normWord)
	delete(f.rows, normWord)
	f.policy.Revision++
	return nil
}

func (f *fakeGroupFilterStore) SetUseDefaultFilter(_ context.Context, _ model.Scope, enabled bool) error {
	f.toggleCalls = append(f.toggleCalls, enabled)
	f.defaultFilter = enabled
	f.policy.Revision++
	return nil
}

type fakeGlobalFilterStore struct {
	words       map[string]struct{}
	addCalls    int
	removeCalls int
	listCalls   int
}

func newFakeGlobalFilterStore(initial ...string) *fakeGlobalFilterStore {
	s := &fakeGlobalFilterStore{words: make(map[string]struct{}, len(initial))}
	for _, w := range initial {
		s.words[model.NormalizeText(w)] = struct{}{}
	}
	return s
}

func (f *fakeGlobalFilterStore) AddGlobalFilters(_ context.Context, normWords ...string) (int64, error) {
	f.addCalls++
	var added int64
	for _, w := range normWords {
		n := model.NormalizeText(strings.TrimSpace(w))
		if n == "" {
			continue
		}
		if _, exists := f.words[n]; !exists {
			f.words[n] = struct{}{}
			added++
		}
	}
	return added, nil
}

func (f *fakeGlobalFilterStore) RemoveGlobalFilters(_ context.Context, normWords ...string) (int64, error) {
	f.removeCalls++
	var removed int64
	for _, w := range normWords {
		n := model.NormalizeText(strings.TrimSpace(w))
		if _, exists := f.words[n]; exists {
			delete(f.words, n)
			removed++
		}
	}
	return removed, nil
}

func (f *fakeGlobalFilterStore) ListGlobalFilters(_ context.Context) ([]string, error) {
	f.listCalls++
	out := make([]string, 0, len(f.words))
	for w := range f.words {
		out = append(out, w)
	}
	slices.Sort(out)
	return out, nil
}

func TestGroupAdminFilterAllowDenyFlipAndDefaultToggle(t *testing.T) {
	ctx := context.Background()
	scope := model.Scope{BotID: 100, ChatID: -1001234}
	const ownerID int64 = 10
	const regularID int64 = 99

	fs := newFakeGroupFilterStore(scope, ownerID)
	gf := checker.NewGlobalFilterManager()
	gf.ReplaceWords([]string{"globalbad", "فحش"})

	publishCount := 0
	engine := &Engine{
		BotID:        scope.BotID,
		FilterStore:  fs,
		GlobalFilter: gf,
		Activate: func(_ context.Context, sc model.Scope) error {
			if sc != scope {
				t.Fatalf("unexpected activate scope: %+v", sc)
			}
			publishCount++
			return nil
		},
	}

	send := func(id int64, actor int64, text string) Result {
		t.Helper()
		res, err := engine.Handle(ctx, telegram.Update{
			ID: id,
			Message: &telegram.Message{
				ID:   id,
				Chat: telegram.Chat{ID: scope.ChatID, Type: "supergroup"},
				From: &model.User{ID: actor},
				Text: text,
			},
		})
		if err != nil {
			t.Fatalf("Handle(%q) error: %v", text, err)
		}
		if !res.Handled {
			t.Fatalf("Handle(%q) not handled", text)
		}
		return res
	}

	// 1. RemFilter on a global word inserts an ALLOW override and publishes policy change.
	r := send(1, ownerID, "RemFilter GLOBALBAD")
	if !r.Saved || publishCount != 1 {
		t.Fatalf("RemFilter global word failed: saved=%v publishCount=%d", r.Saved, publishCount)
	}
	if row, ok := fs.rows["globalbad"]; !ok || row.Action != "ALLOW" {
		t.Fatalf("expected ALLOW override for globalbad, got %+v", fs.rows)
	}
	if len(fs.upsertCalls) != 1 || fs.upsertCalls[0] != "globalbad:ALLOW" {
		t.Fatalf("unexpected upsertCalls: %+v", fs.upsertCalls)
	}

	// 2. AddFilter on a word that is currently ALLOW and exists in GlobalFilterManager deletes the ALLOW row instead of upserting DENY.
	r = send(2, ownerID, "AddFilter GlobalBad")
	if !r.Saved || publishCount != 2 {
		t.Fatalf("AddFilter restore-global failed: saved=%v publishCount=%d", r.Saved, publishCount)
	}
	if _, exists := fs.rows["globalbad"]; exists {
		t.Fatalf("expected ALLOW row deleted to restore global block, still present: %+v", fs.rows)
	}
	if len(fs.deleteCalls) != 1 || fs.deleteCalls[0] != "globalbad" {
		t.Fatalf("expected DeleteGroupFilterWord(globalbad), got %+v", fs.deleteCalls)
	}
	if len(fs.upsertCalls) != 1 {
		t.Fatalf("AddFilter on ALLOW+global should not upsert DENY: %+v", fs.upsertCalls)
	}

	// 3. AddFilter on a non-global word upserts action='DENY' (normalized via internal/model/text.go).
	r = send(3, ownerID, "AddFilter Cafe\u0301")
	if !r.Saved || publishCount != 3 {
		t.Fatalf("AddFilter custom word failed: saved=%v publishCount=%d", r.Saved, publishCount)
	}
	normCafe := model.NormalizeText("Cafe\u0301")
	if _, ok := fs.rows[normCafe]; !ok {
		t.Fatalf("expected normalized custom deny row %q, got %+v", normCafe, fs.rows)
	}
	if got := fs.upsertCalls[len(fs.upsertCalls)-1]; got != normCafe+":DENY" {
		t.Fatalf("expected DENY upsert %q, got %q", normCafe+":DENY", got)
	}

	// 4. RemFilter on a non-global CustomDeny word deletes it without creating an ALLOW row.
	r = send(4, ownerID, "RemFilter CAFÉ")
	if !r.Saved || publishCount != 4 {
		t.Fatalf("RemFilter custom word failed: saved=%v publishCount=%d", r.Saved, publishCount)
	}
	if _, exists := fs.rows[normCafe]; exists {
		t.Fatalf("expected custom deny row deleted, got %+v", fs.rows)
	}

	// 5. Word present in BOTH CustomDeny and GlobalFilter: RemFilter deletes CustomDeny and upserts ALLOW.
	r = send(5, ownerID, "AddFilter فحش")
	if !r.Saved || publishCount != 5 {
		t.Fatalf("AddFilter Persian word failed: saved=%v publishCount=%d", r.Saved, publishCount)
	}
	r = send(6, ownerID, "RemFilter فحش")
	if !r.Saved || publishCount != 6 {
		t.Fatalf("RemFilter Persian global+custom word failed: saved=%v publishCount=%d", r.Saved, publishCount)
	}
	normPersian := model.NormalizeText("فحش")
	if row, ok := fs.rows[normPersian]; !ok || row.Action != "ALLOW" {
		t.Fatalf("expected ALLOW override for %q, got %+v", normPersian, fs.rows)
	}

	// 6. Toggle global default filter on/off and publish policy change.
	r = send(7, ownerID, "DefaultFilter Off")
	if !r.Saved || fs.defaultFilter || publishCount != 7 {
		t.Fatalf("DefaultFilter Off failed: saved=%v default=%v publish=%d", r.Saved, fs.defaultFilter, publishCount)
	}
	r = send(8, ownerID, "DefaultFilter true")
	if !r.Saved || !fs.defaultFilter || publishCount != 8 {
		t.Fatalf("DefaultFilter true failed: saved=%v default=%v publish=%d", r.Saved, fs.defaultFilter, publishCount)
	}
	r = send(9, ownerID, "DefaultFilter invalid")
	if r.Saved || publishCount != 8 {
		t.Fatalf("invalid DefaultFilter argument should not mutate: saved=%v publish=%d", r.Saved, publishCount)
	}

	// 7. Regular user is denied without mutating state.
	beforeUpserts, beforeDeletes, beforeToggles := len(fs.upsertCalls), len(fs.deleteCalls), len(fs.toggleCalls)
	for i, cmd := range []string{"AddFilter nope", "RemFilter globalbad", "DefaultFilter Off"} {
		denied := send(int64(20+i), regularID, cmd)
		if denied.Saved || commandReply(t, denied) != "Permission denied." {
			t.Fatalf("regular user %q not denied: saved=%v reply=%q", cmd, denied.Saved, commandReply(t, denied))
		}
	}
	if len(fs.upsertCalls) != beforeUpserts || len(fs.deleteCalls) != beforeDeletes || len(fs.toggleCalls) != beforeToggles || publishCount != 8 {
		t.Fatal("unauthorized user mutated filter state")
	}
}

type scopedFakeGroupFilterStore struct {
	groups map[model.Scope]*fakeGroupFilterStore
}

func (s *scopedFakeGroupFilterStore) group(sc model.Scope) *fakeGroupFilterStore {
	return s.groups[sc]
}

func (s *scopedFakeGroupFilterStore) LoadPolicy(ctx context.Context, sc model.Scope) (model.Policy, error) {
	return s.group(sc).LoadPolicy(ctx, sc)
}

func (s *scopedFakeGroupFilterStore) UpsertGroupFilterWord(ctx context.Context, sc model.Scope, rawWord, normWord, action string) error {
	return s.group(sc).UpsertGroupFilterWord(ctx, sc, rawWord, normWord, action)
}

func (s *scopedFakeGroupFilterStore) DeleteGroupFilterWord(ctx context.Context, sc model.Scope, normWord string) error {
	return s.group(sc).DeleteGroupFilterWord(ctx, sc, normWord)
}

func (s *scopedFakeGroupFilterStore) SetUseDefaultFilter(ctx context.Context, sc model.Scope, enabled bool) error {
	return s.group(sc).SetUseDefaultFilter(ctx, sc, enabled)
}

func TestGroupAdminGlobalFilterMultiGroupIsolation(t *testing.T) {
	ctx := context.Background()
	scopeA := model.Scope{BotID: 100, ChatID: -1001234}
	scopeB := model.Scope{BotID: 100, ChatID: -1005678}
	const ownerA int64 = 10
	const ownerB int64 = 20
	const regularUser int64 = 99

	sfs := &scopedFakeGroupFilterStore{
		groups: map[model.Scope]*fakeGroupFilterStore{
			scopeA: newFakeGroupFilterStore(scopeA, ownerA),
			scopeB: newFakeGroupFilterStore(scopeB, ownerB),
		},
	}

	gf := checker.NewGlobalFilterManager()
	gf.ReplaceWords([]string{"globalbad", "فحش"})

	reg := checker.NewRegistry()
	activateScope := func(ctx context.Context, sc model.Scope) error {
		p, err := sfs.LoadPolicy(ctx, sc)
		if err != nil {
			return err
		}
		snap, err := checker.Compile(p)
		if err != nil {
			return err
		}
		reg.Activate(snap)
		return nil
	}
	if err := activateScope(ctx, scopeA); err != nil {
		t.Fatalf("initial activate scopeA: %v", err)
	}
	if err := activateScope(ctx, scopeB); err != nil {
		t.Fatalf("initial activate scopeB: %v", err)
	}

	checkerEngine := &checker.Engine{
		Provider:     reg,
		GlobalFilter: gf,
	}

	// Precondition: both Group A and Group B block the global word.
	for _, sc := range []model.Scope{scopeA, scopeB} {
		d, err := checkerEngine.Evaluate(ctx, model.Message{
			Scope:     sc,
			UpdateID:  1,
			MessageID: 1,
			UserID:    regularUser,
			Text:      "message with GLOBALBAD term",
		})
		if err != nil || d.Action != "DELETE" || !d.Delete || d.Reason != "GLOBAL_FILTER_MATCH" {
			t.Fatalf("precondition failed for scope %+v: decision=%+v err=%v", sc, d, err)
		}
	}

	var activatedScopes []model.Scope
	cmdEngine := &Engine{
		BotID:        scopeA.BotID,
		FilterStore:  sfs,
		GlobalFilter: gf,
		Activate: func(ctx context.Context, sc model.Scope) error {
			activatedScopes = append(activatedScopes, sc)
			return activateScope(ctx, sc)
		},
	}

	// Group A admin removes the global word -> creates ALLOW override for Group A ONLY.
	res, err := cmdEngine.Handle(ctx, telegram.Update{
		ID: 10,
		Message: &telegram.Message{
			ID:   10,
			Chat: telegram.Chat{ID: scopeA.ChatID, Type: "supergroup"},
			From: &model.User{ID: ownerA},
			Text: "RemFilter GLOBALBAD",
		},
	})
	if err != nil || !res.Handled || !res.Saved {
		t.Fatalf("Group A RemFilter failed: res=%+v err=%v", res, err)
	}
	if len(activatedScopes) != 1 || activatedScopes[0] != scopeA {
		t.Fatalf("expected Activate only for scopeA %+v, got %+v", scopeA, activatedScopes)
	}
	if row, ok := sfs.group(scopeA).rows["globalbad"]; !ok || row.Action != "ALLOW" {
		t.Fatalf("expected ALLOW override in Group A, got %+v", sfs.group(scopeA).rows)
	}
	if len(sfs.group(scopeB).rows) != 0 {
		t.Fatalf("Group B must not have any override rows, got %+v", sfs.group(scopeB).rows)
	}

	// Group A now allows the exempted global word.
	decA, err := checkerEngine.Evaluate(ctx, model.Message{
		Scope:     scopeA,
		UpdateID:  11,
		MessageID: 11,
		UserID:    regularUser,
		Text:      "message with GLOBALBAD term",
	})
	if err != nil || decA.Action != "ALLOW" || decA.Delete {
		t.Fatalf("expected Group A to ALLOW exempted global word, got decision=%+v err=%v", decA, err)
	}

	// Group B MUST still block the global word.
	decB, err := checkerEngine.Evaluate(ctx, model.Message{
		Scope:     scopeB,
		UpdateID:  12,
		MessageID: 12,
		UserID:    regularUser,
		Text:      "message with GLOBALBAD term",
	})
	if err != nil || decB.Action != "DELETE" || !decB.Delete || decB.Reason != "GLOBAL_FILTER_MATCH" {
		t.Fatalf("expected Group B to still DELETE global word, got decision=%+v err=%v", decB, err)
	}
}

func TestSuperAdminGFilterNegativeAuthAndMutations(t *testing.T) {
	ctx := context.Background()
	const superAdminID int64 = 777
	const intruderID int64 = 888

	gs := newFakeGlobalFilterStore()
	metrics := &telemetry.Metrics{}

	// Fail-closed when SuperAdmins map is empty/nil.
	closedEngine := &Engine{
		BotID:       100,
		GlobalStore: gs,
		Metrics:     metrics,
	}
	r, err := closedEngine.Handle(ctx, telegram.Update{
		ID: 1,
		Message: &telegram.Message{
			ID:   1,
			Chat: telegram.Chat{ID: superAdminID, Type: "private"},
			From: &model.User{ID: superAdminID},
			Text: "/gfilter add secret",
		},
	})
	if err != nil || !r.Handled || commandReply(t, r) != "Permission denied." {
		t.Fatalf("empty SuperAdmins did not fail closed: r=%+v err=%v", r, err)
	}
	if gs.addCalls != 0 {
		t.Fatalf("unauthorized /gfilter reached store: addCalls=%d", gs.addCalls)
	}

	engine := &Engine{
		BotID:       100,
		GlobalStore: gs,
		Metrics:     metrics,
		SuperAdmins: map[int64]bool{superAdminID: true},
	}

	// Non-SuperAdmin rejected in private chat across all subcommands.
	for i, text := range []string{"/gfilter add bad", "/gfilter remove bad", "/gfilter count", "/gfilter list"} {
		res, err := engine.Handle(ctx, telegram.Update{
			ID: int64(10 + i),
			Message: &telegram.Message{
				ID:   int64(10 + i),
				Chat: telegram.Chat{ID: intruderID, Type: "private"},
				From: &model.User{ID: intruderID},
				Text: text,
			},
		})
		if err != nil || !res.Handled || commandReply(t, res) != "Permission denied." {
			t.Fatalf("intruder %q not rejected: res=%+v err=%v", text, res, err)
		}
	}

	// SuperAdmin rejected when invoking /gfilter outside private chat.
	res, err := engine.Handle(ctx, telegram.Update{
		ID: 20,
		Message: &telegram.Message{
			ID:   20,
			Chat: telegram.Chat{ID: -100999, Type: "supergroup"},
			From: &model.User{ID: superAdminID},
			Text: "/gfilter add bad",
		},
	})
	if err != nil || !res.Handled || commandReply(t, res) != "Permission denied." {
		t.Fatalf("group /gfilter not rejected: res=%+v err=%v", res, err)
	}
	if gs.addCalls != 0 || gs.removeCalls != 0 || gs.listCalls != 0 {
		t.Fatalf("rejected /gfilter commands touched store: %+v", gs)
	}

	// Verify denial metric recorded all 6 denials.
	rec := httptest.NewRecorder()
	metrics.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "command_authorization_denials_total 6\n") {
		t.Fatalf("expected 6 authorization denials in metrics:\n%s", rec.Body.String())
	}

	// Authorized SuperAdmin in PV succeeds for add, count, remove, list.
	pv := func(id int64, text string) Result {
		t.Helper()
		out, err := engine.Handle(ctx, telegram.Update{
			ID: id,
			Message: &telegram.Message{
				ID:   id,
				Chat: telegram.Chat{ID: superAdminID, Type: "private"},
				From: &model.User{ID: superAdminID},
				Text: text,
			},
		})
		if err != nil || !out.Handled {
			t.Fatalf("SuperAdmin %q failed: out=%+v err=%v", text, out, err)
		}
		return out
	}

	addRes := pv(30, "/gfilter add CAFÉ cafe\u0301 spamword")
	if got := commandReply(t, addRes); !strings.Contains(got, "Added 2 global filter word(s)") {
		t.Fatalf("unexpected add reply: %q", got)
	}
	countRes := pv(31, "/gfilter count")
	if got := commandReply(t, countRes); !strings.Contains(got, "2 word(s)") {
		t.Fatalf("unexpected count reply: %q", got)
	}
	remRes := pv(32, "/gfilter remove CAFÉ")
	if got := commandReply(t, remRes); !strings.Contains(got, "Removed 1 global filter word(s)") {
		t.Fatalf("unexpected remove reply: %q", got)
	}
	listRes := pv(33, "/gfilter list")
	if got := commandReply(t, listRes); !strings.Contains(got, "spamword") || strings.Contains(got, "café") {
		t.Fatalf("unexpected list reply: %q", got)
	}
}

func TestGFilterList4096TruncationAndPagination(t *testing.T) {
	ctx := context.Background()
	const superAdminID int64 = 777

	// Build a large multi-script word set (ASCII, Persian, and surrogate-pair emoji)
	// whose combined length far exceeds Telegram's 4096-character limit.
	words := make([]string, 0, 260)
	for i := 0; i < 260; i++ {
		words = append(words, fmt.Sprintf("🚫_word_%03d_فیلتر_%s", i, strings.Repeat("x", 24)))
	}
	gs := newFakeGlobalFilterStore(words...)
	engine := &Engine{
		BotID:       100,
		GlobalStore: gs,
		SuperAdmins: map[int64]bool{superAdminID: true},
	}

	seen := map[string]bool{}
	page := 1
	for {
		res, err := engine.Handle(ctx, telegram.Update{
			ID: int64(100 + page),
			Message: &telegram.Message{
				ID:   int64(100 + page),
				Chat: telegram.Chat{ID: superAdminID, Type: "private"},
				From: &model.User{ID: superAdminID},
				Text: fmt.Sprintf("/gfilter list %d", page),
			},
		})
		if err != nil || !res.Handled {
			t.Fatalf("page %d failed: res=%+v err=%v", page, res, err)
		}
		if len(res.Actions) != 1 {
			t.Fatalf("page %d emitted %d messages, want exactly 1", page, len(res.Actions))
		}
		text := commandReply(t, res)
		if units := utf16Len(text); units > telegramMaxMessageUTF16 {
			t.Fatalf("page %d exceeded Telegram 4096 UTF-16 limit: %d", page, units)
		}
		if runes := utf8.RuneCountInString(text); runes > telegramMaxMessageUTF16 {
			t.Fatalf("page %d exceeded 4096 rune limit: %d", page, runes)
		}

		lines := strings.Split(text, "\n")
		hasMore := false
		for _, line := range lines[1:] {
			if strings.HasPrefix(line, "... and ") {
				hasMore = true
				continue
			}
			if seen[line] {
				t.Fatalf("duplicate word %q across pages", line)
			}
			seen[line] = true
		}
		if page == 1 && !hasMore {
			t.Fatalf("expected page 1 to be truncated with pagination footer, got:\n%s", text)
		}
		if !hasMore {
			break
		}
		page++
		if page > 50 {
			t.Fatal("pagination did not terminate")
		}
	}

	if len(seen) != len(words) {
		t.Fatalf("paginated words = %d, want %d", len(seen), len(words))
	}

	// Out-of-range page returns a bounded message under 4096 chars.
	oobRes, err := engine.Handle(ctx, telegram.Update{
		ID: 999,
		Message: &telegram.Message{
			ID:   999,
			Chat: telegram.Chat{ID: superAdminID, Type: "private"},
			From: &model.User{ID: superAdminID},
			Text: "/gfilter list 9999",
		},
	})
	if err != nil || !oobRes.Handled {
		t.Fatalf("out-of-range page failed: %+v %v", oobRes, err)
	}
	oobText := commandReply(t, oobRes)
	if !strings.Contains(oobText, "out of range") || utf16Len(oobText) > telegramMaxMessageUTF16 {
		t.Fatalf("unexpected out-of-range reply: %q", oobText)
	}
}
