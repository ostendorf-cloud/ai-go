// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
)

// Admission errors distinguish policy denials from accounting failures.
var (
	ErrOperatorDenied     = errors.New("subject cannot use operator model")
	ErrInstallationLimit  = errors.New("operator installation limit exceeded")
	ErrOperatorLimit      = errors.New("operator subject limit exceeded")
	ErrOwnLimit           = errors.New("own subject limit exceeded")
	ErrAccounting         = errors.New("token accounting failed")
	ErrSettlementConflict = errors.New("reservation already settled with different usage")
)

// Admission restricts operator access and sets daily UTC token limits.
// A nil list allows everyone. A nil limit disables that check.
type Admission struct {
	OperatorSubjects                           []string
	InstallationLimit, OperatorLimit, OwnLimit *int64
	Store                                      BudgetStore
}

// Limits applies to one selected source. Installation applies only to operator calls.
type Limits struct {
	Installation, Subject *int64
}

// BudgetStore atomically reserves tokens before dispatch and replaces the hold
// with actual usage on the original day. Identical settlements are idempotent.
// Reserve returns an empty ID on denial or rollback. If commit is uncertain,
// it returns the known ID with an error so the caller can reconcile the hold.
type BudgetStore interface {
	Reserve(ctx context.Context, subject string, source Source, estimate int64, limits Limits) (string, error)
	Settle(ctx context.Context, subject, reservation string, usage Usage) error
}

func copyLimit(n *int64) *int64 {
	if n == nil {
		return nil
	}
	v := *n
	return &v
}

// NewWithAdmission copies the policy and requires a store for any enabled limit.
func NewWithAdmission(c Config, store Store, key Secret, a Admission) (*Service, error) {
	s, err := New(c, store, key)
	if err != nil {
		return nil, err
	}
	for _, id := range a.OperatorSubjects {
		if !validText(id) {
			return nil, ErrInvalid
		}
	}
	for _, n := range []*int64{a.InstallationLimit, a.OperatorLimit, a.OwnLimit} {
		if n != nil && (*n < 0 || a.Store == nil) {
			return nil, ErrInvalid
		}
	}
	a.OperatorSubjects = slices.Clone(a.OperatorSubjects)
	a.InstallationLimit = copyLimit(a.InstallationLimit)
	a.OperatorLimit = copyLimit(a.OperatorLimit)
	a.OwnLimit = copyLimit(a.OwnLimit)
	s.admission = a
	return s, nil
}

func (a Admission) reserve(ctx context.Context, id string, c Choice, r Request, effort string) (string, error) {
	limits := Limits{Subject: copyLimit(a.OwnLimit)}
	if c.Source == Operator {
		if a.OperatorSubjects != nil && !slices.Contains(a.OperatorSubjects, id) {
			return "", ErrOperatorDenied
		}
		limits = Limits{copyLimit(a.InstallationLimit), copyLimit(a.OperatorLimit)}
	}
	if limits.Installation == nil && limits.Subject == nil {
		return "", nil
	}
	_, body := payload(c.Model, r, effort)
	data, err := json.Marshal(body)
	if err != nil || int64(len(data)) > math.MaxInt64-int64(r.MaxTokens) {
		return "", ErrAccounting
	}
	receipt, err := a.Store.Reserve(ctx, id, c.Source, int64(len(data))+int64(r.MaxTokens), limits)
	if err != nil || receipt == "" {
		return receipt, budgetError(err)
	}
	return receipt, nil
}

func budgetError(err error) error {
	for _, target := range []error{ErrInstallationLimit, ErrOperatorLimit, ErrOwnLimit, ErrSettlementConflict} {
		if errors.Is(err, target) {
			return target
		}
	}
	return accountingError(err)
}

func (u Usage) complete() bool {
	return u.Input != nil && u.Output != nil && *u.Input >= 0 && *u.Output >= 0
}

// Preserve context sentinels without exposing store details.
func accountingError(err error) error {
	result := ErrAccounting
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, cause) {
			result = errors.Join(result, cause)
		}
	}
	return result
}
