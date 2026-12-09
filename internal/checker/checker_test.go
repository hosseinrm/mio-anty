package checker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"groupmanager/internal/model"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func policyFixture() model.Policy {
	return model.Policy{Scope: model.Scope{BotID: 1, ChatID: -100}, SchemaVersion: 1, Revision: 1, Lifecycle: "ACTIVE", OwnerID: 10, Members: map[int64]model.Member{}, Locks: map[string]model.Lock{}, Strict: map[string]bool{}, Filters: []model.Filter{}, Settings: map[string]json.RawMessage{}}
}
func messageFixture() model.Message {
	return model.Message{Scope: model.Scope{BotID: 1, ChatID: -100}, UpdateID: 123, MessageID: 99, UserID: 42, Text: "normal message"}
}
func build(t testing.TB, p model.Policy) *Snapshot {
	t.Helper()
	if err := p.Seal(); err != nil {
		t.Fatal(err)
	}
	s, err := Compile(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func engineFor(t testing.TB, p model.Policy) *Engine {
	r := NewRegistry()
	r.Activate(build(t, p))
	return &Engine{Provider: r}
}

func TestRegistryDistinctAndImmutable(t *testing.T) {
	for _, pair := range [][2]string{{"Link", "Hyper"}, {"Video", "VideoNote"}, {"Audio", "Voice"}, {"Sticker", "AnimatedSticker"}, {"Command", "Cmd"}} {
		a, ok := Resolve(pair[0])
		if !ok {
			t.Fatal(pair)
		}
		b, ok := Resolve(pair[1])
		if !ok || a.Code == b.Code {
			t.Fatal(pair)
		}
	}
	defs := Definitions()
	defs[0].Code = "MUTATED"
	d, _ := Resolve("link")
	if d.Code != "LINK" {
		t.Fatal("mutable registry")
	}
	for _, name := range []string{"Tabchi", "Advertiser", "Bio", "Badword"} {
		d, ok := Resolve(name)
		if !ok || d.Supported || d.Reason == "" {
			t.Fatal(name)
		}
	}
	if _, ok := Resolve("unknown"); ok {
		t.Fatal("unknown checker accepted")
	}
	if d, ok := Resolve("Selfie Video"); !ok || d.Code != "VIDEONOTE" {
		t.Fatal("documented strict alias")
	}
}

func TestEveryContentCheckerEnabledDisabled(t *testing.T) {
	tests := []struct {
		code   string
		change func(*model.Message)
	}{
		{"LINK", func(m *model.Message) { m.Text = "https://example.org" }},
		{"HYPER", func(m *model.Message) {
			m.Entities = []model.Entity{{Type: "text_link", Offset: 0, Length: 6, URL: "https://example.org"}}
		}},
		{"USERNAME", func(m *model.Message) { m.Text = "@valid_user" }},
		{"HASHTAG", func(m *model.Message) { m.Text = "#موضوع" }},
		{"ENGLISH", func(m *model.Message) { m.Text = "English" }},
		{"PERSIAN", func(m *model.Message) { m.Text = "فارسی" }},
		{"TEXT", func(m *model.Message) { m.Text = "text" }},
		{"GAME", func(m *model.Message) { m.Game = true }},
		{"TGSERVICE", func(m *model.Message) { m.Service = true }},
		{"INLINE", func(m *model.Message) { m.Inline = true }},
		{"BOTADDER", func(m *model.Message) { m.NewMembers = []model.User{{ID: 9, IsBot: true}}; m.TelegramAdminKnown = true }},
		{"FORWARD", func(m *model.Message) { m.Forward = true }},
		{"EMOJI", func(m *model.Message) { m.Text = "hello 😀" }},
		{"ONEEMOJI", func(m *model.Message) { m.Text = "😀" }},
		{"JUSTEMOJI", func(m *model.Message) { m.Text = "😀😂" }},
		{"EDIT", func(m *model.Message) { m.Edited = true }},
		{"EDITMEDIA", func(m *model.Message) { m.Edited = true; m.Photo = true }},
		{"PHOTO", func(m *model.Message) { m.Photo = true }},
		{"STICKER", func(m *model.Message) { m.Sticker = true }},
		{"ANIMATEDSTICKER", func(m *model.Message) { m.Sticker = true; m.AnimatedSticker = true }},
		{"GIF", func(m *model.Message) { m.Animation = true }},
		{"LOCATION", func(m *model.Message) { m.Location = true }},
		{"CONTACT", func(m *model.Message) { m.Contact = true }},
		{"DOCUMENT", func(m *model.Message) { m.Document = true }},
		{"COMMAND", func(m *model.Message) { m.Text = "/start" }},
		{"SPOILER", func(m *model.Message) { m.Entities = []model.Entity{{Type: "spoiler", Length: 6}} }},
		{"VIDEO", func(m *model.Message) { m.Video = true }},
		{"VIDEONOTE", func(m *model.Message) { m.VideoNote = true }},
		{"AUDIO", func(m *model.Message) { m.Audio = true }},
		{"VOICE", func(m *model.Message) { m.Voice = true }},
		{"MEDIA", func(m *model.Message) { m.Photo = true }},
		{"CHAR", func(m *model.Message) { m.Text = "too long" }},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			for _, enabled := range []bool{false, true} {
				p := policyFixture()
				p.Locks[tt.code] = model.Lock{Enabled: enabled, Action: "DELETE"}
				if tt.code == "CHAR" {
					p.MaxChars = 3
				}
				m := messageFixture()
				tt.change(&m)
				d, err := engineFor(t, p).Evaluate(context.Background(), m)
				if err != nil {
					t.Fatal(err)
				}
				if (d.Action == "DELETE") != enabled {
					t.Fatalf("enabled=%v decision=%+v", enabled, d)
				}
				if enabled && (len(d.Violations) != 1 || d.Violations[0].Checker != tt.code) {
					t.Fatalf("wrong violation %+v", d)
				}
			}
		})
	}
}

func TestMessageClassificationDistinctions(t *testing.T) {
	cases := []struct {
		message      model.Message
		want, absent Characteristics
	}{
		{model.Message{Text: "label", Entities: []model.Entity{{Type: "text_link", Length: 5, URL: "https://example.org"}}}, HasHyper, HasLink},
		{model.Message{Voice: true}, HasVoice | HasMedia, HasAudio},
		{model.Message{VideoNote: true}, HasVideoNote | HasMedia, HasVideo},
		{model.Message{AnimatedSticker: true, Sticker: true}, HasAnimatedSticker | HasMedia, HasSticker},
		{model.Message{Text: "a@example.org"}, HasText, HasUsername},
		{model.Message{Text: "plain", Entities: []model.Entity{{Type: "url", Offset: -1, Length: 100}}}, HasText, HasLink},
		{model.Message{Caption: "#tag", CaptionEntities: []model.Entity{{Type: "hashtag", Length: 4}}}, HasHashtag, HasLink},
		{model.Message{Text: "😀x", Entities: []model.Entity{{Type: "spoiler", Offset: 2, Length: 1}}}, HasSpoiler, HasLink},
		{model.Message{}, 0, ^Characteristics(0)},
	}
	for _, tt := range cases {
		got := Classify(tt.message)
		if got&tt.want != tt.want || got&tt.absent != 0 {
			t.Fatalf("got %b want %b absent %b", got, tt.want, tt.absent)
		}
	}
}

func TestEmojiModes(t *testing.T) {
	cases := []struct {
		text string
		want Characteristics
	}{
		{"😀", HasEmoji | HasJustEmoji | HasOneEmoji}, {"😀😂", HasEmoji | HasJustEmoji}, {"hello 😀", HasEmoji},
		{"1", 0}, {"#", 0}, {"©", HasEmoji | HasJustEmoji | HasOneEmoji}, {"❤️", HasEmoji | HasJustEmoji | HasOneEmoji},
		{"👨‍👩‍👧‍👦", HasEmoji | HasJustEmoji | HasOneEmoji}, {"🇮🇷", HasEmoji | HasJustEmoji | HasOneEmoji},
		{"1️⃣", HasEmoji | HasJustEmoji | HasOneEmoji}, {"👍🏽", HasEmoji | HasJustEmoji | HasOneEmoji},
		{" 😀 😂 ", HasEmoji | HasJustEmoji}, {"a", 0},
	}
	mask := HasEmoji | HasJustEmoji | HasOneEmoji
	for _, tt := range cases {
		if got := Classify(model.Message{Text: tt.text}) & mask; got != tt.want {
			t.Fatalf("%q got %b want %b", tt.text, got, tt.want)
		}
	}
	if got := Classify(model.Message{Dice: true}); got&mask != mask {
		t.Fatal("animated dice emoji")
	}
}

func TestPermissionsRoleScopeExpiryAndRestrict(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	expired := now.Add(-time.Second)
	p := policyFixture()
	p.Members[20] = model.Member{Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_LOCKS": true, "MANAGE_ROLES": true}}
	p.Members[30] = model.Member{Role: "VIP"}
	p.Members[31] = model.Member{Role: "VIP", Restrictions: map[string]bool{"LINK": true}}
	p.Members[32] = model.Member{Role: "VIP", ExpiresAt: &expired}
	p.Members[40] = model.Member{Role: "EXEMPT"}
	s := build(t, p)
	for _, tt := range []struct {
		user       int64
		permission string
		want       bool
	}{{10, "MANAGE_LOCKS", true}, {10, "INVALID", false}, {20, "MANAGE_LOCKS", true}, {20, "MANAGE_ROLES", false}, {20, "MANAGE_BANS", false}, {30, "MANAGE_LOCKS", false}, {40, "MANAGE_LOCKS", false}, {42, "MANAGE_LOCKS", false}} {
		if got := s.Authorize(p.Scope, tt.user, tt.permission, now); got != tt.want {
			t.Fatal(tt, got)
		}
	}
	if s.Authorize(model.Scope{BotID: 2, ChatID: -100}, 10, "MANAGE_LOCKS", now) {
		t.Fatal("cross-bot owner")
	}
	if s.Authorize(model.Scope{BotID: 1, ChatID: -101}, 10, "MANAGE_LOCKS", now) {
		t.Fatal("cross-group owner")
	}
	if s.permissions(30, now).Bypasses("LINK") != true || s.permissions(31, now).Bypasses("LINK") || s.permissions(32, now).Bypasses("LINK") {
		t.Fatal("VIP restrictions/expiry")
	}
	ex := s.permissions(40, now)
	if !ex.Bypasses("LIMIT") || ex.Bypasses("LINK") || ex.Bypasses("FLOOD") {
		t.Fatal("Exempt scope")
	}
	if s.Role(p.Scope, 32, now) != "REGULAR" || s.Role(p.Scope, 10, now) != "OWNER" {
		t.Fatal("role resolution")
	}
}

func TestSnapshotValidationAndImmutability(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*model.Policy)
		reseal bool
	}{
		{"wrong schema", func(p *model.Policy) { p.SchemaVersion = 2 }, true}, {"bad bot", func(p *model.Policy) { p.BotID = 0 }, true},
		{"private chat", func(p *model.Policy) { p.ChatID = 100 }, true}, {"zero revision", func(p *model.Policy) { p.Revision = 0 }, true},
		{"missing owner", func(p *model.Policy) { p.OwnerID = 0 }, true}, {"inactive", func(p *model.Policy) { p.Lifecycle = "INACTIVE" }, true},
		{"bad hash", func(p *model.Policy) { p.ContentHash = "invalid" }, false}, {"mutated revision", func(p *model.Policy) { p.Revision++ }, false},
		{"unknown checker", func(p *model.Policy) { p.Locks["UNKNOWN"] = model.Lock{Enabled: true, Action: "DELETE"} }, true},
		{"unsupported checker", func(p *model.Policy) { p.Locks["TABCHI"] = model.Lock{Enabled: true, Action: "BAN"} }, true},
		{"invalid action", func(p *model.Policy) { p.Locks["LINK"] = model.Lock{Enabled: true, Action: "EXEC"} }, true},
		{"bad filter", func(p *model.Policy) {
			p.Filters = []model.Filter{{Enabled: true, Term: "", MatchMode: "WORD", Action: "DELETE"}}
		}, true},
		{"invalid role", func(p *model.Policy) { p.Members[42] = model.Member{Role: "OWNER"} }, true},
		{"unknown permission", func(p *model.Policy) { p.Members[42] = model.Member{Permissions: map[string]bool{"ANYTHING": true}} }, true},
		{"invalid counter", func(p *model.Policy) {
			p.Flood = model.CounterPolicy{Enabled: true, Count: 0, WindowMS: 3000, Action: "BAN"}
		}, true},
		{"inverted bounds", func(p *model.Policy) { p.MinChars = 20; p.MaxChars = 10 }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := policyFixture()
			p.Seal()
			tt.mutate(&p)
			if tt.reseal {
				p.Seal()
			}
			if _, err := Compile(p); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
	p := policyFixture()
	expiry := time.Now().Add(time.Hour)
	p.Locks["LINK"] = model.Lock{Enabled: true, Action: "DELETE", ExpiresAt: &expiry, Parameters: json.RawMessage(`{"mode":1}`)}
	p.Settings["WELCOME"] = json.RawMessage(`{"text":"safe"}`)
	s := build(t, p)
	p.Locks["LINK"] = model.Lock{}
	p.Settings["WELCOME"][0] = 'x'
	copy := s.Policy()
	copy.Locks["LINK"] = model.Lock{}
	copy.Settings["WELCOME"][0] = 'x'
	if l, ok := s.Lock("LINK", time.Now()); !ok || !l.Enabled {
		t.Fatal("snapshot mutated")
	}
	option := s.Option("WELCOME")
	option[0] = 'x'
	if string(s.Option("WELCOME")) != `{"text":"safe"}` {
		t.Fatal("mutable option")
	}
	l, _ := s.Lock("LINK", time.Now())
	*l.ExpiresAt = time.Time{}
	l.Parameters[0] = 'x'
	if _, ok := s.Lock("LINK", time.Now()); !ok {
		t.Fatal("mutable lock")
	}
	if s.Option("MISSING") != nil {
		t.Fatal("missing option should be nil")
	}
}

func TestSnapshotMonotonicAndOldPin(t *testing.T) {
	p := policyFixture()
	r := NewRegistry()
	s1 := build(t, p)
	if !r.Activate(s1) {
		t.Fatal("first activate")
	}
	old, _ := r.Pin(1, -100)
	p.Revision = 2
	p.Locks["TEXT"] = model.Lock{Enabled: true, Action: "DELETE"}
	s2 := build(t, p)
	if !r.Activate(s2) || r.Activate(s1) || r.Activate(s2) {
		t.Fatal("revision downgrade/duplicate")
	}
	if old.Revision() != 1 || len(old.Policy().Locks) != 0 {
		t.Fatal("old pinned snapshot changed")
	}
	if current, _ := r.Pin(1, -100); current.Revision() != 2 {
		t.Fatal("new pin")
	}
	if _, ok := r.Pin(2, -100); ok {
		t.Fatal("cross-bot snapshot")
	}
	if r.Len() != 1 {
		t.Fatal("registry count")
	}
}

func TestFiltersUnicodeBoundariesAndPrecedence(t *testing.T) {
	p := policyFixture()
	p.Filters = []model.Filter{
		{ID: "a", Term: "café", MatchMode: "SUBSTRING", Action: "WARN", Enabled: true},
		{ID: "b", Term: "BAD", MatchMode: "WORD", Action: "BAN", Enabled: true},
		{ID: "c", Term: "ad", MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true},
		{ID: "d", Term: "فارسی", MatchMode: "WORD", Action: "MUTE", Enabled: true},
	}
	engine := engineFor(t, p)
	for _, tt := range []struct {
		text    string
		action  string
		matches int
	}{{"CAFE\u0301", "WARN", 1}, {"bad!", "BAN", 2}, {"badger", "DELETE", 1}, {"فارسی!", "MUTE", 1}, {"xفارسی", "ALLOW", 0}, {"nothing", "ALLOW", 0}, {"CAFÉ bad فارسی", "BAN", 4}} {
		m := messageFixture()
		m.Text = tt.text
		d, err := engine.Evaluate(context.Background(), m)
		if err != nil || d.Action != tt.action || len(d.Violations) != tt.matches {
			t.Fatalf("%q: %+v %v", tt.text, d, err)
		}
	}
	m := messageFixture()
	m.Text = "bad"
	m.Caption = "BAD"
	d, _ := engine.Evaluate(context.Background(), m)
	if len(d.Violations) != 2 {
		t.Fatal("duplicate text/caption match not deduplicated", d)
	}
	// Suffix/failure links are important to multi-pattern matching correctness.
	mm := compileMatcher([]model.Filter{{ID: "1", Term: "she", MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true}, {ID: "2", Term: "he", MatchMode: "SUBSTRING", Action: "MUTE", Enabled: true}, {ID: "3", Term: "hers", MatchMode: "SUBSTRING", Action: "WARN", Enabled: true}})
	if n := len(mm.match("ushers")); n != 3 {
		t.Fatal("Aho-Corasick suffix matches", n)
	}
	if NormalizeText("ي") == NormalizeText("ی") {
		t.Fatal("undocumented Arabic/Persian folding")
	}
}

func TestDecisionOrderIndependence(t *testing.T) {
	input := []model.Violation{{Checker: "LINK", Reason: "LOCK_LINK", Action: "WARN"}, {Checker: "FILTER", Reason: "FILTER_MATCH", Action: "BAN", FilterID: "x"}, {Checker: "PHOTO", Reason: "LOCK_PHOTO", Action: "MUTE"}}
	a := Decide(model.Decision{}, input)
	input[0], input[2] = input[2], input[0]
	b := Decide(model.Decision{}, input)
	if !reflect.DeepEqual(a, b) || a.Action != "BAN" || !a.Delete {
		t.Fatal("non-deterministic precedence", a, b)
	}
	d := Decide(model.Decision{}, []model.Violation{{Checker: "A", Action: "MUTE", DurationSeconds: 60}, {Checker: "B", Action: "MUTE", DurationSeconds: 120}})
	if d.DurationSeconds != 120 {
		t.Fatal("duration precedence")
	}
	d = Decide(model.Decision{}, []model.Violation{{Checker: "A", Action: "MUTE", DurationSeconds: 60}, {Checker: "B", Action: "MUTE"}})
	if d.DurationSeconds != 0 {
		t.Fatal("permanent precedence")
	}
}

type counterFunc func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error)

func (f counterFunc) Increment(c context.Context, s model.Scope, u int64, k string, r int64, w time.Duration, e int64) (int64, error) {
	return f(c, s, u, k, r, w, e)
}

type providerFunc func(int64, int64) (*Snapshot, bool)

func (f providerFunc) Pin(b, c int64) (*Snapshot, bool) { return f(b, c) }

func TestStatefulGuardsFailureScopeAndPinnedRevision(t *testing.T) {
	p := policyFixture()
	p.Flood = model.CounterPolicy{Enabled: true, Count: 10, WindowMS: 3000, Action: "BAN"}
	p.Limit = model.CounterPolicy{Enabled: true, Count: 5, WindowMS: 60000, Action: "DELETE"}
	s := build(t, p)
	pins := 0
	calls := 0
	e := &Engine{Provider: providerFunc(func(b, c int64) (*Snapshot, bool) { pins++; return s, true }), Counters: counterFunc(func(ctx context.Context, scope model.Scope, user int64, kind string, revision int64, window time.Duration, event int64) (int64, error) {
		calls++
		if scope != p.Scope || user != 42 || revision != 1 || event != 123 {
			t.Fatal("counter scope/revision")
		}
		if kind == "flood" && window != 3*time.Second || kind == "limit" && window != time.Minute {
			t.Fatal("window")
		}
		return 11, nil
	})}
	d, err := e.Evaluate(context.Background(), messageFixture())
	if err != nil || d.Action != "BAN" || pins != 1 || calls != 2 || d.Revision != 1 {
		t.Fatal(d, err, pins, calls)
	}
	e.Counters = counterFunc(func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error) {
		return 0, errors.New("redis unavailable")
	})
	d, err = e.Evaluate(context.Background(), messageFixture())
	if !errors.Is(err, ErrDependencyUnavailable) || d.Status != "DEPENDENCY_UNAVAILABLE" || d.Action == "ALLOW" {
		t.Fatal("counter failure silently allowed", d, err)
	}
	e.Counters = nil
	d, err = e.Evaluate(context.Background(), messageFixture())
	if err == nil || d.Action == "ALLOW" {
		t.Fatal("nil counter")
	}
	// The ordinary path never even invokes the counter adapter.
	p.Flood.Enabled = false
	p.Limit.Enabled = false
	e = engineFor(t, p)
	e.Counters = counterFunc(func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error) {
		t.Fatal("ordinary path performed external operation")
		return 0, nil
	})
	if _, err = e.Evaluate(context.Background(), messageFixture()); err != nil {
		t.Fatal(err)
	}
}

func TestStrictExpiryAndInvalidMessage(t *testing.T) {
	p := policyFixture()
	p.StrictEnabled = true
	p.StrictAction = "MUTE"
	p.StrictDurationSeconds = 1800
	p.Strict["PHOTO"] = true
	m := messageFixture()
	m.Photo = true
	d, err := engineFor(t, p).Evaluate(context.Background(), m)
	if err != nil || d.Action != "MUTE" || d.DurationSeconds != 1800 {
		t.Fatal(d, err)
	}
	now := time.Now()
	p = policyFixture()
	p.Locks["TEXT"] = model.Lock{Enabled: true, Action: "DELETE", ExpiresAt: &now}
	e := engineFor(t, p)
	e.Now = func() time.Time { return now }
	d, err = e.Evaluate(context.Background(), messageFixture())
	if err != nil || d.Action != "ALLOW" {
		t.Fatal("expiry boundary", d, err)
	}
	m = messageFixture()
	m.UserID = 0
	d, err = e.Evaluate(context.Background(), m)
	if !errors.Is(err, ErrInvalidMessage) || d.Action == "ALLOW" {
		t.Fatal("missing identity")
	}
	e.Provider = NewRegistry()
	m = messageFixture()
	d, err = e.Evaluate(context.Background(), m)
	if !errors.Is(err, ErrPolicyUnavailable) || d.Action == "ALLOW" {
		t.Fatal("missing policy")
	}
}

func TestConcurrentActivationAndEvaluation(t *testing.T) {
	r := NewRegistry()
	p := policyFixture()
	r.Activate(build(t, p))
	e := &Engine{Provider: r}
	var failures atomic.Int64
	var wg sync.WaitGroup
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				d, err := e.Evaluate(context.Background(), messageFixture())
				if err != nil || d.Revision < 1 || d.Status != "COMPLETE" {
					failures.Add(1)
				}
			}
		}()
	}
	for rev := int64(2); rev < 100; rev++ {
		p.Revision = rev
		if rev%2 == 0 {
			p.Locks["TEXT"] = model.Lock{Enabled: true, Action: "DELETE"}
		} else {
			delete(p.Locks, "TEXT")
		}
		r.Activate(build(t, p))
	}
	wg.Wait()
	if failures.Load() != 0 {
		t.Fatal("evaluation failures", failures.Load())
	}
}

func TestFilterPerformanceStructure(t *testing.T) {
	filters := make([]model.Filter, 200)
	for i := range filters {
		filters[i] = model.Filter{ID: fmt.Sprint(i), Term: fmt.Sprintf("term%04d", i), MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true}
	}
	m := compileMatcher(filters)
	if got := m.match("term0000 and term0199"); len(got) != 2 {
		t.Fatal(got)
	}
	if len(m.nodes) > 2000 {
		t.Fatal("unexpected unbounded matcher")
	}
}

func FuzzClassificationNoPanic(f *testing.F) {
	for _, s := range []string{"", "😀x", "https://example.org", "فارسی", "a@example.org", "1️⃣"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_ = Classify(model.Message{Text: s, Entities: []model.Entity{{Type: "url", Offset: -1, Length: 100000}}})
		_ = NormalizeText(s)
	})
}

func TestFilterWordBoundaries(t *testing.T) {
	for _, tt := range []struct {
		text string
		want bool
	}{{"foo", true}, {"(foo)", true}, {"foobar", false}, {"a_foo", false}, {"foo2", false}, {"فارسی foo!", true}} {
		m := compileMatcher([]model.Filter{{Term: "foo", MatchMode: "WORD", Action: "DELETE", Enabled: true}})
		if got := len(m.match(tt.text)) > 0; got != tt.want {
			t.Fatal(tt.text)
		}
	}
	if strings.Contains(NormalizeText("Cafe\u0301"), "e\u0301") {
		t.Fatal("NFC")
	}
}

func TestEvaluatePinnedRetainsOldCompleteRevision(t *testing.T) {
	p := policyFixture()
	r := NewRegistry()
	r.Activate(build(t, p))
	old, _ := r.Pin(1, -100)
	p.Revision = 2
	p.Locks["TEXT"] = model.Lock{Enabled: true, Action: "BAN"}
	r.Activate(build(t, p))
	e := &Engine{Provider: providerFunc(func(int64, int64) (*Snapshot, bool) { t.Fatal("EvaluatePinned reloaded snapshot"); return nil, false })}
	d, err := e.EvaluatePinned(context.Background(), messageFixture(), old)
	if err != nil || d.Revision != 1 || d.Action != "ALLOW" {
		t.Fatal(d, err)
	}
	m := messageFixture()
	m.BotID = 2
	d, err = e.EvaluatePinned(context.Background(), m, old)
	if !errors.Is(err, ErrPolicyUnavailable) || d.Action == "ALLOW" {
		t.Fatal("cross-bot pinned snapshot accepted")
	}
}

func TestPermissionAndExceptionExpiryPinnedSnapshot(t *testing.T) {
	now := time.Now().UTC()
	expiry := now.Add(time.Second)
	p := policyFixture()
	p.Members[42] = model.Member{Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_FILTERS": true}, PermissionExpires: map[string]time.Time{"MANAGE_FILTERS": expiry}}
	s := build(t, p)
	if !s.Authorize(p.Scope, 42, "MANAGE_FILTERS", now) || s.Authorize(p.Scope, 42, "MANAGE_FILTERS", expiry) {
		t.Fatal("permission expiry not enforced without snapshot replacement")
	}
	p.Members[42] = model.Member{Role: "VIP", Restrictions: map[string]bool{"LINK": true}, RestrictionExpires: map[string]time.Time{"LINK": expiry}}
	s = build(t, p)
	if s.permissions(42, now).Bypasses("LINK") || !s.permissions(42, expiry).Bypasses("LINK") {
		t.Fatal("restriction expiry not enforced")
	}
	p.Members[42] = model.Member{Role: "REGULAR", Exemptions: map[string]bool{"MESSAGE_LIMIT": true}, ExemptionExpires: map[string]time.Time{"MESSAGE_LIMIT": expiry}}
	s = build(t, p)
	if !s.permissions(42, now).Bypasses("LIMIT") || s.permissions(42, expiry).Bypasses("LIMIT") {
		t.Fatal("exemption expiry not enforced")
	}
}
func TestEditsAndServiceEventsDoNotConsumeMessageQuota(t *testing.T) {
	p := policyFixture()
	p.Flood = model.CounterPolicy{Enabled: true, Count: 1, WindowMS: 3000, Action: "BAN"}
	p.Limit = model.CounterPolicy{Enabled: true, Count: 1, WindowMS: 60000, Action: "DELETE"}
	e := engineFor(t, p)
	for _, service := range []bool{false, true} {
		m := messageFixture()
		m.Edited = !service
		m.Service = service
		d, err := e.Evaluate(context.Background(), m)
		if err != nil || d.Action != "ALLOW" {
			t.Fatal("event incorrectly counted as new sender message", d, err)
		}
	}
}

func TestStrictPrecedenceNeverDowngradesAndAppliesToFilterFloodLimit(t *testing.T) {
	// Normal BAN lock must NOT be downgraded by a weaker Strict MUTE action.
	p := policyFixture()
	p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "BAN"}
	p.StrictEnabled = true
	p.StrictAction = "MUTE"
	p.StrictDurationSeconds = 1800
	p.Strict["PHOTO"] = true
	m := messageFixture()
	m.Photo = true
	d, err := engineFor(t, p).Evaluate(context.Background(), m)
	if err != nil || d.Action != "BAN" || d.DurationSeconds != 0 {
		t.Fatalf("strict downgraded BAN lock: %+v %v", d, err)
	}

	// Normal permanent MUTE lock beats temporary Strict MUTE.
	p = policyFixture()
	p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "MUTE"}
	p.StrictEnabled = true
	p.StrictAction = "MUTE"
	p.StrictDurationSeconds = 1800
	p.Strict["PHOTO"] = true
	d, err = engineFor(t, p).Evaluate(context.Background(), m)
	if err != nil || d.Action != "MUTE" || d.DurationSeconds != 0 {
		t.Fatalf("temporary strict overrode permanent MUTE: %+v %v", d, err)
	}

	// Normal DELETE lock upgrades to Strict MUTE with duration.
	p = policyFixture()
	p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "DELETE"}
	p.StrictEnabled = true
	p.StrictAction = "MUTE"
	p.StrictDurationSeconds = 1800
	p.Strict["PHOTO"] = true
	d, err = engineFor(t, p).Evaluate(context.Background(), m)
	if err != nil || d.Action != "MUTE" || d.DurationSeconds != 1800 {
		t.Fatalf("strict did not upgrade DELETE lock: %+v %v", d, err)
	}

	// Strict applies to FILTER and FLOOD/LIMIT without downgrading stronger rules.
	p = policyFixture()
	p.Filters = []model.Filter{{ID: "f1", Term: "spam", MatchMode: "WORD", Action: "DELETE", Enabled: true}}
	p.Flood = model.CounterPolicy{Enabled: true, Count: 2, WindowMS: 3000, Action: "DELETE"}
	p.StrictEnabled = true
	p.StrictAction = "MUTE"
	p.StrictDurationSeconds = 900
	p.Strict["FILTER"] = true
	p.Strict["FLOOD"] = true
	e := engineFor(t, p)
	e.Counters = counterFunc(func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error) {
		return 3, nil
	})
	m = messageFixture()
	m.Text = "pure spam here"
	d, err = e.Evaluate(context.Background(), m)
	if err != nil || d.Action != "MUTE" || d.DurationSeconds != 900 || len(d.Violations) != 2 {
		t.Fatalf("strict FILTER/FLOOD mismatch: %+v %v", d, err)
	}
}

func TestAhoCorasickTriePathSuffixAndWordBoundaries(t *testing.T) {
	// Create >128 distinct starting bytes/terms to exercise buildTrie, sorted edge
	// binary search (>8 root edges), failure/suffix links, and WORD boundaries.
	filters := make([]model.Filter, 0, 150)
	for i := 0; i < 140; i++ {
		prefix := string(rune('a' + (i % 26)))
		filters = append(filters, model.Filter{
			ID:        fmt.Sprintf("pad-%03d", i),
			Term:      fmt.Sprintf("%s_noise_%03d", prefix, i),
			MatchMode: "SUBSTRING",
			Action:    "DELETE",
			Enabled:   true,
		})
	}
	filters = append(filters,
		model.Filter{ID: "ac-she", Term: "she", MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true},
		model.Filter{ID: "ac-he", Term: "he", MatchMode: "SUBSTRING", Action: "MUTE", Enabled: true},
		model.Filter{ID: "ac-hers", Term: "hers", MatchMode: "SUBSTRING", Action: "WARN", Enabled: true},
		model.Filter{ID: "ac-word", Term: "bad", MatchMode: "WORD", Action: "BAN", Enabled: true},
		model.Filter{ID: "ac-fa", Term: "فارسی", MatchMode: "WORD", Action: "MUTE", Enabled: true},
	)
	m := compileMatcher(filters)
	if len(m.nodes) == 0 {
		t.Fatal("expected Aho-Corasick trie to be built above smallMatcherThreshold")
	}
	if got := m.match("ushers ushers"); len(got) != 3 {
		t.Fatalf("AC suffix/dedup count = %d, want 3 (%+v)", len(got), got)
	}
	if got := m.match("badger"); len(got) != 0 {
		t.Fatalf("AC WORD mode matched inside word: %+v", got)
	}
	if got := m.match("really (BAD) فارسی!"); len(got) != 2 {
		t.Fatalf("AC WORD mode ASCII+Persian count = %d, want 2 (%+v)", len(got), got)
	}
}

func TestBotAdderAdminStatusAndNilSafety(t *testing.T) {
	p := policyFixture()
	p.Locks["BOTADDER"] = model.Lock{Enabled: true, Action: "BAN"}
	e := engineFor(t, p)

	m := messageFixture()
	m.NewMembers = []model.User{{ID: 999, IsBot: true}}
	d, err := e.Evaluate(context.Background(), m)
	if !errors.Is(err, ErrPolicyUnavailable) || d.Reason != "TELEGRAM_ADMIN_STATUS_UNKNOWN" || d.Action == "ALLOW" {
		t.Fatalf("unknown admin status not fail-closed: %+v %v", d, err)
	}

	m.TelegramAdminKnown = true
	m.IsTelegramAdmin = true
	d, err = e.Evaluate(context.Background(), m)
	if err != nil || d.Action != "ALLOW" {
		t.Fatalf("Telegram admin bot-adder should be allowed: %+v %v", d, err)
	}

	m.IsTelegramAdmin = false
	d, err = e.Evaluate(context.Background(), m)
	if err != nil || d.Action != "BAN" || d.Reason != "LOCK_BOTADDER" {
		t.Fatalf("non-admin bot-adder should be banned: %+v %v", d, err)
	}

	// Nil Engine and nil Snapshot fail closed safely without panicking.
	var nilEngine *Engine
	if d, err := nilEngine.Evaluate(context.Background(), messageFixture()); !errors.Is(err, ErrPolicyUnavailable) || d.Action == "ALLOW" {
		t.Fatalf("nil Engine.Evaluate = %+v %v", d, err)
	}
	if d, err := nilEngine.EvaluatePinned(context.Background(), messageFixture(), nil); !errors.Is(err, ErrPolicyUnavailable) || d.Action == "ALLOW" {
		t.Fatalf("nil Engine.EvaluatePinned = %+v %v", d, err)
	}
	var nilSnap *Snapshot
	if nilSnap.Revision() != 0 || nilSnap.Scope().Valid() || nilSnap.HasFilters() || nilSnap.Capability("DELETE_MESSAGES") || nilSnap.Option("X") != nil {
		t.Fatal("nil Snapshot accessors returned unexpected non-zero values")
	}
	if _, ok := nilSnap.Lock("LINK", time.Now()); ok {
		t.Fatal("nil Snapshot.Lock returned ok")
	}

	// Single-violation Decide fast path rejects invalid action safely.
	bad := Decide(model.Decision{}, []model.Violation{{Checker: "LINK", Action: "ALLOW"}})
	if bad.Status != "POLICY_UNAVAILABLE" || bad.Action != "NONE" || bad.Delete {
		t.Fatalf("Decide single invalid violation = %+v", bad)
	}
}

func TestRegistryConcurrentEvictAndEvaluation(t *testing.T) {
	r := NewRegistry()
	p := policyFixture()
	r.Activate(build(t, p))
	e := &Engine{Provider: r}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				d, err := e.Evaluate(context.Background(), messageFixture())
				if err != nil && !errors.Is(err, ErrPolicyUnavailable) {
					t.Errorf("unexpected error: %v", err)
				}
				if err == nil && d.Status != "COMPLETE" {
					t.Errorf("incomplete decision: %+v", d)
				}
				_ = r.Scopes()
				_ = r.Len()
			}
		}()
	}
	for rev := int64(2); rev < 50; rev++ {
		if rev%3 == 0 {
			r.Evict(p.Scope)
		}
		p.Revision = rev
		r.Activate(build(t, p))
	}
	wg.Wait()
}

func TestVIPStrictModeNoBypassAndExemptBehavior(t *testing.T) {
	ctx := context.Background()

	// Normal mode: VIP bypasses lock, filter, flood, and message limit.
	p := policyFixture()
	p.Members[2] = model.Member{Role: "VIP"}
	p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "DELETE"}
	p.Filters = []model.Filter{{ID: "f1", Term: "banned", MatchMode: "WORD", Action: "DELETE", Enabled: true}}
	p.Flood = model.CounterPolicy{Enabled: true, Count: 1, WindowMS: 3000, Action: "DELETE"}
	p.Limit = model.CounterPolicy{Enabled: true, Count: 1, WindowMS: 60000, Action: "DELETE"}
	e := engineFor(t, p)
	e.Counters = counterFunc(func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error) {
		return 5, nil
	})
	m := messageFixture()
	m.UserID = 2
	m.Photo = true
	m.Text = "banned"
	d, err := e.Evaluate(ctx, m)
	if err != nil || d.Action != "ALLOW" {
		t.Fatalf("VIP should bypass normal-mode rules, got %+v %v", d, err)
	}

	// Strict Mode active: VIP must NOT bypass Strict Mode for locks, filter, flood, or limit.
	p.StrictEnabled = true
	p.StrictAction = "MUTE"
	p.StrictDurationSeconds = 1200
	p.Strict["PHOTO"] = true
	p.Strict["FILTER"] = true
	p.Strict["FLOOD"] = true
	p.Strict["LIMIT"] = true
	p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "BAN"} // normal BAN bypassed by VIP, strict MUTE applies
	e = engineFor(t, p)
	e.Counters = counterFunc(func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error) {
		return 5, nil
	})
	d, err = e.Evaluate(ctx, m)
	if err != nil || d.Action != "MUTE" || d.DurationSeconds != 1200 || len(d.Violations) != 4 {
		t.Fatalf("VIP in Strict Mode = (%+v, %v), want MUTE/1200 with 4 violations", d, err)
	}

	// VIP with UPanel restriction on PHOTO loses normal-mode bypass too, so stronger normal BAN applies.
	p.Members[2] = model.Member{Role: "VIP", Restrictions: map[string]bool{"PHOTO": true}}
	e = engineFor(t, p)
	e.Counters = counterFunc(func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error) {
		return 5, nil
	})
	d, err = e.Evaluate(ctx, m)
	if err != nil || d.Action != "BAN" || d.DurationSeconds != 0 {
		t.Fatalf("UPanel-restricted VIP = (%+v, %v), want BAN/0", d, err)
	}

	// EXEMPT role retains Role == EXEMPT and bypasses LIMIT while remaining subject to PHOTO lock.
	p2 := policyFixture()
	p2.Members[3] = model.Member{Role: "EXEMPT", Exemptions: map[string]bool{"FORCE_ADD": true, "FORCE_JOIN": true, "MESSAGE_LIMIT": true}}
	p2.Limit = model.CounterPolicy{Enabled: true, Count: 1, WindowMS: 60000, Action: "DELETE"}
	p2.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "DELETE"}
	s2 := build(t, p2)
	if got := s2.Role(p2.Scope, 3, time.Now().UTC()); got != "EXEMPT" {
		t.Fatalf("EXEMPT role = %q, want EXEMPT", got)
	}
	e2 := engineFor(t, p2)
	e2.Counters = counterFunc(func(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error) {
		return 9, nil
	})
	m2 := messageFixture()
	m2.UserID = 3
	if d, err = e2.Evaluate(ctx, m2); err != nil || d.Action != "ALLOW" {
		t.Fatalf("EXEMPT should bypass LIMIT, got %+v %v", d, err)
	}
	m2.Photo = true
	if d, err = e2.Evaluate(ctx, m2); err != nil || d.Action != "DELETE" || d.Reason != "LOCK_PHOTO" {
		t.Fatalf("EXEMPT should not bypass PHOTO lock, got %+v %v", d, err)
	}
}

