// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestReservationOutcome(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"lost reply", errors.New("private"), "hold"},
		{"uncertain deadline", fmt.Errorf("private: %w", context.DeadlineExceeded), "hold"},
		{"canceled rollback", errors.Join(pgx.ErrTxCommitRollback, context.Canceled), ""},
		{"rollback", pgx.ErrTxCommitRollback, ""},
		{"rejected commit", &pgconn.PgError{Severity: "ERROR"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := reservationOutcome("hold", tc.err)
			for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
				if errors.Is(tc.err, cause) != errors.Is(err, cause) || strings.Contains(err.Error(), "private") {
					t.Fatal(err)
				}
			}
			if id != tc.want || !errors.Is(err, ErrAccounting) {
				t.Fatal(id, err)
			}
		})
	}
}

func TestBudgetRace(t *testing.T) {
	t.Parallel()
	op := Credentials{Model{OpenAI, "https://operator.example/v1", "test"}, NewSecret("fixture")}
	_, body := payload(op.Model, sample(), "medium")
	data, err := json.Marshal(body)
	must(t, err)
	exact := int64(len(data) + sample().MaxTokens)
	for _, tc := range []struct {
		name, second string
		policy       Admission
		denial       error
	}{
		{"subject", "a", Admission{OperatorLimit: &exact}, ErrOperatorLimit},
		{"shared", "b", Admission{InstallationLimit: &exact}, ErrInstallationLimit},
		{"both", "a", Admission{InstallationLimit: &exact, OperatorLimit: &exact}, ErrInstallationLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			p := emptyDatabase(t)
			must(t, Migrate(ctx, p))
			script := &Script{Steps: []Step{{Result: Result{Answer: "ok", Finish: Finished}}}}
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, subject := range []string{"a", tc.second} {
				policy := tc.policy
				policy.Store = Postgres{runtimePool(t, p, 1)}
				s, err := NewWithAdmission(Config{Operator: &op, OperatorReasoningEffort: "medium", Executor: script}, nil, Secret{}, policy)
				must(t, err)
				go func() {
					<-start
					_, err := s.Complete(ctx, subject, sample())
					results <- err
				}()
			}
			close(start)
			a, b := <-results, <-results
			if a == nil {
				a, b = b, a
			}
			if !errors.Is(a, tc.denial) || b != nil || len(script.Calls) != 1 {
				t.Fatal(a, b, len(script.Calls))
			}
			var ok bool
			must(t, p.QueryRow(ctx, `SELECT (SELECT tokens FROM ai_operator_totals)=$1::bigint
AND (SELECT tokens FROM ai_subject_totals)=$1 AND (SELECT count(*) FROM ai_reservations)=1`, exact).Scan(&ok))
			if !ok {
				t.Fatal("denial changed totals")
			}
		})
	}
}

func TestOriginalDay(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	store := Postgres{runtimePool(t, p, 4)}
	before := time.Date(2026, 1, 2, 1, 59, 59, 0, time.FixedZone("east", 7200))
	after := before.Add(time.Second)
	limit := int64(10)
	limits := Limits{&limit, &limit}
	id, err := store.reserveAt(ctx, "a", Operator, 10, limits, before)
	must(t, err)
	second, err := store.reserveAt(ctx, "a", Operator, 10, limits, after)
	must(t, err)
	zero, seven, large := 0, 7, math.MaxInt
	for _, u := range []Usage{{}, {Input: &zero}, {&large, &seven}} {
		if !errors.Is(store.Settle(ctx, "a", id, u), ErrAccounting) {
			t.Fatal("accepted invalid usage")
		}
	}
	check := func(first, next int64) {
		t.Helper()
		var ok bool
		must(t, p.QueryRow(ctx, `SELECT
(SELECT array_agg(tokens ORDER BY day) FROM ai_operator_totals)=ARRAY[$1::bigint,$2::bigint]
AND (SELECT array_agg(tokens ORDER BY day) FROM ai_subject_totals)=ARRAY[$1,$2]
AND (SELECT min(day) FROM ai_operator_totals)='2026-01-01'`, first, next).Scan(&ok))
		if !ok {
			t.Fatal(first, next)
		}
	}
	check(10, 10)
	start := make(chan struct{})
	result := make(chan error, 4)
	for range 4 {
		go func() {
			<-start
			result <- store.Settle(ctx, "a", id, Usage{&seven, &seven})
		}()
	}
	close(start)
	for range 4 {
		must(t, <-result)
	}
	check(14, 10)
	if _, err = store.reserveAt(ctx, "b", Operator, 1, limits, before); !errors.Is(err, ErrInstallationLimit) {
		t.Fatal(err)
	}
	for _, u := range []Usage{{&zero, &seven}, {&seven, &zero}} {
		go func() { result <- store.Settle(ctx, "a", second, u) }()
	}
	a, b := <-result, <-result
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, ErrSettlementConflict) || b != nil {
		t.Fatal(a, b)
	}
	check(14, 7)
	third, err := store.reserveAt(ctx, "a", Operator, 3, limits, after)
	must(t, err)
	must(t, store.Settle(ctx, "a", third, Usage{&zero, &zero}))
	check(14, 7)
}

func TestBudgetScope(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	client := runtimePool(t, p, 1)
	store := Postgres{client}
	id, err := store.Reserve(ctx, "a", Operator, math.MaxInt64, Limits{})
	must(t, err)
	zero := 0
	for _, subject := range []string{"b", ""} {
		if !errors.Is(store.Settle(ctx, subject, id, Usage{&zero, &zero}), ErrAccounting) {
			t.Fatal("foreign hold")
		}
	}
	if !errors.Is(store.Settle(ctx, "a", "00000000-0000-0000-0000-000000000000", Usage{&zero, &zero}), ErrAccounting) {
		t.Fatal("unknown hold")
	}
	if _, err = store.Reserve(ctx, "b", Operator, 1, Limits{}); !errors.Is(err, ErrAccounting) {
		t.Fatal(err)
	}
	for _, scope := range []string{"", "b"} {
		tx, err := client.Begin(ctx)
		must(t, err)
		_, err = tx.Exec(ctx, "SELECT set_config('ai.subject_id',$1,true)", scope)
		must(t, err)
		for _, query := range []string{"SELECT id FROM ai_subject_totals", "SELECT id FROM ai_reservations", "UPDATE ai_reservations SET estimate=1", "UPDATE ai_subject_totals SET tokens=0"} {
			tag, err := tx.Exec(ctx, query)
			must(t, err)
			if tag.RowsAffected() != 0 {
				t.Fatal("foreign rows")
			}
		}
		_, err = tx.Exec(ctx, "INSERT INTO ai_reservations(subject_id,source,day,estimate) VALUES('a','own',current_date,2)")
		sqlError(t, err, "42501")
		must(t, tx.Rollback(ctx))
	}
	must(t, store.Settle(ctx, "a", id, Usage{&zero, &zero}))
	var scopeCleared bool
	must(t, client.QueryRow(ctx, "SELECT NULLIF(current_setting('ai.subject_id',true),'') IS NULL AND NOT EXISTS(SELECT FROM ai_reservations)").Scan(&scopeCleared))
	if !scopeCleared {
		t.Fatal("leaked scope")
	}
	_, err = client.Exec(ctx, "DELETE FROM ai_operator_totals")
	sqlError(t, err, "42501")
}

func TestOwnBudget(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	store := Postgres{runtimePool(t, p, 1)}
	op := Credentials{Model{OpenAI, "https://operator.example/v1", "test"}, NewSecret("fixture")}
	own := Credentials{Model{Claude, "https://own.example/v1", "own"}, NewSecret("fixture")}
	_, body := payload(own.Model, sample(), "")
	data, err := json.Marshal(body)
	must(t, err)
	limit := int64(len(data) + sample().MaxTokens)
	zero := int64(0)
	f := &Script{Steps: []Step{{Result: Result{Answer: "ok", Finish: Finished}}, {Result: Result{Answer: "ok", Finish: Finished}}}}
	s, err := NewWithAdmission(Config{Operator: &op, Executor: f, AllowOwn: true}, store, NewSecret(strings.Repeat("x", 32)), Admission{OperatorSubjects: []string{"a"}, OperatorLimit: &zero, OwnLimit: &limit, Store: store})
	must(t, err)
	limit = 0
	for _, sub := range []string{"a", "b"} {
		must(t, s.Save(ctx, sub, own))
		_, err = s.Complete(ctx, sub, sample())
		must(t, err)
		must(t, s.Remove(ctx, sub))
		_, err = s.Complete(ctx, sub, sample())
		if sub == "a" && !errors.Is(err, ErrOperatorLimit) || sub == "b" && !errors.Is(err, ErrOperatorDenied) {
			t.Fatal(err)
		}
		changed := own
		changed.Model.Name = "other"
		changed.Key = NewSecret("replacement")
		must(t, s.Save(ctx, sub, changed))
		if _, err = s.Complete(ctx, sub, sample()); !errors.Is(err, ErrOwnLimit) {
			t.Fatal(err)
		}
	}
	if len(f.Calls) != 2 || f.Calls[0].Source != Own || f.Calls[1].Source != Own {
		t.Fatal(f.Calls)
	}
}

func TestReservationDeadline(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	owner := emptyDatabase(t)
	must(t, Migrate(ctx, owner))
	pool := runtimePool(t, owner, 1)
	conn, err := pool.Acquire(ctx)
	must(t, err)
	defer conn.Release()
	f := &Script{Steps: []Step{{Result: Result{Answer: "ok", Finish: Finished}}}}
	op := Credentials{Model{OpenAI, "https://operator.example/v1", "test"}, NewSecret("fixture")}
	n := int64(10000)
	s, err := NewWithAdmission(Config{Operator: &op, Executor: f}, nil, Secret{}, Admission{Store: Postgres{Pool: pool}, OperatorLimit: &n})
	must(t, err)
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, id, err := s.CompleteWithReservation(short, "a", sample())
	if !errors.Is(err, ErrAccounting) || !errors.Is(err, context.DeadlineExceeded) || id != "" || len(f.Calls) != 0 {
		t.Fatal(id, err, len(f.Calls))
	}
	conn.Release()
	r, id, err := s.CompleteWithReservation(ctx, "a", sample())
	if err != nil || id == "" || r.Answer != "ok" || len(f.Calls) != 1 {
		t.Fatal(id, err, len(f.Calls))
	}
}
