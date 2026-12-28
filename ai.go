// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

// Service errors identify failures without exposing provider or store details.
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

// Provider identifies the wire protocol.
type Provider string

// Supported provider protocols.
const (
	OpenAI Provider = "openai"
	Claude Provider = "claude"
)

// Source identifies who supplied the selected model.
type Source string

// A model comes from the operator or the subject.
const (
	Operator Source = "operator"
	Own      Source = "own"
)

// Model identifies the destination without credentials.
type Model struct {
	Provider       Provider
	Endpoint, Name string
}

// Settings reports the subject model without exposing its key.
type Settings struct {
	Model  Model
	HasKey bool
}

// Choice describes the selected model and its source.
type Choice struct {
	Model  Model
	Source Source
}

// Credentials supplies a model and its access key.
type Credentials struct {
	Model Model
	Key   Secret
}

// Config selects the installation default and optional execution override.
type Config struct {
	// Operator may omit Key only for OpenAI-compatible endpoints.
	Operator *Credentials
	// OperatorReasoningEffort selects a provider level. Empty uses the model default.
	OperatorReasoningEffort string
	// AllowLocalOwn permits private and loopback HTTPS destinations with AllowOwn.
	AllowLocalOwn      bool
	AllowOwn           bool
	AllowLocalOperator bool
	Executor           Executor
}

// Service selects models and executes completion requests.
type Service struct {
	operator                  *Credentials
	allowOwn, local, localOwn bool
	effort                    string
	store                     Store
	key                       Secret
	executor                  Executor
	admission                 Admission
}

// New copies operator settings. Own models require a store and a 32 byte key.
func New(c Config, store Store, key Secret) (*Service, error) {
	s := &Service{allowOwn: c.AllowOwn, local: c.AllowLocalOperator, localOwn: c.AllowLocalOwn, effort: c.OperatorReasoningEffort, store: store, key: key, executor: c.Executor}
	if c.AllowOwn && (store == nil || len(key.value()) != 32) {
		return nil, ErrInvalid
	}
	if s.effort != "" {
		if c.Operator == nil {
			return nil, ErrInvalid
		}
		switch s.effort {
		case "low", "medium", "high", "xhigh", "max":
		case "none", "minimal":
			if c.Operator.Model.Provider != OpenAI {
				return nil, ErrInvalid
			}
		default:
			return nil, ErrInvalid
		}
	}
	if c.Operator != nil {
		op := *c.Operator
		if !validModel(op.Model, s.local) || (op.Model.Provider != OpenAI || op.Key.get != nil) && !validKey(op.Key) {
			return nil, ErrInvalid
		}
		s.operator = &op
	}
	return s, nil
}

func validText(v string) bool {
	return v != "" && strings.TrimSpace(v) == v && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
}

func (s *Service) selectModel(ctx context.Context, id, supplier string) (Choice, Secret, error) {
	if err := ctx.Err(); err != nil {
		return Choice{}, Secret{}, err
	}
	r, err := s.read(ctx, id)
	if err != nil {
		return Choice{}, Secret{}, err
	}
	if r != nil {
		k, err := s.open(id, *r, supplier)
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
	c, _, err := s.selectModel(ctx, id, "")
	return c, err
}
