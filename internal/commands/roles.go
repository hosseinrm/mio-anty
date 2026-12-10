package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"groupmanager/internal/checker"
	"groupmanager/internal/model"
	"groupmanager/internal/redisstate"
	"sort"
	"strings"
	"time"
)

var managementPermissions = []string{"MANAGE_GROUP", "MANAGE_LOCKS", "MANAGE_FILTERS", "MANAGE_WARNINGS", "MANAGE_BANS", "MANAGE_ENGAGEMENT", "EXECUTE_ADMIN_COMMANDS", "MANAGE_MUTES", "MANAGE_CLEANUP", "VIEW_STATS", "USE_ENTERTAINMENT"}

func (e *Engine) roleCommand(ctx context.Context, k commandContext) (Result, error) {
	if strings.HasSuffix(k.c.Name, "list") {
		p, err := e.read(ctx, k, "MANAGE_ROLES")
		if err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		role := map[string]string{"modlist": "MODERATOR", "viplist": "VIP", "exemptlist": "EXEMPT", "ownerlist": "OWNER"}[k.c.Name]
		lines := []string{role + " list:"}
		if role == "OWNER" {
			lines = append(lines, fmt.Sprint(p.OwnerID))
		} else {
			now := time.Now().UTC()
			ids := []int64{}
			for uid, m := range p.Members {
				if role == "EXEMPT" {
					if effectiveRole(m, now) == "EXEMPT" || hasActiveExemptions(m, now) {
						ids = append(ids, uid)
					}
				} else if effectiveRole(m, now) == role {
					ids = append(ids, uid)
				}
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			for _, uid := range ids {
				lines = append(lines, fmt.Sprint(uid))
			}
		}
		return e.reply(k, strings.Join(lines, "\n")), nil
	}
	target, args, err := e.target(ctx, k)
	if err != nil {
		return e.reply(k, err.Error()), nil
	}
	if k.c.Name == "upanel" {
		p, err := e.read(ctx, k, "MANAGE_PERMISSIONS")
		if err != nil {
			return e.deniedOrError(ctx, k, err)
		}
		if target.ID == p.OwnerID {
			return e.reply(k, "The verified Owner cannot be changed through UPanel."), nil
		}
		if e.Redis == nil {
			return e.reply(k, "UPanel sessions are temporarily unavailable."), nil
		}
		data, _ := json.Marshal(map[string]int64{"target": target.ID})
		s, err := e.Redis.StartSession(ctx, redisstate.Session{Scope: k.scope, UserID: k.actor, ContextChatID: k.m.Chat.ID, Kind: "UPANEL", Step: "EDIT", Data: data})
		if err != nil {
			return Result{}, err
		}
		return e.upanel(k, s, p, target.ID), nil
	}
	var expiry *time.Time
	if k.c.Name == "settempmod" || k.c.Name == "settempvip" {
		d, err := Duration(args)
		if err != nil {
			return e.reply(k, err.Error()), nil
		}
		at := time.Now().UTC().Add(d)
		expiry = &at
	} else if len(args) > 0 {
		return e.reply(k, "Unexpected command arguments."), nil
	}
	return e.change(ctx, k, "MANAGE_ROLES", func(p *model.Policy) error { return mutateRole(p, k.c.Name, target.ID, expiry) })
}
func effectiveRole(m model.Member, now time.Time) string {
	if m.Role == "" {
		return "REGULAR"
	}
	if m.ExpiresAt != nil && !now.Before(*m.ExpiresAt) {
		return "REGULAR"
	}
	return m.Role
}
func mutateRole(p *model.Policy, command string, user int64, expiry *time.Time) error {
	return mutateRoleAt(p, command, user, expiry, time.Now().UTC())
}
func mutateRoleAt(p *model.Policy, command string, user int64, expiry *time.Time, now time.Time) error {
	if user <= 0 || user == p.OwnerID {
		return input("The verified Owner cannot be reassigned or demoted.")
	}
	if p.Members == nil {
		p.Members = map[int64]model.Member{}
	}
	m := p.Members[user]
	eff := effectiveRole(m, now)
	switch command {
	case "promote", "settempmod":
		m.Role = "MODERATOR"
		m.ExpiresAt = expiry
		m.Exemptions = nil
		m.ExemptionExpires = nil
	case "demote":
		if m.Role == "MODERATOR" {
			m.Role = "REGULAR"
			m.ExpiresAt = nil
			m.Permissions = nil
			m.PermissionExpires = nil
		}
	case "setvip", "settempvip":
		if eff == "MODERATOR" {
			return input("Demote this Moderator before granting VIP.")
		}
		if m.Role == "MODERATOR" {
			m.Permissions = nil
			m.PermissionExpires = nil
		}
		m.Role = "VIP"
		m.ExpiresAt = expiry
		m.Exemptions = nil
		m.ExemptionExpires = nil
	case "remvip":
		if m.Role == "VIP" {
			m.Role = "REGULAR"
			m.ExpiresAt = nil
		}
	case "exempt":
		if eff == "MODERATOR" || eff == "VIP" {
			return input("Exempt applies to regular members; remove the existing role first.")
		}
		if m.Role == "MODERATOR" {
			m.Permissions = nil
			m.PermissionExpires = nil
		}
		m.Role = "EXEMPT"
		m.ExpiresAt = nil
		m.Exemptions = map[string]bool{"FORCE_ADD": true, "FORCE_JOIN": true, "MESSAGE_LIMIT": true}
		m.ExemptionExpires = nil
	case "remexempt":
		if m.Role == "EXEMPT" {
			m.Role = "REGULAR"
			m.ExpiresAt = nil
		}
		m.Exemptions = nil
		m.ExemptionExpires = nil
	default:
		return input("Unsupported role operation.")
	}
	p.Members[user] = m
	return nil
}

type button struct{ Text, Data string }

func keyboard(buttons []button) map[string]any {
	rows := [][]map[string]string{}
	for _, b := range buttons {
		rows = append(rows, []map[string]string{{"text": b.Text, "callback_data": b.Data}})
	}
	return map[string]any{"inline_keyboard": rows}
}
func (e *Engine) upanel(k commandContext, s redisstate.Session, p model.Policy, target int64) Result {
	now := time.Now().UTC()
	m := p.Members[target]
	role := effectiveRole(m, now)
	buttons := []button{}
	if role == "MODERATOR" {
		for index, permission := range managementPermissions {
			buttons = append(buttons, button{fmt.Sprintf("%s: %t", permission, activeOverlay(m.Permissions, m.PermissionExpires, permission, now)), callbackData(s, "p", fmt.Sprint(index))})
		}
	}
	for _, d := range checker.Definitions() {
		if d.Supported && !d.Workflow {
			buttons = append(buttons, button{fmt.Sprintf("Restrict %s: %t", d.Name, activeOverlay(m.Restrictions, m.RestrictionExpires, d.Code, now)), callbackData(s, "r", d.Code)})
		}
	}
	buttons = append(buttons, button{"Finish", callbackData(s, "finish")})
	return e.replyMarkup(k, fmt.Sprintf("UPanel for %d (%s). Changes require current Owner authority.", target, role), keyboard(buttons))
}

func hasExemptions(m model.Member) bool {
	for _, enabled := range m.Exemptions {
		if enabled {
			return true
		}
	}
	return false
}

func hasActiveExemptions(m model.Member, now time.Time) bool {
	for code := range m.Exemptions {
		if activeOverlay(m.Exemptions, m.ExemptionExpires, code, now) {
			return true
		}
	}
	return false
}

func activeOverlay(values map[string]bool, expiries map[string]time.Time, code string, now time.Time) bool {
	if !values[code] {
		return false
	}
	until, hasExpiry := expiries[code]
	return !hasExpiry || now.Before(until)
}
