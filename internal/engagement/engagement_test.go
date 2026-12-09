package engagement

import (
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"strings"
	"testing"
	"time"
)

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
