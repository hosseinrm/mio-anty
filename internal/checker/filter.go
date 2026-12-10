package checker

import (
	"cmp"
	"groupmanager/internal/model"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const smallMatcherThreshold = 128

// NormalizeText deliberately uses NFC, not compatibility or Arabic/Persian
// letter folding. Case folding is Unicode-aware. Policy compilation and message
// normalization share these exact semantics.
func NormalizeText(s string) string { return model.NormalizeText(s) }

type edge struct {
	b    byte
	next int32
}

type node struct {
	edges  []edge
	fail   int32
	output []int
}

func (n *node) lookup(b byte) (int, bool) {
	edges := n.edges
	if len(edges) <= 8 {
		for _, e := range edges {
			if e.b == b {
				return int(e.next), true
			}
			if e.b > b {
				return 0, false
			}
		}
		return 0, false
	}
	lo, hi := 0, len(edges)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if edges[mid].b < b {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(edges) && edges[lo].b == b {
		return int(edges[lo].next), true
	}
	return 0, false
}

func (n *node) insert(b byte, next int32) {
	n.edges = append(n.edges, edge{b: b, next: next})
	slices.SortFunc(n.edges, func(a, b edge) int { return cmp.Compare(a.b, b.b) })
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
	m := &matcher{}
	for _, f := range filters {
		if !f.Enabled || f.Action == "ALLOW" {
			continue
		}
		term := NormalizeText(f.Term)
		if term == "" {
			continue
		}
		f.Normalized = term
		m.patterns = append(m.patterns, pattern{filter: f, term: term})
	}
	// Measured baseline: a normalized substring scan is simpler and faster for
	// <=128 patterns; skip trie allocation when the small matcher is used.
	if len(m.patterns) <= smallMatcherThreshold {
		return m
	}
	m.buildTrie()
	return m
}

// compileGlobalMatcher compiles an immutable matcher from already-normalized,
// deduplicated global filter words. It uses the small substring scan for
// <=128 words and builds the Aho-Corasick trie for larger lists.
func compileGlobalMatcher(normWords []string) *matcher {
	m := &matcher{
		patterns: make([]pattern, 0, len(normWords)),
	}
	for _, w := range normWords {
		if w == "" {
			continue
		}
		m.patterns = append(m.patterns, pattern{
			filter: model.Filter{
				Term:       w,
				Normalized: w,
				MatchMode:  "SUBSTRING",
				Action:     "DELETE",
				Enabled:    true,
			},
			term: w,
		})
	}
	if len(m.patterns) <= smallMatcherThreshold {
		return m
	}
	m.buildTrie()
	return m
}

func (m *matcher) buildTrie() {
	m.nodes = make([]node, 1, len(m.patterns)*2)
	for idx, p := range m.patterns {
		state := 0
		for i := 0; i < len(p.term); i++ {
			b := p.term[i]
			next, ok := m.nodes[state].lookup(b)
			if !ok {
				next = len(m.nodes)
				m.nodes = append(m.nodes, node{})
				m.nodes[state].insert(b, int32(next))
			}
			state = next
		}
		m.nodes[state].output = append(m.nodes[state].output, idx)
	}
	queue := make([]int, 0, len(m.nodes))
	for _, e := range m.nodes[0].edges {
		queue = append(queue, int(e.next))
	}
	for head := 0; head < len(queue); head++ {
		s := queue[head]
		for _, e := range m.nodes[s].edges {
			n := int(e.next)
			queue = append(queue, n)
			f := int(m.nodes[s].fail)
			for f != 0 {
				if _, ok := m.nodes[f].lookup(e.b); ok {
					break
				}
				f = int(m.nodes[f].fail)
			}
			if t, ok := m.nodes[f].lookup(e.b); ok && t != n {
				m.nodes[n].fail = int32(t)
			}
			if failOut := m.nodes[m.nodes[n].fail].output; len(failOut) > 0 {
				m.nodes[n].output = append(m.nodes[n].output, failOut...)
			}
		}
	}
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
	return m.matchInto(text, nil)
}

func (m *matcher) matchInto(text string, dst []model.Violation) []model.Violation {
	if m == nil || len(m.patterns) == 0 || text == "" {
		return dst
	}
	return m.matchNormalizedInto(NormalizeText(text), dst)
}

func (m *matcher) matchNormalizedInto(text string, dst []model.Violation) []model.Violation {
	if m == nil || len(m.patterns) == 0 || text == "" {
		return dst
	}
	if len(m.patterns) <= smallMatcherThreshold || len(m.nodes) == 0 {
		return m.matchSmallInto(text, dst)
	}
	return m.matchTrieInto(text, dst)
}

func (m *matcher) matchFirstExcluding(normText string, allow map[string]struct{}) (string, bool) {
	if m == nil || len(m.patterns) == 0 || normText == "" {
		return "", false
	}
	if len(m.patterns) <= smallMatcherThreshold || len(m.nodes) == 0 {
		return m.matchSmallFirstExcluding(normText, allow)
	}
	return m.matchTrieFirstExcluding(normText, allow)
}

func (m *matcher) matchSmallFirstExcluding(normText string, allow map[string]struct{}) (string, bool) {
	if len(allow) == 0 {
		for _, p := range m.patterns {
			if strings.Contains(normText, p.term) {
				return p.term, true
			}
		}
		return "", false
	}
	for _, p := range m.patterns {
		if _, exempted := allow[p.term]; exempted {
			continue
		}
		if strings.Contains(normText, p.term) {
			return p.term, true
		}
	}
	return "", false
}

func (m *matcher) matchTrieFirstExcluding(normText string, allow map[string]struct{}) (string, bool) {
	hasAllow := len(allow) > 0
	state := 0
	for i := 0; i < len(normText); i++ {
		c := normText[i]
		for state != 0 {
			if _, ok := m.nodes[state].lookup(c); ok {
				break
			}
			state = int(m.nodes[state].fail)
		}
		if n, ok := m.nodes[state].lookup(c); ok {
			state = n
		}
		outputs := m.nodes[state].output
		if len(outputs) == 0 {
			continue
		}
		if !hasAllow {
			return m.patterns[outputs[0]].term, true
		}
		for _, idx := range outputs {
			term := m.patterns[idx].term
			if _, exempted := allow[term]; !exempted {
				return term, true
			}
		}
	}
	return "", false
}

func (m *matcher) matchTrieInto(text string, out []model.Violation) []model.Violation {
	var localSeen [256]bool
	var seen []bool
	state := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		for state != 0 {
			if _, ok := m.nodes[state].lookup(c); ok {
				break
			}
			state = int(m.nodes[state].fail)
		}
		if n, ok := m.nodes[state].lookup(c); ok {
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

func (m *matcher) matchSmallInto(text string, out []model.Violation) []model.Violation {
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
