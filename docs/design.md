# Model selection and storage

[Deutsch](design.de.md)

Authenticate and authorize every subject before calling the service. Use a stable, opaque ID without surrounding whitespace. Redact messages and enforce location policy before sending data. For personal data use only local models or models in Germany. Restrict outbound access independently of DNS checks.

Set Config.Operator to a model and credential or leave it nil. With AllowOwn, an existing subject record wins. Without a record the operator wins. With own models disabled, reads ignore records and Save returns ErrForbidden. Remove still deletes a record. With neither source Resolve returns ErrNoModel. Treat a preview as a snapshot. Complete resolves again and never switches on a storage, key or provider error. A paid POST can succeed even if its response is lost. The library never retries it.

Use PostgreSQL 18 or newer for uuidv7(). Run Migrate with a dedicated owner that can create schemas and tables, with public first on the search path. Reserve ai_go_version and ai_rollback for this library. Give the runtime role USAGE on public and only SELECT, INSERT, UPDATE and DELETE on public.ai_models. Revoke CREATE on public from PUBLIC. Use a separate login without ownership, role inheritance from the owner, superuser or BYPASSRLS. Grant no rights on migration metadata or rollback storage. Migrate and Down use the same PostgreSQL advisory lock to serialize migrations within a database. Each Down reverses one migration. Migrate restores them. Stop clients before rollback.

Each transaction sets ai.subject_id locally and filters by subject. Forced row policies guard against missing predicates. A client with arbitrary SQL can set its own scope. Keep the pool inside trusted code. Keep one random 32 byte sealing key per installation in secret storage and back it up separately. Losing it requires replacing stored credentials. Supply a new credential on creation or when changing provider or endpoint. Omission retains it for model changes.

Use an HTTPS base ending in /v1 for both APIs. For Claude an address without a path gets /v1. The client appends /chat/completions or /messages. AllowLocalOperator permits private and loopback addresses for the operator model. HTTP requires that option and a private or loopback address on every connection. Public addresses always require HTTPS. Redirects and proxies are disabled. The deadline is at most 60 seconds and the response body limit is 4 MiB. Treat successful text as untrusted. Check errors with errors.Is and inspect usage even on refusal, truncation or invalid output. Nil counts mean unknown. Avoid logging requests or answers.

Schema names use 1 to 64 ASCII letters, digits, underscores or hyphens. Supply a closed object with all properties required and primitive string, integer, number or boolean values. An initialized empty Fields map accepts only the empty object `{}`. A nil map is invalid. Other shapes and constraints fail before dispatch.

## Reply to tool calls

The [offline example](../example_test.go) asks how many pens remain. It offers `stock` with one required string field, `item`. The model requests `{"item":"pen"}` with ID `a`. The app checks the name, arguments and permission to read pen stock. It appends the assistant message and a tool reply with ToolCallID `a` and Content `3`. It offers no tools on the next turn. The final answer is “Three pens remain.”

Give each tool a unique name under the schema naming rules. Fields follow the same closed object rules. An empty field map allows a parameterless tool. Each call needs a nonblank ID and one JSON object in Arguments. Use UTF-8 throughout. Treat arguments as untrusted. Check the actual fields, types and values before authorizing and executing each action.

When Finish is ToolRequested, copy Answer and the ordered ToolCalls into one assistant message. Text is optional. Immediately append one message with role `tool` and nonblank Content per ID, in any order. IDs must be unique within that batch. End the history with the complete batch or user text. Earlier calls may name tools you no longer offer. The app keeps history and decides when to stop.

Before every Complete, authorize the subject, redact history and results and enforce data location. Each turn selects the model again and makes at most one attempt. Check Usage on every turn, even on failure. ErrInvalid rejects invalid history or tools before selection. ErrAnswer rejects the whole batch for a malformed call or an unoffered name. Errors clear both Answer and ToolCalls. Schema checks only the final answer.

Use keyed literals for Request, Message and Result. Message and Result now contain slices. Compare fields individually and use stable IDs as map keys.

## Daily token limits

Use NewWithAdmission with `Admission{OperatorSubjects: []string{"demo"}}` to restrict the operator model to one exact ID. A nil list allows everyone. An empty list denies everyone. New leaves all controls off. Resolve previews selection without checking eligibility or reserving tokens. Complete checks the selected operator model and returns ErrOperatorDenied on denial. Own models keep precedence. ErrRefused means the provider refused an answer.

Admission takes three optional `*int64` limits. InstallationLimit covers all operator calls in one installation. OperatorLimit covers one subject’s operator calls. OwnLimit covers one subject’s own calls across model changes, key changes and removal. A nil limit disables that check. Zero blocks positive estimates. Negative limits are invalid. Any enabled limit requires Admission.Store. Use one installation per database and the same policy in every process. Unmetered sources leave no history.

Grant the trusted runtime role SELECT, INSERT and UPDATE on public.ai_operator_totals, public.ai_subject_totals and public.ai_reservations. Withhold DELETE. Only the operator total spans subjects. Reserve ai_budget_rollback for budgets and ai_rollback for models. Give the runtime role no access to either schema.

Before dispatch, the store reserves one token per JSON request byte, including framing and schema, plus MaxTokens. The store checks the installation first. ErrInstallationLimit, ErrOperatorLimit and ErrOwnLimit identify the exhausted allowance. Estimates can differ from provider counts. Settlement refunds unused tokens or books the full overage against the original UTC day, even for refused, truncated or invalid answers. Limits cannot guarantee a billing ceiling.

Keep the ID from CompleteWithReservation with the authorized subject. An empty ID means no reservation. Check for ErrAccounting with errors.Is even when another error accompanies it. When a reservation or settlement fails because of cancellation or a deadline, errors.Is also matches context.Canceled or context.DeadlineExceeded. If the database confirmation is lost during reservation, the service returns the known ID with ErrAccounting and sends no request. The hold may exist. Only if you can confirm that no request went out, settle that hold with zero input and zero output tokens.

For Claude, Usage.Input includes ordinary input, cache writes and cache reads. Omitted cache counts contribute zero. A missing base count, an invalid count or an overflowing sum leaves input unknown. For previously settled reservations, retry only with the counts originally recorded, even if they excluded cached input.

If usage is incomplete, the hold stays open without expiry. Once both counts are reliable, call BudgetStore.Settle with a fresh context, the same subject and ID and both counts. If settlement fails, the database may already have recorded the counts. Retry BudgetStore.Settle with identical counts. This charges usage only once. Different counts return ErrSettlementConflict. Never repeat the completion to recover a charge.

## Check one model feature

After authorizing the subject and checking data location, call `service.CheckCapability(ctx, id, ai.CapabilityJSONSchema, 0)`. It asks for exactly `{"value":7}`. With `ai.CapabilityTools` it asks for one `record_value` call with the same arguments. The service sends only the invented example and never executes a tool. Each check selects the model again and uses normal admission. Checking both features can cost two requests. Providers can charge for input and output even when an answer is unusable.

Zero allows 1,024 output tokens. A positive limit passes through unchanged. Negative limits and unknown capabilities return ErrInvalid. Reasoning can consume output tokens. ErrTruncated leaves the check inconclusive, as do ErrRefused and ErrAnswer.

Read Diagnostic.Status alongside the error. Supported means this one sample passed for the reported Source and Provider. Unsupported requires an explicit rejection and returns ErrProvider. For OpenAI compatible endpoints we recognize HTTP 400 invalid_request_error with unsupported_parameter for the requested response_format or tools, or unsupported_value for response_format.type. Claude’s generic rejection and ambiguous provider errors remain inconclusive. The service ignores error prose.

Inspect Usage even on failure. A nil count means unknown. Keep ReservationID with the subject for [reconciliation](#daily-token-limits). ErrAccounting can accompany any observed status. Never repeat a check to settle a hold.

## Configure a subject

Pass `ai.Postgres{Pool: runtimePool}` and `ai.NewSecret(string(keyBytes))` to New with AllowOwn enabled. Call Save with Credentials, then read Settings for Model and HasKey. Remove deletes the current record. Use an empty Secret to retain a key. An explicitly empty credential fails validation.

For a structured answer, set Request.Schema to `&ai.Schema{Name: "decision", Fields: map[string]string{"accept": "boolean"}}`. Integer fields require integer notation without a decimal point or exponent. Start with an optional system message. Set MaxTokens to a positive output limit. Use ErrRefused, ErrTruncated and ErrAnswer to distinguish unusable results. ErrProvider indicates a provider error and ErrTransport indicates a connection failure. Cancellation and deadlines use context errors.

## Operator settings

For a local server, set `Operator` to `&ai.Credentials{Model: ai.Model{Provider: ai.OpenAI, Endpoint: "http://127.0.0.1:8080/v1", Name: "demo"}}` and set `AllowLocalOperator: true`. Omitting Key sends no Authorization header. An explicit empty key is invalid. A supplied key uses Bearer authentication on OpenAI. Claude and all own models require a key.

Both local access flags are booleans and default to false. HTTP exposes credentials and messages in transit. Only the operator can use HTTP, and every address must be private or loopback. With `AllowOwn: true, AllowLocalOwn: true`, subjects can direct HTTPS requests to internal services. Restrict outbound traffic independently. The operator flag has no effect on own models.

Set `OperatorReasoningEffort: "high"` for the operator alone. The empty string leaves the provider default. Both protocols accept low, medium, high, xhigh and max in configuration. OpenAI also accepts minimal and none. Check the model’s supported levels before use. OpenAI receives reasoning_effort and max_completion_tokens. Claude receives output_config.effort and max_tokens. Verify that compatible servers honor the output cap. If ErrTruncated occurs, account for the attempt first. You can authorize a separate, potentially billable request with a larger cap. The library never retries.

If your app uses zero for unlimited, pass nil for the corresponding daily limit. For example, start with `var budget *int64` and use `if daily != 0 { budget = &daily }` for an int64 setting. A pointer to zero blocks calls.

## Check a draft

Authorize the subject and check the destination and data location first. With AllowOwn enabled, call `service.CheckOwnCapability(ctx, id, draft, ai.CapabilityJSONSchema, 0)`. Supply a key for the first check or a change of provider or endpoint. Omit Key to reuse the same subject’s saved credential when only the model name changes. The service never saves the draft or substitutes another model. The same samples and output caps apply. Reconcile ReservationID and Usage under OwnLimit as for a saved model.

Use keyed Config and Diagnostic literals. Translate Status first. For Unsupported, name the Capability that failed. For Inconclusive, use Reason to suggest a next step. An empty reason means success or a local error. Check the error separately, including ErrAccounting.

| Reason | Message |
| --- | --- |
| `key_refused` | Check the access key. |
| `model_unknown` | Check the model name. |
| `unreachable` | The address lookup or connection failed. |
| `feature_unsupported` | The provider rejected this feature. |
| `provider_limit` | Check the provider’s rate or usage limit. |
| `unclear` | The response did not establish support. |

## Track who supplied an own model key

For a shared space, use the space ID as the subject and the authenticated person's account ID as the supplier. Authorize each operation in your app. Both IDs must be stable, nonempty UTF-8 strings without NUL or surrounding whitespace. Matching is exact.

1. Save a new key with `service.SaveWithSupplier(ctx, space, account, credentials)`. Omitting Key retains the key and its original supplier even if someone else edits the model. A replacement through Save clears attribution.
2. Read both values with `settings, supplier, err := service.SettingsWithSupplier(ctx, space)`. An empty supplier means attribution is unknown or no settings are visible.
3. Call `service.CheckCapabilityForSupplier(ctx, space, account, ai.CapabilityTools, 0)` or `service.CheckOwnCapabilityForSupplier(ctx, space, account, draft, ai.CapabilityTools, 0)`. Both require a valid account ID. For saved keys, including draft reuse, a missing or different supplier returns ErrForbidden before any charge or request. Explicit draft keys and operator models follow the ordinary checks.

Older rows remain usable through the original calls. Supplier checks reject those keys and supplier cleanup leaves them in place. Authorize a replacement with SaveWithSupplier or remove the subject's model with Remove. Custom stores can read Record.SupplierID when implementing cleanup.

## Remove models on departure

Block further saves by the departing person and wait for pending writes. Authorize cleanup separately. Both operations work with own models disabled. Repeating them succeeds. They preserve budgets and keys replaced by another supplier.

- When someone leaves a space, call `store.RemoveForSupplier(ctx, space, account)` on the runtime Postgres store.
- When deleting an account, call `cleanup.RemoveAllForSupplier(ctx, account)` on `cleanup := ai.PostgresCleanup{Pool: cleanupPool}`.

Keep cleanupPool isolated from runtime code. Use a dedicated BYPASSRLS login without ownership, superuser status, inherited permissions or unrelated access. Grant only USAGE on public, DELETE on public.ai_models and SELECT (supplier_id) on that table. The transaction sets row_security off locally so unintended policy filtering fails.

## Deploy and roll back attribution

Run Migrate before deploying the new clients. Stop all v0.2.0 writers before saving attribution. They can replace a key without clearing its previous supplier. Grant the cleanup privileges after migration.

Stop clients before rollback. The first Down drops the index. The second saves known suppliers in the private owner-only schema ai_supplier_rollback and drops the column. Further calls move budgets and then models. Run Migrate to restore. Only the same model ID with unchanged sealed key bytes recovers its supplier. Reapply the column grant before restarting cleanup.
