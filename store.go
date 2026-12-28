// SPDX-License-Identifier: Apache-2.0

package ai

import "context"

// Record is opaque to in-memory stores. Never modify a shared record.
type Record struct {
	model    Model
	sealed   Secret
	supplier string
}

// Store returns nil for absence. Edit serializes changes for one subject,
// including absent records. Commit only on success. A nil result deletes.
type Store interface {
	Read(context.Context, string) (*Record, error)
	Edit(context.Context, string, func(*Record) (*Record, error)) error
}

// SupplierID returns the saved key supplier or an empty string if unknown.
func (r Record) SupplierID() string { return r.supplier }

// SupplierRemover removes a subject's model only if its key still belongs
// to the given supplier. The caller authorizes the departure.
type SupplierRemover interface {
	RemoveForSupplier(ctx context.Context, subject, supplier string) error
}

// AccountRemover removes a supplier's models across the installation.
// Restrict this capability to authorized account deletion.
type AccountRemover interface {
	RemoveAllForSupplier(ctx context.Context, supplier string) error
}
