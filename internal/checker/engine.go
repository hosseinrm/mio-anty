package checker

import (
	"cmp"
	"context"
	"groupmanager/internal/model"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"
)

type SnapshotProvider interface {
	Pin(botID, chatID int64) (*Snapshot, bool)
}

// Counter performs one atomic retry-deduplicated shared operation. It must not
// consult policies: every setting comes from the already pinned Snapshot.
type Counter interface {
	Increment(context.Context, model.Scope, int64, string, int64, time.Duration, int64) (int64, error)
}
type Engine struct {
	Provider     SnapshotProvider
	Counters     Counter
	GlobalFilter *GlobalFilterManager
	Now          func() time.Time
}

func validAction(s string) bool {
	switch s {
	case "ALLOW", "DELETE", "WARN", "BAN", "MUTE", "RESTRICT":
		return true
	}
	return false
}

var severity = map[string]int{"ALLOW": 0, "DELETE": 1, "WARN": 2, "RESTRICT": 3, "MUTE": 4, "BAN": 5}

func initialDecision(m model.Message) model.Decision {
	return model.Decision{Scope: m.Scope, UserID: m.UserID, MessageID: m.MessageID, UpdateID: m.UpdateID, Action: "NONE", Status: "INVALID_MESSAGE", Reason: "INVALID_MESSAGE"}
}
func validMessage(m model.Message) bool {
	return m.Scope.Valid() && m.ChatID < 0 && m.UserID > 0 && m.MessageID > 0 && m.UpdateID >= 0 && utf8.ValidString(m.Text) && utf8.ValidString(m.Caption)
}
func (e *Engine) Evaluate(ctx context.Context, m model.Message) (model.Decision, error) {
	if !validMessage(m) {
		return initialDecision(m), ErrInvalidMessage
	}
	if e == nil {
		d := initialDecision(m)
		d.Status = "POLICY_UNAVAILABLE"
		d.Reason = "ENGINE_UNCONFIGURED"
		return d, ErrPolicyUnavailable
	}
	var s *Snapshot
	if e.Provider != nil {
		s, _ = e.Provider.Pin(m.BotID, m.ChatID)
	}
	return e.EvaluatePinned(ctx, m, s)
}

func resolveViolationAction(normalEnabled bool, normalAction string, strictEnabled bool, strictAction string, strictDuration int) (string, int) {
	if !strictEnabled {
		return normalAction, 0
	}
	if !normalEnabled {
		return strictAction, strictDuration
	}
	if severity[strictAction] > severity[normalAction] {
		return strictAction, strictDuration
	}
	return normalAction, 0
}

// EvaluatePinned lets orchestration use exactly one immutable revision across
// permissions, engagement and checker evaluation. It never reloads the provider.
func (e *Engine) EvaluatePinned(ctx context.Context, m model.Message, s *Snapshot) (model.Decision, error) {
	d := initialDecision(m)
	if !validMessage(m) {
		return d, ErrInvalidMessage
	}
	if e == nil {
		d.Status = "POLICY_UNAVAILABLE"
		d.Reason = "ENGINE_UNCONFIGURED"
		return d, ErrPolicyUnavailable
	}
	if s == nil || s.Scope() != m.Scope {
		d.Status = "POLICY_UNAVAILABLE"
		d.Reason = "SNAPSHOT_MISSING"
		return d, ErrPolicyUnavailable
	}
	d.Revision = s.Revision()
	now := time.Now()
	if e.Now != nil {
		now = e.Now()
	}
	p := s.permissions(m.UserID, now)
	var c Characteristics
	classified := false
	var stackBuf [4]model.Violation
	violations := stackBuf[:0]
	// The immutable compiled plan contains only enabled content checkers.
	for _, check := range s.checks {
		l := check.lock
		enabled := l.Enabled && (l.ExpiresAt == nil || now.Before(*l.ExpiresAt))
		strict := check.strict
		if !enabled && !strict {
			continue
		}
		if p.BypassesMode(check.code, strict) {
			continue
		}
		violated := false
		if check.code == "CHAR" {
			n := utf8.RuneCountInString(m.Text) + utf8.RuneCountInString(m.Caption)
			violated = (s.policy.MinChars > 0 && n < s.policy.MinChars) || (s.policy.MaxChars > 0 && n > s.policy.MaxChars)
		} else {
			if !classified {
				c = Classify(m)
				classified = true
			}
			violated = c&check.mask != 0
		}
		if !violated {
			continue
		}
		if check.code == "BOTADDER" {
			if !m.TelegramAdminKnown {
				d.Status = "POLICY_UNAVAILABLE"
				d.Reason = "TELEGRAM_ADMIN_STATUS_UNKNOWN"
				return d, ErrPolicyUnavailable
			}
			if m.IsTelegramAdmin {
				continue
			}
		}
		action, duration := resolveViolationAction(enabled && !p.BypassesMode(check.code, false), l.Action, strict, s.policy.StrictAction, s.policy.StrictDurationSeconds)
		violations = append(violations, model.Violation{Checker: check.code, Reason: "LOCK_" + check.code, Action: action, DurationSeconds: duration})
	}
	strictFilter := s.policy.StrictEnabled && s.policy.Strict["FILTER"]
	hasCustomFilters := s.HasFilters()
	var globalMatcher *matcher
	if s.UseDefaultFilter && e.GlobalFilter != nil {
		if gm := e.GlobalFilter.matcher.Load(); gm != nil && len(gm.patterns) > 0 {
			globalMatcher = gm
		}
	}
	if (hasCustomFilters || globalMatcher != nil) && !p.BypassesMode("FILTER", strictFilter) {
		before := len(violations)
		var normText, normCaption string
		if m.Text != "" {
			normText = NormalizeText(m.Text)
		}
		if m.Caption != "" {
			normCaption = NormalizeText(m.Caption)
		}
		if hasCustomFilters {
			if normText != "" {
				violations = s.matcher.matchNormalizedInto(normText, violations)
			}
			if normCaption != "" {
				violations = s.matcher.matchNormalizedInto(normCaption, violations)
			}
		}
		if len(violations) == before && globalMatcher != nil {
			matched := false
			if normText != "" {
				_, matched = globalMatcher.matchFirstExcluding(normText, s.CustomAllow)
			}
			if !matched && normCaption != "" {
				_, matched = globalMatcher.matchFirstExcluding(normCaption, s.CustomAllow)
			}
			if matched {
				violations = append(violations, model.Violation{
					Checker: "FILTER",
					Reason:  "GLOBAL_FILTER_MATCH",
					Action:  "DELETE",
				})
			}
		}
		if strictFilter {
			normalApplies := !p.BypassesMode("FILTER", false)
			for i := before; i < len(violations); i++ {
				violations[i].Action, violations[i].DurationSeconds = resolveViolationAction(normalApplies, violations[i].Action, true, s.policy.StrictAction, s.policy.StrictDurationSeconds)
			}
		}
	}
	guards := [2]struct {
		kind, code string
		policy     model.CounterPolicy
	}{{"flood", "FLOOD", s.policy.Flood}, {"limit", "LIMIT", s.policy.Limit}}
	for _, guard := range guards {
		strictGuard := s.policy.StrictEnabled && s.policy.Strict[guard.code]
		if m.Edited || m.Service || !guard.policy.Enabled || p.BypassesMode(guard.code, strictGuard) {
			continue
		}
		if e.Counters == nil {
			d.Status = "DEPENDENCY_UNAVAILABLE"
			d.Reason = "COUNTER_" + guard.code + "_UNAVAILABLE"
			if len(violations) > 0 {
				d.Violations = append([]model.Violation(nil), violations...)
			}
			return d, ErrDependencyUnavailable
		}
		if ctx == nil {
			ctx = context.Background()
		}
		count, err := e.Counters.Increment(ctx, m.Scope, m.UserID, guard.kind, s.Revision(), time.Duration(guard.policy.WindowMS)*time.Millisecond, m.UpdateID)
		if err != nil {
			d.Status = "DEPENDENCY_UNAVAILABLE"
			d.Reason = "COUNTER_" + guard.code + "_UNAVAILABLE"
			if len(violations) > 0 {
				d.Violations = append([]model.Violation(nil), violations...)
			}
			return d, ErrDependencyUnavailable
		}
		if count > int64(guard.policy.Count) {
			action, duration := resolveViolationAction(!p.BypassesMode(guard.code, false), guard.policy.Action, strictGuard, s.policy.StrictAction, s.policy.StrictDurationSeconds)
			violations = append(violations, model.Violation{Checker: guard.code, Reason: guard.code + "_COUNT_EXCEEDED", Action: action, DurationSeconds: duration})
		}
	}
	return Decide(d, violations), nil
}

// Decide centralizes conservative deterministic precedence. This is explicitly
// an implementation default, not undocumented behavior attributed to DigiAnti.
func Decide(base model.Decision, violations []model.Violation) model.Decision {
	base.Status = "COMPLETE"
	base.Action = "ALLOW"
	base.Reason = "NO_VIOLATION"
	base.Delete = false
	base.DurationSeconds = 0
	if len(violations) == 0 {
		base.Violations = nil
		return base
	}
	if len(violations) == 1 {
		v := violations[0]
		out := []model.Violation{v}
		base.Violations = out
		if severity[v.Action] > 0 {
			base.Action = v.Action
			base.Reason = v.Reason
			base.DurationSeconds = v.DurationSeconds
			base.Delete = true
			return base
		}
		base.Reason = "INVALID_VIOLATION_1"
		base.Status = "POLICY_UNAVAILABLE"
		base.Action = "NONE"
		return base
	}
	out := append([]model.Violation(nil), violations...)

	slices.SortFunc(out, func(a, b model.Violation) int {
		if d := cmp.Compare(a.Checker, b.Checker); d != 0 {
			return d
		}
		if d := cmp.Compare(a.Reason, b.Reason); d != 0 {
			return d
		}
		if d := cmp.Compare(a.FilterID, b.FilterID); d != 0 {
			return d
		}
		if d := cmp.Compare(a.Action, b.Action); d != 0 {
			return d
		}
		return cmp.Compare(a.DurationSeconds, b.DurationSeconds)
	})

	// A term found in both text and caption creates one logical violation.
	n := 0
	for _, v := range out {
		if n > 0 && v == out[n-1] {
			continue
		}
		out[n] = v
		n++
	}
	out = out[:n]
	base.Violations = out
	base.Delete = true
	for _, v := range out {
		if severity[v.Action] > severity[base.Action] {
			base.Action = v.Action
			base.Reason = v.Reason
			base.DurationSeconds = v.DurationSeconds
		} else if v.Action == base.Action {
			// Permanent (zero) duration outranks a temporary action of the same kind.
			if v.DurationSeconds == 0 || base.DurationSeconds > 0 && v.DurationSeconds > base.DurationSeconds {
				base.DurationSeconds = v.DurationSeconds
			}
		}
	}
	if base.Action == "ALLOW" {
		base.Reason = "INVALID_VIOLATION_" + strconv.Itoa(len(out))
		base.Status = "POLICY_UNAVAILABLE"
		base.Action = "NONE"
		base.Delete = false
	}
	return base
}
