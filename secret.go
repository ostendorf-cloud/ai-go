// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"strings"
)

// Secret hides input even when nested in a formatted struct. Zero means omitted.
type Secret struct{ get func() string }

// NewSecret wraps an explicit value, including an empty string.
func NewSecret(value string) Secret { return Secret{func() string { return value }} }

func (k Secret) value() string {
	if k.get == nil {
		return ""
	}
	return k.get()
}
func (Secret) String() string { return "[redacted]" }

// GoString redacts the value in Go syntax output.
func (Secret) GoString() string { return "[redacted]" }

func validKey(k Secret) bool {
	return validText(k.value()) && strings.IndexFunc(k.value(), func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func binding(id string, m Model) []byte {
	b, _ := json.Marshal([3]string{id, string(m.Provider), m.Endpoint})
	return b
}

func (s *Service) aead() (cipher.AEAD, error) {
	b, err := aes.NewCipher([]byte(s.key.value()))
	if err != nil {
		return nil, ErrKey
	}
	return cipher.NewGCMWithRandomNonce(b)
}

func (s *Service) open(id string, r Record, supplier string) (Secret, error) {
	if supplier != "" && supplier != r.supplier {
		return Secret{}, ErrForbidden
	}
	a, err := s.aead()
	if err != nil || r.sealed.get == nil {
		return Secret{}, ErrKey
	}
	v, err := a.Open(nil, nil, []byte(r.sealed.value()), binding(id, r.model))
	if err != nil {
		return Secret{}, ErrKey
	}
	return NewSecret(string(v)), nil
}
