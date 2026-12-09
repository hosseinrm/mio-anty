package engagement

import (
	"context"
	"encoding/json"
	"errors"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/store"
	"groupmanager/internal/telegram"
	"strings"
	"testing"
	"time"
)

type fakeLinkResolver struct {
	link  string
	err   error
	calls int
}

func (f *fakeLinkResolver) ActiveGroupLink(context.Context, model.Scope) (string, error) {
	f.calls++
	return f.link, f.err
}

func TestWelcomeVariablesAndEscaping(t *testing.T) {
	p := model.Policy{Scope: model.Scope{BotID: 1, ChatID: -1}, SchemaVersion: 1, Revision: 1, OwnerID: 3, Lifecycle: "ACTIVE"}
	_ = p.Seal()
	s, e := checker.Compile(p)
	if e != nil {
		t.Fatal(e)
	}
	v := RenderWelcome("Hi !mention, !firstname !userid !groupname !date", model.User{ID: 4, FirstName: "<script>"}, "<group>", s, time.Date(2026, 12, 9, 1, 2, 3, 0, time.UTC))
	for _, want := range []string{`tg://user?id=4`, `&lt;script&gt;`, `&lt;group&gt;`, `2026-12-09`} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %s", want)
		}
	}
	if strings.Contains(v, "<script>") {
		t.Fatal("HTML injection")
	}
}
func TestMediaAllowlist(t *testing.T) {
	if !validMedia("sendPhoto", "photo", "telegram-file-id") || validMedia("sendPhoto", "video", "file") || validMedia("sendPhoto", "photo", "https://untrusted.example") {
		t.Fatal("invalid media accepted")
	}
}

func TestWelcomeGroupLinkResolverAndNilServiceGuard(t *testing.T) {
	ctx := context.Background()
	sc := model.Scope{BotID: 1, ChatID: -100}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	// T-B03: nil Service.Build returns nil without panicking.
	var nilSvc *Service
	if actions, err := nilSvc.Build(ctx, telegram.Update{ID: 1, Message: &telegram.Message{Chat: telegram.Chat{ID: -100, Title: "G"}}}, model.Message{Scope: sc}, nil); err != nil || actions != nil {
		t.Fatalf("nil Service.Build = (%+v, %v)", actions, err)
	}

	buildSnap := func(w Welcome, legacyLink bool) *checker.Snapshot {
		rawWelcome, _ := json.Marshal(w)
		settings := map[string]json.RawMessage{"WELCOME": rawWelcome}
		if legacyLink {
			settings["GROUP_LINK"] = json.RawMessage(`{"text":"https://t.me/staleLegacy"}`)
		}
		p := model.Policy{Scope: sc, SchemaVersion: 1, Revision: 1, OwnerID: 3, Lifecycle: "ACTIVE", Settings: settings}
		if err := p.Seal(); err != nil {
			t.Fatal(err)
		}
		snap, err := checker.Compile(p)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}

	u := telegram.Update{ID: 10, Message: &telegram.Message{ID: 10, Chat: telegram.Chat{ID: -100, Title: "Team"}}}
	msg := model.Message{
		Scope:      sc,
		UpdateID:   10,
		MessageID:  10,
		NewMembers: []model.User{{ID: 20, FirstName: "Alice"}, {ID: 21, FirstName: "Bob"}, {ID: 22, FirstName: "HelperBot", IsBot: true}},
	}

	// T-G03: resolves decrypted link once for multiple human joins, HTML-escapes it, and ignores legacy Policy.Settings GROUP_LINK.
	resolver := &fakeLinkResolver{link: "https://t.me/+secret&invite"}
	svc := &Service{Links: resolver, Now: func() time.Time { return now }}
	snap := buildSnap(Welcome{Enabled: true, Text: "Join !mention via !grouplink"}, true)
	actions, err := svc.Build(ctx, u, msg, snap)
	if err != nil || len(actions) != 2 || resolver.calls != 1 {
		t.Fatalf("Build with !grouplink = (len=%d, calls=%d, err=%v)", len(actions), resolver.calls, err)
	}
	for _, act := range actions {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(act.Payload, &body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body.Text, "https://t.me/+secret&amp;invite") || strings.Contains(body.Text, "staleLegacy") {
			t.Fatalf("unexpected welcome link rendering: %q", body.Text)
		}
	}

	// When !grouplink is absent from template, LinkResolver is not called at all.
	resolver = &fakeLinkResolver{link: "https://t.me/+unused"}
	svc = &Service{Links: resolver, Now: func() time.Time { return now }}
	snapNoLink := buildSnap(Welcome{Enabled: true, Text: "Welcome !mention"}, false)
	if _, err := svc.Build(ctx, u, msg, snapNoLink); err != nil || resolver.calls != 0 {
		t.Fatalf("Build without !grouplink called resolver %d times (err=%v)", resolver.calls, err)
	}

	// ErrNotFound and ErrEncryptionUnavailable gracefully expand !grouplink to empty string.
	for _, softErr := range []error{store.ErrNotFound, store.ErrEncryptionUnavailable} {
		resolver = &fakeLinkResolver{err: softErr}
		svc = &Service{Links: resolver, Now: func() time.Time { return now }}
		actions, err = svc.Build(ctx, u, msg, snap)
		if err != nil || len(actions) != 2 {
			t.Fatalf("soft error %v failed Build: len=%d err=%v", softErr, len(actions), err)
		}
		if strings.Contains(string(actions[0].Payload), "!grouplink") {
			t.Fatalf("unexpanded !grouplink placeholder: %s", actions[0].Payload)
		}
	}

	// Unexpected store errors propagate so worker retries instead of silently dropping link.
	resolver = &fakeLinkResolver{err: errors.New("db timeout")}
	svc = &Service{Links: resolver, Now: func() time.Time { return now }}
	if _, err := svc.Build(ctx, u, msg, snap); err == nil {
		t.Fatal("expected unexpected LinkResolver error to propagate")
	}
}

