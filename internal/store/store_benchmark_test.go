package store

import (
	"context"
	"encoding/json"
	"fmt"
	"groupmanager/internal/model"
	"testing"
	"time"
)

// These measure a real local PostgreSQL control plane, not a production SLO.
func BenchmarkPostgresRepositories(b *testing.B) {
	s, sc := testStore(b)
	ctx := context.Background()
	owner := sc.BotID + 1
	if err := s.InTx(ctx, func(tx *Tx) error { return tx.ObserveMember(ctx, sc, model.User{ID: owner}, "CREATOR", "CREATOR", 1) }); err != nil {
		b.Fatal(err)
	}
	if _, err := s.ChangePolicy(ctx, sc, owner, "benchmark", func(p *model.Policy) error {
		p.Members[owner+1] = model.Member{Role: "MODERATOR", Permissions: map[string]bool{"MANAGE_LOCKS": true}}
		for i := 0; i < 100; i++ {
			term := fmt.Sprintf("fixture-%d", i)
			p.Filters = append(p.Filters, model.Filter{Term: term, Normalized: term, MatchMode: "SUBSTRING", Action: "DELETE", Enabled: true})
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.Run("MembershipLookup", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := s.JoinedAt(ctx, sc, owner); err != nil {
				b.Fatal(err)
			}
		}
	})
	for _, query := range []struct{ name, sql string }{
		{"RoleProjection", `SELECT user_id,role_code,expires_at FROM identity.group_role_assignments WHERE bot_id=$1 AND chat_id=$2 AND revoked_at IS NULL`},
		{"PermissionProjection", `SELECT user_id,permission_code,effect FROM identity.user_permission_overrides WHERE bot_id=$1 AND chat_id=$2`},
		{"FilterLoad", `SELECT original_term,normalized_term,match_mode,action FROM moderation.filter_terms WHERE bot_id=$1 AND chat_id=$2 AND enabled`},
	} {
		b.Run(query.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				rows, err := s.Pool.Query(ctx, query.sql, sc.BotID, sc.ChatID)
				if err != nil {
					b.Fatal(err)
				}
				for rows.Next() {
					if _, err = rows.Values(); err != nil {
						b.Fatal(err)
					}
				}
				rows.Close()
				if err = rows.Err(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("PolicyBuild", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := s.LoadPolicy(ctx, sc); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("InboxClaim", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			if _, err := s.Accept(ctx, sc.BotID, time.Now().UnixNano(), sc.ChatID, []byte(`{"update_id":1}`)); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			item, err := s.ClaimInbox(ctx, "benchmark", time.Minute)
			if err != nil || item == nil {
				b.Fatal(err)
			}
			b.StopTimer()
			if err = s.ProcessInbox(ctx, *item, func(*Tx) error { return nil }); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
	})
	b.Run("ActionClaim", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			key := fmt.Sprintf("bench-action:%d:%d:%d", sc.BotID, b.N, i)
			if err := s.EnqueueAction(ctx, Action{Scope: sc, Method: "sendMessage", Payload: json.RawMessage(`{"text":"fixture"}`), IdempotencyKey: key}); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			actions, err := s.ClaimActions(ctx, "benchmark", time.Minute, 1)
			if err != nil || len(actions) != 1 {
				b.Fatal(err)
			}
			b.StopTimer()
			n, err := s.StartAttempt(ctx, actions[0])
			if err != nil {
				b.Fatal(err)
			}
			if err = s.FinishAction(ctx, actions[0], n, ActionOutcome{Status: "SUCCEEDED"}); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
	})
	b.Run("DueJobClaim", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			key := fmt.Sprintf("bench-job:%d:%d:%d", sc.BotID, b.N, i)
			if err := s.PutJob(ctx, Job{Scope: sc, Type: "DELETE_MESSAGE", Payload: json.RawMessage(`{}`), RunAt: time.Now().Add(-time.Minute), IdempotencyKey: key}); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			jobs, err := s.ClaimJobs(ctx, "benchmark", time.Minute, 1)
			if err != nil || len(jobs) != 1 {
				b.Fatal(err)
			}
			b.StopTimer()
			if err = s.ProcessJob(ctx, jobs[0], func(*Tx) error { return nil }); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
	})
	b.Run("AnalyticsAggregate", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			err := s.InTx(ctx, func(tx *Tx) error {
				return tx.Aggregate(ctx, model.Message{Scope: sc, UserID: owner, UpdateID: time.Now().UnixNano(), Date: time.Now()}, model.Decision{})
			})
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}
