// Package model contains transport-independent contracts shared by the modules.
package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

type Scope struct {
	BotID  int64 `json:"bot_id"`
	ChatID int64 `json:"chat_id"`
}

func (s Scope) Valid() bool { return s.BotID > 0 && s.ChatID != 0 }

type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	IsBot     bool   `json:"is_bot,omitempty"`
}

type Member struct {
	Role        string          `json:"role"`
	ExpiresAt   *time.Time      `json:"expires_at,omitempty"`
	Permissions map[string]bool `json:"permissions,omitempty"`
	Exemptions  map[string]bool `json:"exemptions,omitempty"`
	// Restrictions force a checker to apply even where the role normally bypasses it.
	Restrictions       map[string]bool      `json:"restrictions,omitempty"`
	PermissionExpires  map[string]time.Time `json:"permission_expires,omitempty"`
	ExemptionExpires   map[string]time.Time `json:"exemption_expires,omitempty"`
	RestrictionExpires map[string]time.Time `json:"restriction_expires,omitempty"`
}

type Lock struct {
	Enabled    bool            `json:"enabled"`
	Mode       string          `json:"mode,omitempty"`
	Action     string          `json:"action"`
	Parameters json.RawMessage `json:"parameters,omitempty"`
	ExpiresAt  *time.Time      `json:"expires_at,omitempty"`
}

type Filter struct {
	ID         string `json:"id,omitempty"`
	Term       string `json:"term"`
	Normalized string `json:"normalized,omitempty"`
	MatchMode  string `json:"match_mode"`
	Action     string `json:"action"`
	Enabled    bool   `json:"enabled"`
}

type CounterPolicy struct {
	Enabled  bool   `json:"enabled"`
	Count    int    `json:"count"`
	WindowMS int64  `json:"window_ms"`
	Action   string `json:"action"`
}

type Policy struct {
	Scope
	SchemaVersion         int                        `json:"schema_version"`
	Revision              int64                      `json:"revision"`
	ContentHash           string                     `json:"content_hash"`
	Lifecycle             string                     `json:"lifecycle"`
	Capabilities          map[string]bool            `json:"capabilities,omitempty"`
	OwnerID               int64                      `json:"owner_id"`
	Members               map[int64]Member           `json:"members"`
	Locks                 map[string]Lock            `json:"locks"`
	Strict                map[string]bool            `json:"strict"`
	Filters               []Filter                   `json:"filters"`
	UseDefaultFilter      *bool                      `json:"use_default_filter,omitempty"`
	CustomDeny            []string                   `json:"custom_deny,omitempty"`
	CustomAllow           []string                   `json:"custom_allow,omitempty"`
	Flood                 CounterPolicy              `json:"flood"`
	Limit                 CounterPolicy              `json:"limit"`
	MinChars              int                        `json:"min_chars"`
	MaxChars              int                        `json:"max_chars"`
	StrictEnabled         bool                       `json:"strict_enabled"`
	StrictAction          string                     `json:"strict_action"`
	StrictDurationSeconds int                        `json:"strict_duration_seconds"`
	Settings              map[string]json.RawMessage `json:"settings"`
}

// DefaultFilterEnabled reports whether the global default filter list is active
// for this policy. Nil defaults to true so newly created and legacy policies
// inherit the global filter without changing their existing content hash.
func (p Policy) DefaultFilterEnabled() bool {
	return p.UseDefaultFilter == nil || *p.UseDefaultFilter
}

// Hash uses encoding/json's stable string/integer-key map ordering. The hash is
// excluded from its own digest, but scope, revision and schema remain covered.
func (p Policy) Hash() (string, error) {
	p.ContentHash = ""
	b, err := json.Marshal(p)
	if err != nil {
		return "", errors.New("policy serialization failed")
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
func (p *Policy) Seal() error {
	h, err := p.Hash()
	if err == nil {
		p.ContentHash = h
	}
	return err
}

// Entity offsets/lengths are Telegram UTF-16 code-unit offsets, never byte indices.
type Entity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url,omitempty"`
	User   *User  `json:"user,omitempty"`
}

type Message struct {
	Scope
	UpdateID           int64
	MessageID          int64
	UserID             int64
	User               *User
	Date               time.Time
	Text               string
	Caption            string
	Entities           []Entity
	CaptionEntities    []Entity
	Edited             bool
	Photo              bool
	Video              bool
	VideoNote          bool
	Audio              bool
	Voice              bool
	Document           bool
	Animation          bool
	Sticker            bool
	AnimatedSticker    bool
	Contact            bool
	Location           bool
	Forward            bool
	Inline             bool
	Game               bool
	Service            bool
	Dice               bool
	NewMembers         []User
	PinnedMessageID    int64
	IsAutomaticForward bool
	SenderChatID       int64
	IsTelegramAdmin    bool
	TelegramAdminKnown bool
}

type Violation struct {
	Checker         string `json:"checker"`
	Reason          string `json:"reason"`
	Action          string `json:"action"`
	FilterID        string `json:"filter_id,omitempty"`
	DurationSeconds int    `json:"duration_seconds,omitempty"`
}

type Decision struct {
	Scope
	UserID          int64       `json:"user_id"`
	MessageID       int64       `json:"message_id"`
	UpdateID        int64       `json:"update_id"`
	Revision        int64       `json:"revision"`
	Status          string      `json:"status"`
	Action          string      `json:"action"`
	Delete          bool        `json:"delete"`
	DurationSeconds int         `json:"duration_seconds,omitempty"`
	Violations      []Violation `json:"violations,omitempty"`
	Reason          string      `json:"reason"`
}

// PolicyHead is control-plane revision metadata, never a second policy payload.
type PolicyHead struct {
	Scope
	Revision int64
}
