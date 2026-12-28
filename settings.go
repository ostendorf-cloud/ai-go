// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

func validModel(m Model, local bool) bool {
	u, err := url.Parse(m.Endpoint)
	return err == nil && validText(m.Name) && validText(m.Endpoint) && (m.Provider == Claude || m.Provider == OpenAI) &&
		(u.Scheme == "https" || local && u.Scheme == "http") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(m.Endpoint, "?#") && !strings.Contains(u.Host, "%") && !strings.HasSuffix(u.Host, ":")
}

func (s *Service) read(ctx context.Context, id string) (*Record, error) {
	if !validText(id) {
		return nil, ErrInvalid
	}
	if !s.allowOwn {
		return nil, nil
	}
	r, err := s.store.Read(ctx, id)
	if err != nil {
		return nil, safeStore(ctx, err)
	}
	if r != nil && !validModel(r.model, false) {
		return nil, ErrStorage
	}
	return r, nil
}

// Settings returns a zero value for missing or prohibited records.
func (s *Service) Settings(ctx context.Context, id string) (Settings, error) {
	r, err := s.read(ctx, id)
	if r == nil {
		return Settings{}, err
	}
	return Settings{r.model, r.sealed.get != nil}, nil
}

func safeStore(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, target := range []error{ErrInvalid, ErrKey} {
		if errors.Is(err, target) {
			return target
		}
	}
	return ErrStorage
}

// Save accepts an omitted key only for an unchanged destination.
func (s *Service) Save(ctx context.Context, id string, c Credentials) error {
	if !validText(id) || !validModel(c.Model, false) {
		return ErrInvalid
	}
	if !s.allowOwn {
		return ErrForbidden
	}
	return safeStore(ctx, s.store.Edit(ctx, id, func(old *Record) (*Record, error) {
		m := c.Model
		if c.Key.get == nil {
			if old == nil || old.model.Provider != m.Provider || old.model.Endpoint != m.Endpoint {
				return nil, ErrInvalid
			}
			if _, err := s.open(id, *old); err != nil {
				return nil, err
			}
			return &Record{m, old.sealed}, nil
		}
		if !validKey(c.Key) {
			return nil, ErrInvalid
		}
		a, err := s.aead()
		if err != nil {
			return nil, ErrKey
		}
		return &Record{m, NewSecret(string(a.Seal(nil, nil, []byte(c.Key.value()), binding(id, m))))}, nil //nolint:gosec // G407: NewGCMWithRandomNonce generates the nonce and requires a nil nonce argument.
	}))
}

// Remove deletes own settings even when selection is disabled.
func (s *Service) Remove(ctx context.Context, id string) error {
	if !validText(id) {
		return ErrInvalid
	}
	if s.store == nil {
		return ErrStorage
	}
	return safeStore(ctx, s.store.Edit(ctx, id, func(*Record) (*Record, error) { return nil, nil }))
}
