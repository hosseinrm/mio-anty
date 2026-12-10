package checker

import (
	"context"
	"fmt"
	"groupmanager/internal/model"
	"strings"
	"testing"
	"time"
)

func benchmarkPolicy(filters int) model.Policy {
	p := policyFixture()
	for _, code := range []string{"LINK", "HYPER", "PHOTO", "VIDEO", "VOICE", "SPOILER"} {
		p.Locks[code] = model.Lock{Enabled: true, Action: "DELETE"}
	}
	for i := 0; i < filters; i++ {
		p.Filters = append(p.Filters, model.Filter{ID: fmt.Sprint(i), Term: fmt.Sprintf("blocked-term-%04d", i), MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true})
	}
	return p
}
func BenchmarkNormalization(b *testing.B) {
	m := messageFixture()
	m.Text = "An ordinary multilingual message: سلام به همه 🌹"
	b.ReportAllocs()
	for b.Loop() {
		_ = Classify(m)
	}
}
func BenchmarkTextNormalization(b *testing.B) {
	text := "CAFE\u0301 Straẞe فارسی English"
	b.ReportAllocs()
	for b.Loop() {
		_ = NormalizeText(text)
	}
}
func BenchmarkSnapshotLookup(b *testing.B) {
	r := NewRegistry()
	r.Activate(build(b, policyFixture()))
	b.ReportAllocs()
	for b.Loop() {
		s, ok := r.Pin(1, -100)
		if !ok || s.Revision() != 1 {
			b.Fatal("snapshot missing")
		}
	}
}
func BenchmarkPermissionEvaluation(b *testing.B) {
	p := policyFixture()
	p.Members[42] = model.Member{Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_LOCKS": true}}
	s := build(b, p)
	now := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		_ = s.Authorize(p.Scope, 42, "MANAGE_LOCKS", now)
	}
}
func BenchmarkFilterMatchers(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		p := benchmarkPolicy(n)
		m := compileMatcher(p.Filters)
		text := strings.Repeat("ordinary text پیام فارسی ", 4)
		b.Run(fmt.Sprintf("AC-%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = m.match(text)
			}
		})
		patterns := make([]string, n)
		for i, f := range p.Filters {
			patterns[i] = NormalizeText(f.Term)
		}
		b.Run(fmt.Sprintf("Contains-%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				normalized := NormalizeText(text)
				for _, term := range patterns {
					if strings.Contains(normalized, term) {
						b.Fatal("unexpected match")
					}
				}
			}
		})
	}
}
func BenchmarkCheckerExecution(b *testing.B) {
	p := policyFixture()
	p.Locks["PHOTO"] = model.Lock{Enabled: true, Action: "DELETE"}
	e := engineFor(b, p)
	m := messageFixture()
	m.Photo = true
	b.ReportAllocs()
	for b.Loop() {
		if _, err := e.Evaluate(context.Background(), m); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkDecisionEngine(b *testing.B) {
	input := []model.Violation{{Checker: "LINK", Action: "WARN", Reason: "LOCK_LINK"}, {Checker: "FILTER", Action: "DELETE", Reason: "FILTER_MATCH"}}
	base := model.Decision{Scope: model.Scope{BotID: 1, ChatID: -100}, Revision: 1}
	b.ReportAllocs()
	for b.Loop() {
		_ = Decide(base, input)
	}
}
func BenchmarkFullEvaluation(b *testing.B) {
	e := engineFor(b, benchmarkPolicy(100))
	m := messageFixture()
	m.Text = "A routine group discussion message with no blocked content."
	b.ReportAllocs()
	for b.Loop() {
		if _, err := e.Evaluate(context.Background(), m); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkConcurrentEvaluation(b *testing.B) {
	e := engineFor(b, benchmarkPolicy(100))
	m := messageFixture()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := e.Evaluate(context.Background(), m); err != nil {
				b.Fatal(err)
			}
		}
	})
}
func BenchmarkSnapshotReplacement(b *testing.B) {
	p := benchmarkPolicy(100)
	s := build(b, p)
	r := NewRegistry()
	r.Activate(s)
	b.ReportAllocs()
	for b.Loop() {
		p.Revision++
		s = build(b, p)
		r.Activate(s)
	}
}
func BenchmarkFullEvaluationVIPBypass(b *testing.B) {
	g := NewGlobalFilterManager()
	g.ReplaceWords(globalWordList(1000))

	p := benchmarkPolicy(100)
	p.Members[42] = model.Member{Role: "VIP"}
	e := engineFor(b, p)
	e.GlobalFilter = g
	m := messageFixture()
	m.Text = "A VIP message with https://example.org and blocked-term-0001 and global-filler-term-0001"
	b.ReportAllocs()
	for b.Loop() {
		d, err := e.Evaluate(context.Background(), m)
		if err != nil || d.Action != "ALLOW" {
			b.Fatal(d, err)
		}
	}
}
func BenchmarkFilterTrie1000WithMatches(b *testing.B) {
	p := benchmarkPolicy(1000)
	m := compileMatcher(p.Filters)
	text := "ordinary discussion containing blocked-term-0000 and blocked-term-0999"
	b.ReportAllocs()
	for b.Loop() {
		if got := m.match(text); len(got) != 2 {
			b.Fatalf("expected 2 matches, got %d", len(got))
		}
	}
}
