package checker

import (
	"groupmanager/internal/model"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeText deliberately uses NFC, not compatibility or Arabic/Persian
// letter folding. Case folding is Unicode-aware. Policy compilation and message
// normalization share these exact semantics.
func NormalizeText(s string) string { return model.NormalizeText(s) }

type node struct {
	next   map[byte]int
	fail   int
	output []int
}
type pattern struct {
	filter model.Filter
	term   string
}
type matcher struct {
	nodes    []node
	patterns []pattern
}

func compileMatcher(filters []model.Filter) *matcher {
	m := &matcher{nodes: []node{{next: map[byte]int{}}}}
	for _, f := range filters {
		if !f.Enabled {
			continue
		}
		term := NormalizeText(f.Term)
		f.Normalized = term
		idx := len(m.patterns)
		m.patterns = append(m.patterns, pattern{filter: f, term: term})
		state := 0
		for i := 0; i < len(term); i++ {
			n, ok := m.nodes[state].next[term[i]]
			if !ok {
				n = len(m.nodes)
				m.nodes = append(m.nodes, node{next: map[byte]int{}})
				m.nodes[state].next[term[i]] = n
			}
			state = n
		}
		m.nodes[state].output = append(m.nodes[state].output, idx)
	}
	queue := make([]int, 0, len(m.nodes))
	for _, n := range m.nodes[0].next {
		queue = append(queue, n)
	}
	for head := 0; head < len(queue); head++ {
		s := queue[head]
		for c, n := range m.nodes[s].next {
			queue = append(queue, n)
			f := m.nodes[s].fail
			for f != 0 {
				if _, ok := m.nodes[f].next[c]; ok {
					break
				}
				f = m.nodes[f].fail
			}
			if t, ok := m.nodes[f].next[c]; ok && t != n {
				m.nodes[n].fail = t
			}
			m.nodes[n].output = append(m.nodes[n].output, m.nodes[m.nodes[n].fail].output...)
		}
	}
	return m
}
func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' }
func boundary(s string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:start])
		if wordRune(r) {
			return false
		}
	}
	if end < len(s) {
		r, _ := utf8.DecodeRuneInString(s[end:])
		if wordRune(r) {
			return false
		}
	}
	return true
}
func (m *matcher) match(text string) []model.Violation {
	if len(m.patterns) == 0 || text == "" {
		return nil
	}
	text = NormalizeText(text)
	// Measured baseline: a normalized substring scan is simpler and faster for
	// <=128 patterns; the trie amortizes better at larger group filter counts.
	if len(m.patterns) <= 128 {
		return m.matchSmall(text)
	}
	var localSeen [128]bool
	var seen []bool
	state := 0
	var out []model.Violation
	for i := 0; i < len(text); i++ {
		c := text[i]
		for state != 0 {
			if _, ok := m.nodes[state].next[c]; ok {
				break
			}
			state = m.nodes[state].fail
		}
		if n, ok := m.nodes[state].next[c]; ok {
			state = n
		}
		for _, idx := range m.nodes[state].output {
			if seen != nil && seen[idx] {
				continue
			}
			p := m.patterns[idx]
			start := i + 1 - len(p.term)
			if p.filter.MatchMode == "WORD" && !boundary(text, start, i+1) {
				continue
			}
			if seen == nil {
				if len(m.patterns) <= len(localSeen) {
					seen = localSeen[:len(m.patterns)]
				} else {
					seen = make([]bool, len(m.patterns))
				}
			}
			seen[idx] = true
			out = append(out, model.Violation{Checker: "FILTER", Reason: "FILTER_MATCH", Action: p.filter.Action, FilterID: p.filter.ID})
		}
	}
	return out
}

func (m *matcher) matchSmall(text string) []model.Violation {
	var out []model.Violation
	for _, p := range m.patterns {
		start := 0
		for start <= len(text)-len(p.term) {
			idx := strings.Index(text[start:], p.term)
			if idx < 0 {
				break
			}
			idx += start
			end := idx + len(p.term)
			if p.filter.MatchMode != "WORD" || boundary(text, idx, end) {
				out = append(out, model.Violation{Checker: "FILTER", Reason: "FILTER_MATCH", Action: p.filter.Action, FilterID: p.filter.ID})
				break
			}
			start = idx + 1
		}
	}
	return out
}
