// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
)

// Capability identifies one synthetic request.
type Capability string

// Features that CheckCapability can exercise.
const (
	CapabilityJSONSchema Capability = "json_schema"
	CapabilityTools      Capability = "tools"
)

// CapabilityStatus describes evidence from this request alone.
type CapabilityStatus string

const (
	// Inconclusive means the sample did not establish support or rejection.
	Inconclusive CapabilityStatus = "inconclusive"
	// Supported means the model returned the expected sample.
	Supported CapabilityStatus = "supported"
	// Unsupported means the provider explicitly rejected the feature.
	Unsupported CapabilityStatus = "unsupported"
)

// DiagnosticReason identifies evidence callers can translate without provider text.
type DiagnosticReason string

// Reasons describe this attempt alone. Only ReasonFeatureUnsupported
// establishes a lack of support for the requested capability.
const (
	ReasonKeyRefused         DiagnosticReason = "key_refused"
	ReasonModelUnknown       DiagnosticReason = "model_unknown"
	ReasonUnreachable        DiagnosticReason = "unreachable"
	ReasonFeatureUnsupported DiagnosticReason = "feature_unsupported"
	ReasonProviderLimit      DiagnosticReason = "provider_limit"
	ReasonUnclear            DiagnosticReason = "unclear"
)

// Diagnostic omits request and response content. Source and Provider are
// empty before selection. Keep ReservationID for reconciliation when present.
type Diagnostic struct {
	Capability Capability
	Status     CapabilityStatus
	// Reason is empty on success and local errors. Check the error separately.
	Reason        DiagnosticReason
	Source        Source
	Provider      Provider
	Usage         Usage
	ReservationID string
}

// CheckCapability makes at most one potentially billable request for an
// authorized subject. Zero selects 1024 output tokens. A positive limit
// overrides it. No tool runs. Check the error even when Status is Supported
// because settlement can fail independently of the answer.
func (s *Service) CheckCapability(ctx context.Context, id string, capability Capability, maxTokens int) (Diagnostic, error) {
	return s.checkCapability(ctx, id, "", nil, capability, maxTokens)
}

// CheckOwnCapability checks an authorized subject's unsaved model under
// the own-model budget. Omit Key only to reuse that subject's saved key
// at the same provider and endpoint. The check can incur one charge.
func (s *Service) CheckOwnCapability(ctx context.Context, id string, draft Credentials, capability Capability, maxTokens int) (Diagnostic, error) {
	return s.checkCapability(ctx, id, "", &draft, capability, maxTokens)
}

// CheckCapabilityForSupplier requires a matching supplier before opening
// a saved own key. Unknown or different suppliers return ErrForbidden.
// Operator selection follows CheckCapability. The caller authorizes access.
func (s *Service) CheckCapabilityForSupplier(ctx context.Context, id, supplier string, capability Capability, maxTokens int) (Diagnostic, error) {
	if !validText(supplier) {
		return Diagnostic{Status: Inconclusive}, ErrInvalid
	}
	return s.checkCapability(ctx, id, supplier, nil, capability, maxTokens)
}

// CheckOwnCapabilityForSupplier requires a valid supplier ID and checks it
// against the saved key when the draft omits Key. An explicit key follows
// CheckOwnCapability. The caller authorizes access.
func (s *Service) CheckOwnCapabilityForSupplier(ctx context.Context, id, supplier string, draft Credentials, capability Capability, maxTokens int) (Diagnostic, error) {
	if !validText(supplier) {
		return Diagnostic{Status: Inconclusive}, ErrInvalid
	}
	return s.checkCapability(ctx, id, supplier, &draft, capability, maxTokens)
}

func (s *Service) checkCapability(ctx context.Context, id, supplier string, draft *Credentials, capability Capability, maxTokens int) (Diagnostic, error) {
	d := Diagnostic{Status: Inconclusive}
	if maxTokens == 0 {
		maxTokens = 1024
	}
	fields := map[string]string{"value": "integer"}
	r := Request{MaxTokens: maxTokens}
	var prompt string
	switch capability {
	case CapabilityJSONSchema:
		prompt = "Return a JSON object with only the integer field value set to 7."
		r.Schema = &Schema{Name: "sample", Fields: fields}
	case CapabilityTools:
		prompt = "Call record_value exactly once with the integer value 7."
		r.Tools = []Tool{{Name: "record_value", Description: "Record an integer.", Fields: fields}}
	default:
		return d, ErrInvalid
	}
	d.Capability = capability
	r.Messages = []Message{{Role: "user", Content: prompt}}
	out, err := s.complete(ctx, id, r, draft, supplier)
	d.Reason = out.reason
	d.Source, d.Provider = out.source, out.provider
	d.Usage, d.ReservationID = out.result.Usage, out.receipt
	switch {
	case out.reason == ReasonFeatureUnsupported:
		d.Status = Unsupported
	case out.valid && capability.matches(out.result):
		d.Status = Supported
	case out.valid:
		d.Reason = ReasonUnclear
		if err == nil {
			err = ErrAnswer
		} else {
			err = errors.Join(ErrAnswer, err)
		}
	}
	return d, err
}

func (c Capability) matches(result Result) bool {
	answer := result.Answer
	if c == CapabilityTools {
		if result.Finish != ToolRequested || len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "record_value" {
			return false
		}
		answer = string(result.ToolCalls[0].Arguments)
	} else if result.Finish != Finished {
		return false
	}
	schema := Schema{Fields: map[string]string{"value": "integer"}}
	var sample struct{ Value int }
	return schema.matches(answer) && json.Unmarshal([]byte(answer), &sample) == nil && sample.Value == 7
}
