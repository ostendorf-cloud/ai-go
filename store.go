// SPDX-License-Identifier: Apache-2.0

package ai

import "context"

// Record is opaque to in-memory stores. Never modify a shared record.
type Record struct {
	model  Model
	sealed Secret
}

// Store returns nil for absence. Edit serializes changes for one subject,
// including absent records. Commit only on success. A nil result deletes.
type Store interface {
	Read(context.Context, string) (*Record, error)
	Edit(context.Context, string, func(*Record) (*Record, error)) error
}
