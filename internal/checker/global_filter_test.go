package checker

import (
	"context"
	"fmt"
	"groupmanager/internal/model"
	"strings"
	"sync"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func globalWordList(total int, base ...string) []string {
	words := make([]string, 0, total+len(base))
	words = append(words, base...)
	for i := 0; len(words) < total; i++ {
		words = append(words, fmt.Sprintf("global-filler-term-%04d", i))
	}
	return words
}

func TestParseSeedWordsAndEmbeddedSeed(t *testing.T) {
	if strings.TrimSpace(DefaultSeedContent()) == "" {
		t.Fatal("embedded default filter seed must not be empty")
	}
	seedWords := DefaultSeedWords()
	if len(seedWords) < 10 {
		t.Fatalf("expected at least 10 default seed words, got %d", len(seedWords))
	}
	for _, w := range seedWords {
		if w == "" || w != NormalizeText(w) {
			t.Fatalf("seed word not normalized: %q", w)
		}
	}

	raw := "\ufeff# Header comment\n" +
		"   # Indented comment\n" +
		"\n" +
		"   \t  \n" +
		"  FreeCrypto  \n" +
		"freecrypto\n" +
		"CAFE\u0301\n" +
		"café\n" +
		"Straẞe\n" +
		"strasse\n" +
		"می\u200cخواهم\n" +
		string([]byte{0xff, 0xfe}) + "\n" +
		strings.Repeat("a", 257) + "\n"

	parsed := ParseSeedWords(raw)
	want := []string{
		NormalizeText("FreeCrypto"),
		NormalizeText("CAFE\u0301"),
		NormalizeText("Straẞe"),
		NormalizeText("می\u200cخواهم"),
	}
	if len(parsed) != len(want) {
		t.Fatalf("parsed %v, want %v", parsed, want)
	}
	for i := range want {
		if parsed[i] != want[i] {
			t.Fatalf("parsed[%d] = %q, want %q", i, parsed[i], want[i])
		}
	}
}

func TestGlobalFilterMatchWithExclusions(t *testing.T) {
	t.Run("NilAndEmptyManagerSafety", func(t *testing.T) {
		var nilMgr *GlobalFilterManager
		if nilMgr.Ready() || nilMgr.WordCount() != 0 || nilMgr.Contains("spam") {
			t.Fatal("nil manager must report empty/not-ready")
		}
		if w, ok := nilMgr.MatchWithExclusions("spam", nil); ok || w != "" {
			t.Fatalf("expected no match on nil manager, got (%q, %v)", w, ok)
		}
		if n := nilMgr.ReplaceWords([]string{"spam"}); n != 0 {
			t.Fatalf("nil manager ReplaceWords = %d, want 0", n)
		}

		emptyMgr := NewGlobalFilterManager()
		if emptyMgr.Ready() || emptyMgr.WordCount() != 0 || emptyMgr.Contains("spam") {
			t.Fatal("fresh manager must report not-ready and empty")
		}
		if w, ok := emptyMgr.MatchWithExclusions("spam", nil); ok || w != "" {
			t.Fatalf("expected no match on empty manager, got (%q, %v)", w, ok)
		}

		e := engineFor(t, policyFixture())
		// Engine with GlobalFilter == nil must allow clean messages.
		d, err := e.Evaluate(context.Background(), messageFixture())
		if err != nil || d.Action != "ALLOW" {
			t.Fatalf("expected ALLOW with nil GlobalFilter, got (%+v, %v)", d, err)
		}

		// Engine with unpopulated GlobalFilter must also allow.
		e.GlobalFilter = emptyMgr
		d, err = e.Evaluate(context.Background(), messageFixture())
		if err != nil || d.Action != "ALLOW" {
			t.Fatalf("expected ALLOW with empty GlobalFilter, got (%+v, %v)", d, err)
		}
	})

	modes := []struct {
		name      string
		wordCount int
	}{
		{name: "SmallMatcher", wordCount: 16},
		{name: "AhoCorasickTrie", wordCount: 200},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			g := NewGlobalFilterManager()
			words := globalWordList(mode.wordCount,
				"spam",
				"spamlink",
				"badword",
				"scamoffer",
				"CAFE\u0301",
				"Straẞe",
				"می\u200cخواهم",
				"كريم",
				"كلمه_تست_ي",
				"bad-word",
			)
			stored := g.ReplaceWords(words)
			if !g.Ready() || g.WordCount() != int64(stored) || stored < mode.wordCount {
				t.Fatalf("unexpected manager state: ready=%v count=%d stored=%d", g.Ready(), g.WordCount(), stored)
			}
			if !g.Contains("SPAM") || !g.Contains("café") || !g.Contains("strasse") || g.Contains("not-in-list") {
				t.Fatal("Contains normalization check failed")
			}

			t.Run("GlobalOnlyViolation", func(t *testing.T) {
				p := policyFixture() // UseDefaultFilter == nil -> defaults to true
				s := build(t, p)
				if !s.UseDefaultFilter || s.CustomAllow != nil {
					t.Fatalf("expected default UseDefaultFilter=true and nil CustomAllow, got (%v, %v)", s.UseDefaultFilter, s.CustomAllow)
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				m := messageFixture()
				m.Text = "check out this BADWORD right now"
				d, err := e.Evaluate(context.Background(), m)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "DELETE" || !d.Delete || d.Reason != "GLOBAL_FILTER_MATCH" {
					t.Fatalf("expected DELETE/GLOBAL_FILTER_MATCH, got %+v", d)
				}
				if len(d.Violations) != 1 || d.Violations[0].Checker != "FILTER" {
					t.Fatalf("unexpected violations: %+v", d.Violations)
				}
			})

			t.Run("UseDefaultFilterFalseAllowsGlobalWord", func(t *testing.T) {
				p := policyFixture()
				p.UseDefaultFilter = boolPtr(false)
				s := build(t, p)
				if s.UseDefaultFilter {
					t.Fatal("expected UseDefaultFilter=false on compiled snapshot")
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				m := messageFixture()
				m.Text = "contains badword and scamoffer"
				d, err := e.Evaluate(context.Background(), m)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "ALLOW" || d.Delete || d.Reason != "NO_VIOLATION" {
					t.Fatalf("expected ALLOW when UseDefaultFilter=false, got %+v", d)
				}
			})

			t.Run("CustomAllowExemptsGlobalWord", func(t *testing.T) {
				p := policyFixture()
				p.Filters = []model.Filter{
					{ID: "allow-1", Term: "  BADWORD ", Action: "ALLOW", Enabled: true},
				}
				s := build(t, p)
				if s.HasFilters() {
					t.Fatal("ALLOW filter must not be compiled into custom deny matcher")
				}
				if _, ok := s.CustomAllow["badword"]; !ok {
					t.Fatalf("expected normalized badword in CustomAllow, got %v", s.CustomAllow)
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				m := messageFixture()
				m.Text = "this group explicitly allows BADWORD in discussion"
				d, err := e.Evaluate(context.Background(), m)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "ALLOW" || d.Delete {
					t.Fatalf("expected ALLOW for exempted word, got %+v", d)
				}
			})

			t.Run("MixedCustomAllowAndGlobalDenyMustViolate", func(t *testing.T) {
				p := policyFixture()
				p.Filters = []model.Filter{
					{ID: "allow-1", Term: "badword", Action: "ALLOW", Enabled: true},
					{ID: "allow-2", Term: "spam", Action: "ALLOW", Enabled: true},
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				cases := []struct {
					name string
					text string
				}{
					{name: "AllowBeforeDeny", text: "badword followed by scamoffer"},
					{name: "DenyBeforeAllow", text: "scamoffer followed by badword"},
					{name: "PrefixAllowedSuffixOverlapDenied", text: "here is a spamlink inside text"},
					{name: "MultipleAllowedThenDeniedAtEnd", text: "badword and spam and finally scamoffer"},
				}
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						m := messageFixture()
						m.Text = tc.text
						d, err := e.Evaluate(context.Background(), m)
						if err != nil {
							t.Fatal(err)
						}
						if d.Action != "DELETE" || !d.Delete || d.Reason != "GLOBAL_FILTER_MATCH" {
							t.Fatalf("%s: expected DELETE/GLOBAL_FILTER_MATCH, got %+v", tc.name, d)
						}
					})
				}

				// Direct MatchWithExclusions check on overlapping prefix/word.
				allow := map[string]struct{}{"spam": {}, "badword": {}}
				if w, ok := g.MatchWithExclusions("only spam and badword here", allow); ok || w != "" {
					t.Fatalf("expected no match when all words exempted, got (%q, %v)", w, ok)
				}
				if w, ok := g.MatchWithExclusions("badword and spamlink", allow); !ok || w != "spamlink" {
					t.Fatalf("expected spamlink match, got (%q, %v)", w, ok)
				}
			})

			t.Run("CustomDenyWhenUseDefaultFilterFalse", func(t *testing.T) {
				p := policyFixture()
				p.UseDefaultFilter = boolPtr(false)
				p.Filters = []model.Filter{
					{ID: "deny-1", Term: "localban", MatchMode: "SUBSTRING", Action: "WARN", Enabled: true},
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				m := messageFixture()
				m.Text = "badword is fine, but localban is blocked"
				d, err := e.Evaluate(context.Background(), m)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "WARN" || !d.Delete || d.Reason != "FILTER_MATCH" {
					t.Fatalf("expected custom WARN/FILTER_MATCH, got %+v", d)
				}
				if len(d.Violations) != 1 || d.Violations[0].FilterID != "deny-1" {
					t.Fatalf("expected custom FilterID deny-1, got %+v", d.Violations)
				}
			})

			t.Run("CustomDenyPrecedenceOverGlobalDefault", func(t *testing.T) {
				p := policyFixture()
				p.Filters = []model.Filter{
					{ID: "deny-override", Term: "badword", MatchMode: "SUBSTRING", Action: "BAN", Enabled: true},
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				m := messageFixture()
				m.Text = "contains badword"
				d, err := e.Evaluate(context.Background(), m)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "BAN" || d.Reason != "FILTER_MATCH" || len(d.Violations) != 1 || d.Violations[0].FilterID != "deny-override" {
					t.Fatalf("expected custom BAN precedence over global DELETE, got %+v", d)
				}
			})

			t.Run("CaptionMatchingAndExemption", func(t *testing.T) {
				p := policyFixture()
				p.Filters = []model.Filter{
					{ID: "allow-1", Term: "badword", Action: "ALLOW", Enabled: true},
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				// Exempted word only in caption -> ALLOW.
				mAllow := messageFixture()
				mAllow.Text = ""
				mAllow.Caption = "photo caption with badword"
				d, err := e.Evaluate(context.Background(), mAllow)
				if err != nil || d.Action != "ALLOW" {
					t.Fatalf("expected caption ALLOW for exempted word, got (%+v, %v)", d, err)
				}

				// Non-exempted global word in caption -> DELETE.
				mDeny := messageFixture()
				mDeny.Text = "clean body text"
				mDeny.Caption = "badword and scamoffer in caption"
				d, err = e.Evaluate(context.Background(), mDeny)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "DELETE" || !d.Delete || d.Reason != "GLOBAL_FILTER_MATCH" {
					t.Fatalf("expected caption global violation, got %+v", d)
				}
			})

			t.Run("DisabledAllowDoesNotExempt", func(t *testing.T) {
				p := policyFixture()
				p.Filters = []model.Filter{
					{ID: "allow-disabled", Term: "badword", Action: "ALLOW", Enabled: false},
				}
				e := engineFor(t, p)
				e.GlobalFilter = g

				m := messageFixture()
				m.Text = "message with badword"
				d, err := e.Evaluate(context.Background(), m)
				if err != nil || d.Action != "DELETE" || d.Reason != "GLOBAL_FILTER_MATCH" {
					t.Fatalf("disabled ALLOW must not exempt global word, got (%+v, %v)", d, err)
				}
			})

			t.Run("StrictModeAndVIPInteraction", func(t *testing.T) {
				// Normal mode: VIP bypasses global filter.
				pNormal := policyFixture()
				pNormal.Members[42] = model.Member{Role: "VIP"}
				eNormal := engineFor(t, pNormal)
				eNormal.GlobalFilter = g

				m := messageFixture()
				m.Text = "vip sends badword"
				d, err := eNormal.Evaluate(context.Background(), m)
				if err != nil || d.Action != "ALLOW" {
					t.Fatalf("expected VIP to bypass global filter in normal mode, got (%+v, %v)", d, err)
				}

				// Strict mode on FILTER: VIP does NOT bypass and action escalates to MUTE 300s.
				pStrict := policyFixture()
				pStrict.Members[42] = model.Member{Role: "VIP"}
				pStrict.StrictEnabled = true
				pStrict.Strict["FILTER"] = true
				pStrict.StrictAction = "MUTE"
				pStrict.StrictDurationSeconds = 300
				eStrict := engineFor(t, pStrict)
				eStrict.GlobalFilter = g

				d, err = eStrict.Evaluate(context.Background(), m)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "MUTE" || d.DurationSeconds != 300 || !d.Delete || d.Reason != "GLOBAL_FILTER_MATCH" {
					t.Fatalf("expected VIP strict escalation MUTE/300s on global filter, got %+v", d)
				}

				// Regular user in strict mode also escalates to MUTE 300s.
				mReg := messageFixture()
				mReg.UserID = 99
				mReg.Text = "regular sends scamoffer"
				d, err = eStrict.Evaluate(context.Background(), mReg)
				if err != nil {
					t.Fatal(err)
				}
				if d.Action != "MUTE" || d.DurationSeconds != 300 || !d.Delete || d.Reason != "GLOBAL_FILTER_MATCH" {
					t.Fatalf("expected regular strict escalation MUTE/300s on global filter, got %+v", d)
				}
			})

			t.Run("NormalizationParityNFCUnicodePersianArabicZWNJ", func(t *testing.T) {
				p := policyFixture()
				e := engineFor(t, p)
				e.GlobalFilter = g

				// NFC + Unicode case-folding parity.
				for _, text := range []string{
					"visit café now",
					"visit CAFE\u0301 now",
					"walk down STRASSE",
					"walk down straße",
					"متن فارسی می\u200cخواهم اینجا",
					"نص عربي كريم هنا",
				} {
					m := messageFixture()
					m.Text = text
					d, err := e.Evaluate(context.Background(), m)
					if err != nil || d.Action != "DELETE" || d.Reason != "GLOBAL_FILTER_MATCH" {
						t.Fatalf("expected global match for %q, got (%+v, %v)", text, d, err)
					}
				}

				// Exact parity with internal/model/text.go: Arabic ي/ك are NOT silently folded to Persian ی/ک.
				mPersianVariant := messageFixture()
				mPersianVariant.Text = "متن فارسی کریم بدون معادل عربی"
				d, err := e.Evaluate(context.Background(), mPersianVariant)
				if err != nil || d.Action != "ALLOW" {
					t.Fatalf("expected ALLOW (exact NormalizeText parity, no undocumented Arabic/Persian folding), got (%+v, %v)", d, err)
				}

				// CustomAllow normalization parity for NFC and ZWNJ Persian terms.
				pAllow := policyFixture()
				pAllow.Filters = []model.Filter{
					{ID: "allow-nfc", Term: "café", Action: "ALLOW", Enabled: true},
					{ID: "allow-zwnj", Term: "می\u200cخواهم", Action: "ALLOW", Enabled: true},
				}
				eAllow := engineFor(t, pAllow)
				eAllow.GlobalFilter = g

				for _, text := range []string{
					"CAFE\u0301 is allowed here",
					"متن می\u200cخواهم مجاز است",
				} {
					m := messageFixture()
					m.Text = text
					d, err := eAllow.Evaluate(context.Background(), m)
					if err != nil || d.Action != "ALLOW" {
						t.Fatalf("expected ALLOW for normalized CustomAllow %q, got (%+v, %v)", text, d, err)
					}
				}

				// Punctuation and spacing variation parity with internal/model/text.go:
				// surrounding punctuation/whitespace still triggers substring matches,
				// while internal punctuation and spacing are preserved (never stripped).
				for _, text := range []string{
					"alert: (BADWORD)!",
					"«كريم».",
					"  ...می\u200cخواهم،  ",
					"«كلمه_تست_ي»!",
					"[BAD-WORD],",
				} {
					if NormalizeText(text) != model.NormalizeText(text) {
						t.Fatalf("NormalizeText parity drift for %q", text)
					}
					m := messageFixture()
					m.Text = text
					d, err := e.Evaluate(context.Background(), m)
					if err != nil || d.Action != "DELETE" || d.Reason != "GLOBAL_FILTER_MATCH" {
						t.Fatalf("expected global match with surrounding punctuation/spacing for %q, got (%+v, %v)", text, d, err)
					}
				}
				for _, text := range []string{
					"contains bad word with space instead of hyphen",
					"كلمه تست ي با فاصله به جای زیرخط",
					"متن می خواهم با فاصله معمولی به جای نیم‌فاصله",
				} {
					if NormalizeText(text) != model.NormalizeText(text) {
						t.Fatalf("NormalizeText parity drift for %q", text)
					}
					m := messageFixture()
					m.Text = text
					d, err := e.Evaluate(context.Background(), m)
					if err != nil || d.Action != "ALLOW" {
						t.Fatalf("expected ALLOW when internal punctuation/spacing differs (%q), got (%+v, %v)", text, d, err)
					}
				}
			})
		})
	}
}

func TestGlobalFilterConcurrentSwapRace(t *testing.T) {
	g := NewGlobalFilterManager()
	smallWords := globalWordList(16, "alpha-bad", "beta-allow")
	largeWords := globalWordList(220, "alpha-bad", "beta-allow", "gamma-bad")
	g.ReplaceWords(smallWords)

	p := policyFixture()
	p.Filters = []model.Filter{
		{ID: "allow-beta", Term: "beta-allow", Action: "ALLOW", Enabled: true},
	}
	e := engineFor(t, p)
	e.GlobalFilter = g

	ctx := context.Background()
	const readers = 8
	const iterations = 250

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// Writer continuously swaps between small matcher, Aho-Corasick trie, and empty list.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			switch i % 3 {
			case 0:
				g.ReplaceWords(smallWords)
			case 1:
				g.ReplaceWords(largeWords)
			case 2:
				g.ReplaceWords(nil)
			}
		}
	}()

	var readerWG sync.WaitGroup
	errCh := make(chan error, readers)
	for r := 0; r < readers; r++ {
		readerWG.Add(1)
		go func(id int) {
			defer readerWG.Done()
			msgBad := messageFixture()
			msgBad.Text = "beta-allow and alpha-bad"
			msgClean := messageFixture()
			msgClean.Text = "completely clean beta-allow message"
			for i := 0; i < iterations; i++ {
				if _, err := e.Evaluate(ctx, msgBad); err != nil {
					errCh <- err
					return
				}
				d, err := e.Evaluate(ctx, msgClean)
				if err != nil {
					errCh <- err
					return
				}
				if d.Action != "ALLOW" {
					errCh <- fmt.Errorf("clean/exempted message unexpectedly blocked: %+v", d)
					return
				}
				_ = g.Contains("alpha-bad")
				_ = g.WordCount()
				_ = g.Ready()
				_, _ = g.MatchWithExclusions("beta-allow and gamma-bad", map[string]struct{}{"beta-allow": {}})
			}
		}(r)
	}

	readerWG.Wait()
	close(stop)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
}

func BenchmarkFullEvaluationWithGlobalFilter(b *testing.B) {
	g := NewGlobalFilterManager()
	g.ReplaceWords(globalWordList(1000))

	e := engineFor(b, benchmarkPolicy(100))
	e.GlobalFilter = g

	m := messageFixture()
	m.Text = "a routine group discussion message with no blocked content."
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		d, err := e.Evaluate(ctx, m)
		if err != nil || d.Action != "ALLOW" {
			b.Fatalf("unexpected decision: %+v, err=%v", d, err)
		}
	}
}

func BenchmarkFullEvaluationWithGlobalFilterAndExclusions(b *testing.B) {
	g := NewGlobalFilterManager()
	g.ReplaceWords(globalWordList(1000, "allowed-global-word"))

	p := benchmarkPolicy(100)
	p.Filters = append(p.Filters, model.Filter{
		ID:      "allow-1",
		Term:    "allowed-global-word",
		Action:  "ALLOW",
		Enabled: true,
	})
	e := engineFor(b, p)
	e.GlobalFilter = g

	m := messageFixture()
	m.Text = "a routine group discussion with allowed-global-word and no blocked content."
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		d, err := e.Evaluate(ctx, m)
		if err != nil || d.Action != "ALLOW" {
			b.Fatalf("unexpected decision: %+v, err=%v", d, err)
		}
	}
}

func BenchmarkGlobalFilterMatchWithExclusions(b *testing.B) {
	g := NewGlobalFilterManager()
	g.ReplaceWords(globalWordList(1000, "allowed-global-word"))
	allow := map[string]struct{}{"allowed-global-word": {}}
	text := "ordinary discussion containing allowed-global-word without any forbidden term"

	b.ReportAllocs()
	for b.Loop() {
		if _, ok := g.MatchWithExclusions(text, allow); ok {
			b.Fatal("unexpected global match")
		}
	}
}
