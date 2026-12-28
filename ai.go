// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrInvalid    = errors.New("invalid model settings or request")
	ErrNoModel    = errors.New("no model configured")
	ErrForbidden  = errors.New("own models disabled")
	ErrStorage    = errors.New("model store failed")
	ErrKey        = errors.New("credential unavailable")
	ErrTransport  = errors.New("provider connection failed")
	ErrProvider   = errors.New("provider rejected request")
	ErrRefused    = errors.New("answer refused")
	ErrTruncated  = errors.New("answer truncated")
	ErrAnswer     = errors.New("invalid answer")
	ErrUnscripted = errors.New("no scripted response")
)

type Provider string

const (
	OpenAI Provider = "openai"
	Claude Provider = "claude"
)

type Source string

const (
	Operator Source = "operator"
	Own      Source = "own"
)

// Model identifies the destination without credentials.
type Model struct {
	Provider       Provider
	Endpoint, Name string
}

type Settings struct {
	Model  Model
	HasKey bool
}

type Choice struct {
	Model  Model
	Source Source
}

type Credentials struct {
	Model Model
	Key   Secret
}

// Config selects the installation default and optional execution override.
type Config struct {
	Operator           *Credentials
	AllowOwn           bool
	AllowLocalOperator bool
	Executor           Executor
}

type Service struct {
	operator        *Credentials
	allowOwn, local bool
	store           Store
	key             Secret
	executor        Executor
}

// New copies operator settings. Own models require a store and a 32 byte key.
func New(c Config, store Store, key Secret) (*Service, error) {
	s := &Service{allowOwn: c.AllowOwn, local: c.AllowLocalOperator, store: store, key: key, executor: c.Executor}
	if c.AllowOwn && (store == nil || len(key.value()) != 32) {
		return nil, ErrInvalid
	}
	if c.Operator != nil {
		op := *c.Operator
		if !validModel(op.Model, s.local) || !validKey(op.Key) {
			return nil, ErrInvalid
		}
		s.operator = &op
	}
	return s, nil
}

func validText(v string) bool {
	return v != "" && strings.TrimSpace(v) == v && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
}

func (s *Service) selectModel(ctx context.Context, id string) (Choice, Secret, error) {
	if err := ctx.Err(); err != nil {
		return Choice{}, Secret{}, err
	}
	r, err := s.read(ctx, id)
	if err != nil {
		return Choice{}, Secret{}, err
	}
	if r != nil {
		k, err := s.open(id, *r)
		if err != nil {
			return Choice{}, Secret{}, err
		}
		return Choice{r.model, Own}, k, nil
	}
	if s.operator != nil {
		return Choice{s.operator.Model, Operator}, s.operator.Key, nil
	}
	return Choice{}, Secret{}, ErrNoModel
}

// Resolve previews the current selection without contacting a provider.
func (s *Service) Resolve(ctx context.Context, id string) (Choice, error) {
	c, _, err := s.selectModel(ctx, id)
	return c, err
}
