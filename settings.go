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
	settings, _, err := s.SettingsWithSupplier(ctx, id)
	return settings, err
}

// SettingsWithSupplier reads settings and the saved key supplier together.
// The supplier is empty for unknown, absent or disabled settings.
func (s *Service) SettingsWithSupplier(ctx context.Context, id string) (Settings, string, error) {
	r, err := s.read(ctx, id)
	if r == nil {
		return Settings{}, "", err
	}
	return Settings{r.model, r.sealed.get != nil}, r.supplier, nil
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

func (s *Service) validateOwn(id string, c Credentials) error {
	if !validText(id) || !validModel(c.Model, false) {
		return ErrInvalid
	}
	if !s.allowOwn {
		return ErrForbidden
	}
	if c.Key.get != nil && !validKey(c.Key) {
		return ErrInvalid
	}
	return nil
}

func (s *Service) retainedKey(id, supplier string, m Model, old *Record) (Secret, error) {
	if old == nil || old.model.Provider != m.Provider || old.model.Endpoint != m.Endpoint {
		return Secret{}, ErrInvalid
	}
	return s.open(id, *old, supplier)
}

func (s *Service) selectDraft(ctx context.Context, id, supplier string, c Credentials) (Choice, Secret, error) {
	if err := ctx.Err(); err != nil {
		return Choice{}, Secret{}, err
	}
	if err := s.validateOwn(id, c); err != nil {
		return Choice{}, Secret{}, err
	}
	key := c.Key
	if key.get == nil {
		old, err := s.read(ctx, id)
		if err != nil {
			return Choice{}, Secret{}, err
		}
		key, err = s.retainedKey(id, supplier, c.Model, old)
		if err != nil {
			return Choice{}, Secret{}, err
		}
	}
	return Choice{c.Model, Own}, key, nil
}

// Save retains an omitted key and its supplier only for an unchanged
// destination. A replacement key has unknown attribution.
func (s *Service) Save(ctx context.Context, id string, c Credentials) error {
	return s.save(ctx, id, "", c)
}

// SaveWithSupplier attributes a new key to the authenticated supplier.
// Authorize the subject and supplier before calling. Omission retains both
// the key and its original supplier, even when another person edits.
func (s *Service) SaveWithSupplier(ctx context.Context, id, supplier string, c Credentials) error {
	if !validText(supplier) {
		return ErrInvalid
	}
	return s.save(ctx, id, supplier, c)
}

func (s *Service) save(ctx context.Context, id, supplier string, c Credentials) error {
	if err := s.validateOwn(id, c); err != nil {
		return err
	}
	return safeStore(ctx, s.store.Edit(ctx, id, func(old *Record) (*Record, error) {
		m := c.Model
		if c.Key.get == nil {
			if _, err := s.retainedKey(id, "", m, old); err != nil {
				return nil, err
			}
			return &Record{m, old.sealed, old.supplier}, nil
		}
		a, err := s.aead()
		if err != nil {
			return nil, ErrKey
		}
		return &Record{m, NewSecret(string(a.Seal(nil, nil, []byte(c.Key.value()), binding(id, m)))), supplier}, nil //nolint:gosec // G407: NewGCMWithRandomNonce generates the nonce and requires a nil nonce argument.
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
