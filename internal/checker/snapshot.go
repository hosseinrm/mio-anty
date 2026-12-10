package checker

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"groupmanager/internal/model"
)

var ErrPolicyUnavailable = errors.New("checker policy unavailable")
var ErrDependencyUnavailable = errors.New("checker stateful dependency unavailable")
var ErrInvalidMessage = errors.New("checker message identity invalid")

// Snapshot is immutable after Compile; callers must treat exported fields
// (including CustomAllow) as read-only. Compile owns all maps, timestamps and
// slices so callers may continue editing their control-plane policy safely.
type compiledCheck struct {
	code   string
	mask   Characteristics
	lock   model.Lock
	strict bool
}

type Snapshot struct {
	policy           model.Policy
	matcher          *matcher
	checks           []compiledCheck
	UseDefaultFilter bool
	CustomAllow      map[string]struct{}
}

func clone(p model.Policy) (model.Policy, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return model.Policy{}, errors.New("invalid policy serialization")
	}
	var cp model.Policy
	if err = json.Unmarshal(b, &cp); err != nil {
		return model.Policy{}, errors.New("invalid policy serialization")
	}
	return cp, nil
}
func Compile(p model.Policy) (*Snapshot, error) {
	if !p.Scope.Valid() || p.ChatID >= 0 || p.Revision < 1 || p.SchemaVersion != 1 || p.OwnerID <= 0 || p.Lifecycle != "ACTIVE" {
		return nil, errors.New("invalid policy identity or lifecycle")
	}
	hash, err := p.Hash()
	if err != nil {
		return nil, err
	}
	if p.ContentHash == "" || hash != p.ContentHash {
		return nil, errors.New("policy content hash mismatch")
	}
	if p.MinChars < 0 || p.MaxChars < 0 || (p.MaxChars > 0 && p.MinChars > p.MaxChars) || p.MaxChars > 1_000_000 {
		return nil, errors.New("invalid character bounds")
	}
	if p.StrictEnabled && (!validAction(p.StrictAction) || p.StrictAction == "ALLOW") {
		return nil, errors.New("invalid strict action")
	}
	if p.StrictDurationSeconds < 0 {
		return nil, errors.New("invalid strict duration")
	}
	for _, c := range []model.CounterPolicy{p.Flood, p.Limit} {
		if c.Enabled && (c.Count < 1 || c.Count > 1_000_000 || c.WindowMS < 1 || c.WindowMS > 604800000 || !validAction(c.Action) || c.Action == "ALLOW") {
			return nil, errors.New("invalid counter policy")
		}
	}
	for id, m := range p.Members {
		if id <= 0 {
			return nil, errors.New("invalid policy member")
		}
		switch m.Role {
		case "REGULAR", "MODERATOR", "VIP", "EXEMPT", "":
		default:
			return nil, errors.New("unsupported member role")
		}
		for k := range m.Permissions {
			if !model.KnownPermission(k) {
				return nil, errors.New("unknown command permission")
			}
		}
		for k := range m.Restrictions {
			if _, ok := byCode[k]; !ok && k != "*" {
				return nil, fmt.Errorf("unknown checker restriction %s", k)
			}
		}
		for k := range m.Exemptions {
			if k != "FORCE_ADD" && k != "FORCE_JOIN" && k != "MESSAGE_LIMIT" {
				return nil, errors.New("unknown exemption")
			}
		}
	}
	for k, l := range p.Locks {
		d, ok := byCode[k]
		if !ok {
			return nil, fmt.Errorf("unknown checker %s", k)
		}
		if l.Enabled && !d.Supported {
			return nil, fmt.Errorf("unsupported checker %s: %s", k, d.Reason)
		}
		if !validAction(l.Action) || (l.Enabled && l.Action == "ALLOW") {
			return nil, errors.New("invalid lock action")
		}
	}
	for k, enabled := range p.Strict {
		if enabled {
			d, ok := byCode[k]
			if !ok || !d.Supported || d.Workflow {
				return nil, errors.New("invalid strict type")
			}
		}
	}
	if len(p.Filters) > 10_000 || len(p.Members) > 1_000_000 {
		return nil, errors.New("policy cardinality limit exceeded")
	}
	size := 0
	for _, f := range p.Filters {
		if !f.Enabled {
			continue
		}
		if !utf8.ValidString(f.Term) || strings.TrimSpace(f.Term) == "" || utf8.RuneCountInString(f.Term) > 256 {
			return nil, errors.New("invalid filter term")
		}
		switch f.Action {
		case "DELETE", "WARN", "BAN", "MUTE":
			if f.MatchMode != "SUBSTRING" && f.MatchMode != "WORD" {
				return nil, errors.New("invalid filter match mode")
			}
		case "ALLOW":
			if f.MatchMode != "" && f.MatchMode != "SUBSTRING" && f.MatchMode != "WORD" {
				return nil, errors.New("invalid filter match mode")
			}
		default:
			return nil, errors.New("invalid filter action")
		}
		size += len(f.Term)
		if size > 1<<20 {
			return nil, errors.New("filter size limit exceeded")
		}
	}
	cp, err := clone(p)
	if err != nil {
		return nil, err
	}
	var customAllow map[string]struct{}
	for _, f := range cp.Filters {
		if !f.Enabled || f.Action != "ALLOW" {
			continue
		}
		norm := NormalizeText(strings.TrimSpace(f.Term))
		if norm == "" {
			continue
		}
		if customAllow == nil {
			customAllow = make(map[string]struct{})
		}
		customAllow[norm] = struct{}{}
	}
	out := &Snapshot{
		policy:           cp,
		matcher:          compileMatcher(cp.Filters),
		UseDefaultFilter: cp.DefaultFilterEnabled(),
		CustomAllow:      customAllow,
	}
	for _, def := range definitions {
		if def.Workflow || def.Code == "FILTER" || def.Code == "FLOOD" || def.Code == "LIMIT" {
			continue
		}
		l := cp.Locks[def.Code]
		strict := cp.StrictEnabled && cp.Strict[def.Code]
		if l.Enabled || strict {
			out.checks = append(out.checks, compiledCheck{code: def.Code, mask: characteristicsByCode[def.Code], lock: l, strict: strict})
		}
	}
	return out, nil
}
func (s *Snapshot) Scope() model.Scope {
	if s == nil {
		return model.Scope{}
	}
	return s.policy.Scope
}
func (s *Snapshot) Revision() int64 {
	if s == nil {
		return 0
	}
	return s.policy.Revision
}
func (s *Snapshot) Policy() model.Policy {
	if s == nil {
		return model.Policy{}
	}
	p, _ := clone(s.policy)
	return p
}
func (s *Snapshot) HasFilters() bool {
	return s != nil && s.matcher != nil && len(s.matcher.patterns) > 0
}

// Registry uses one atomic pointer per group; neither reader locks nor policy
// compilation can delay unrelated evaluations. Revision CAS prevents downgrade.
type Registry struct{ groups sync.Map }

func NewRegistry() *Registry { return &Registry{} }
func (r *Registry) Activate(s *Snapshot) bool {
	if r == nil || s == nil {
		return false
	}
	v, _ := r.groups.LoadOrStore(s.Scope(), &atomic.Pointer[Snapshot]{})
	ptr := v.(*atomic.Pointer[Snapshot])
	for {
		old := ptr.Load()
		if old != nil && old.Revision() >= s.Revision() {
			return false
		}
		if ptr.CompareAndSwap(old, s) {
			return true
		}
	}
}
func (r *Registry) Pin(botID, chatID int64) (*Snapshot, bool) {
	if r == nil {
		return nil, false
	}
	v, ok := r.groups.Load(model.Scope{BotID: botID, ChatID: chatID})
	if !ok {
		return nil, false
	}
	s := v.(*atomic.Pointer[Snapshot]).Load()
	return s, s != nil
}

// Evict clears the active snapshot pointer for a deactivated group without
// affecting any immutable Snapshot already pinned by in-flight evaluations.
func (r *Registry) Evict(sc model.Scope) bool {
	if r == nil {
		return false
	}
	v, ok := r.groups.Load(sc)
	if !ok {
		return false
	}
	return v.(*atomic.Pointer[Snapshot]).Swap(nil) != nil
}
func (r *Registry) Scopes() []model.Scope {
	if r == nil {
		return nil
	}
	var out []model.Scope
	r.groups.Range(func(k, v any) bool {
		if v.(*atomic.Pointer[Snapshot]).Load() != nil {
			out = append(out, k.(model.Scope))
		}
		return true
	})
	return out
}
func (r *Registry) Len() int {
	if r == nil {
		return 0
	}
	n := 0
	r.groups.Range(func(_, v any) bool {
		if v.(*atomic.Pointer[Snapshot]).Load() != nil {
			n++
		}
		return true
	})
	return n
}

type Permissions struct {
	Role   string
	Member model.Member
	Owner  bool
	Now    time.Time
}

func (s *Snapshot) permissions(userID int64, now time.Time) Permissions {
	if userID == s.policy.OwnerID {
		return Permissions{Role: "OWNER", Owner: true, Member: s.policy.Members[userID], Now: now}
	}
	m, ok := s.policy.Members[userID]
	if !ok {
		return Permissions{Role: "REGULAR", Now: now}
	}
	role := m.Role
	if role == "" || (m.ExpiresAt != nil && !now.Before(*m.ExpiresAt)) {
		role = "REGULAR"
	}
	return Permissions{Role: role, Member: m, Now: now}
}
func (p Permissions) Bypasses(code string) bool {
	return p.BypassesMode(code, false)
}
func (p Permissions) BypassesMode(code string, strict bool) bool {
	if (p.Member.Restrictions[code] && unexpired(p.Member.RestrictionExpires, code, p.Now)) || (p.Member.Restrictions["*"] && unexpired(p.Member.RestrictionExpires, "*", p.Now)) {
		return false
	}
	if p.Role == "VIP" {
		return !strict
	}
	if code == "LIMIT" {
		return p.Role == "EXEMPT" || (p.Member.Exemptions["MESSAGE_LIMIT"] && unexpired(p.Member.ExemptionExpires, "MESSAGE_LIMIT", p.Now))
	}
	return false
}
func (s *Snapshot) Role(scope model.Scope, userID int64, now time.Time) string {
	if s == nil || scope != s.policy.Scope || userID <= 0 {
		return ""
	}
	return s.permissions(userID, now).Role
}

// Authorize has no implicit regular/VIP/Exempt management grants. The caller
// supplies the canonical command permission; role management stays Owner-only.
func (s *Snapshot) Authorize(scope model.Scope, userID int64, permission string, now time.Time) bool {
	if s == nil || scope != s.policy.Scope || userID <= 0 || !model.KnownPermission(permission) {
		return false
	}
	p := s.permissions(userID, now)
	if p.Owner {
		return true
	}
	if p.Role != "MODERATOR" {
		return false
	}
	switch permission {
	case "MANAGE_ROLES", "MANAGE_PERMISSIONS", "MANAGE_OWNER", "PROMOTE", "DEMOTE":
		return false
	}
	return p.Member.Permissions[permission] && unexpired(p.Member.PermissionExpires, permission, now)
}

// Option returns a single owned copy, avoiding full policy copies on engagement
// paths while preventing a caller from mutating the immutable snapshot.
func (s *Snapshot) Option(key string) json.RawMessage {
	if s == nil {
		return nil
	}
	return append(json.RawMessage(nil), s.policy.Settings[key]...)
}
func (s *Snapshot) Capability(code string) bool { return s != nil && s.policy.Capabilities[code] }
func (s *Snapshot) Lock(code string, now time.Time) (model.Lock, bool) {
	if s == nil {
		return model.Lock{}, false
	}
	l, ok := s.policy.Locks[code]
	if !ok || !l.Enabled || (l.ExpiresAt != nil && !now.Before(*l.ExpiresAt)) {
		return model.Lock{}, false
	}
	l.Parameters = append(json.RawMessage(nil), l.Parameters...)
	if l.ExpiresAt != nil {
		t := *l.ExpiresAt
		l.ExpiresAt = &t
	}
	return l, true
}

func unexpired(expiries map[string]time.Time, key string, now time.Time) bool {
	expires := expiries[key]
	return expires.IsZero() || now.Before(expires)
}
