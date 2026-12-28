# Model selection and storage

[Deutsch](design.de.md)

Authenticate and authorize every subject before calling the service. Use a stable, opaque ID without surrounding whitespace. Redact messages and enforce location policy before sending data. For personal data use only local models or models in Germany. Restrict outbound access independently of DNS checks.

Set Config.Operator to a model and credential or leave it nil. With AllowOwn, an existing subject record wins. Without a record the operator wins. With own models disabled, reads ignore records and Save returns ErrForbidden. Remove still deletes a record. With neither source Resolve returns ErrNoModel. Treat a preview as a snapshot. Complete resolves again and never switches on a storage, key or provider error. A paid POST can succeed even if its response is lost. The library never retries it.

Use PostgreSQL 18 or newer for uuidv7(). Run Migrate with a dedicated owner that can create schemas and tables, with public first on the search path. Reserve ai_go_version and ai_rollback for this library. Give the runtime role USAGE on public and only SELECT, INSERT, UPDATE and DELETE on public.ai_models. Revoke CREATE on public from PUBLIC. Use a separate login without ownership, role inheritance from the owner, superuser or BYPASSRLS. Grant no rights on migration metadata or rollback storage. Each Down moves one migration’s tables into a private schema. Migrate restores them. Stop clients before rollback.

Each transaction sets ai.subject_id locally and filters by subject. Forced row policies guard against missing predicates. A client with arbitrary SQL can set its own scope. Keep the pool inside trusted code. Keep one random 32 byte sealing key per installation in secret storage and back it up separately. Losing it requires replacing stored credentials. Supply a new credential on creation or when changing provider or endpoint. Omission retains it for model changes.

Use an HTTPS base ending in /v1 for both APIs. The client appends /chat/completions or /messages. AllowLocalOperator permits private and loopback addresses for the operator model. HTTP requires that option and a private or loopback address on every connection. Public addresses always require HTTPS. Redirects and proxies are disabled. The deadline is at most 60 seconds and the body limit is 4 MiB. Treat successful text as untrusted. Check errors with errors.Is and inspect usage even on refusal, truncation or invalid output. Nil counts mean unknown. Avoid logging requests or answers.

Schema names use 1 to 64 ASCII letters, digits, underscores or hyphens. Supply a closed object with all properties required and primitive string, integer, number or boolean values. Other shapes and constraints fail before dispatch.

## Reply to tool calls

The [offline example](../example_test.go) asks how many pens remain. It offers `stock` with one required string field, `item`. The model requests `{"item":"pen"}` with ID `a`. The app checks the name, arguments and permission to read pen stock. It appends the assistant message and a tool reply with ToolCallID `a` and Content `3`. It offers no tools on the next turn. The final answer is “Three pens remain.”

Give each tool a unique name under the schema naming rules. Fields follow the same closed object rules. An empty field map allows a parameterless tool. Each call needs a nonblank ID and one JSON object in Arguments. Use UTF-8 throughout. Treat arguments as untrusted. Check the actual fields, types and values before authorizing and executing each action.

When Finish is ToolRequested, copy Answer and the ordered ToolCalls into one assistant message. Text is optional. Immediately append one message with role `tool` and nonblank Content per ID, in any order. IDs must be unique within that batch. End the history with the complete batch or user text. Earlier calls may name tools you no longer offer. The app keeps history and decides when to stop.

Before every Complete, authorize the subject, redact history and results and enforce data location. Each turn selects the model again and makes at most one attempt. Check Usage on every turn, even on failure. ErrInvalid rejects invalid history or tools before selection. ErrAnswer rejects the whole batch for a malformed call or an unoffered name. Errors clear both Answer and ToolCalls. Schema checks only the final answer.

Use keyed literals for Request, Message and Result. Message and Result now contain slices. Compare fields individually and use stable IDs as map keys.

## Daily token limits

Use NewWithAdmission with `Admission{OperatorSubjects: []string{"demo"}}` to restrict the operator model to one exact ID. A nil list allows everyone. An empty list denies everyone. New leaves all controls off. Resolve previews selection without checking eligibility or reserving tokens. Complete checks the selected operator model and returns ErrOperatorDenied on denial. Own models keep precedence. ErrRefused means the provider refused an answer.

Admission takes three optional `*int64` limits. InstallationLimit covers all operator calls in one installation. OperatorLimit covers one subject’s operator calls. OwnLimit covers one subject’s own calls across model changes, key changes and removal. A nil limit disables that check. Zero blocks positive estimates. Negative limits are invalid. Any enabled limit requires Admission.Store. Use one installation per database and the same policy in every process. Unmetered sources leave no history.

Grant the trusted runtime role SELECT, INSERT and UPDATE on public.ai_operator_totals, public.ai_subject_totals and public.ai_reservations. Withhold DELETE. Only the operator total spans subjects. Reserve ai_budget_rollback for the first Down. The next Down uses ai_rollback for models. Give the runtime role no access to either schema.

Before dispatch, the store reserves one token per JSON request byte, including framing and schema, plus MaxTokens. The store checks the installation first. ErrInstallationLimit, ErrOperatorLimit and ErrOwnLimit identify the exhausted allowance. Estimates can differ from provider counts. Settlement refunds unused tokens or books the full overage against the original UTC day, even for refused, truncated or invalid answers. Limits cannot guarantee a billing ceiling.

Keep the ID from CompleteWithReservation with the authorized subject. An empty ID means no reservation. Check for ErrAccounting with errors.Is even when another error accompanies it. If the database confirmation is lost during reservation, the service returns the known ID with ErrAccounting and sends no request. The hold may exist. Only if you can confirm that no request went out, settle that hold with zero input and zero output tokens.

If usage is incomplete, the hold stays open without expiry. Once both counts are reliable, call BudgetStore.Settle with a fresh context, the same subject and ID and both counts. If settlement fails, the database may already have recorded the counts. Retry BudgetStore.Settle with identical counts. This charges usage only once. Different counts return ErrSettlementConflict. Never repeat the completion to recover a charge.

## Check one model feature

After authorizing the subject and checking data location, call `service.CheckCapability(ctx, id, ai.CapabilityJSONSchema, 0)`. It asks for exactly `{"value":7}`. With `ai.CapabilityTools` it asks for one `record_value` call with the same arguments. The service sends only the invented example and never executes a tool. Each check selects the model again and uses normal admission. Checking both features can cost two requests. Providers can charge for input and output even when an answer is unusable.

Zero allows 1,024 output tokens. A positive limit passes through unchanged. Negative limits and unknown capabilities return ErrInvalid. Reasoning can consume output tokens. ErrTruncated leaves the check inconclusive, as do ErrRefused and ErrAnswer.

Read Diagnostic.Status alongside the error. Supported means this one sample passed for the reported Source and Provider. Unsupported requires an explicit rejection and returns ErrProvider. For OpenAI compatible endpoints we recognize HTTP 400 invalid_request_error with unsupported_parameter for the requested response_format or tools, or unsupported_value for response_format.type. Claude’s generic rejection and ambiguous provider errors remain inconclusive. The service ignores error prose.

Inspect Usage even on failure. A nil count means unknown. Keep ReservationID with the subject for [reconciliation](#daily-token-limits). ErrAccounting can accompany any observed status. Never repeat a check to settle a hold.

## Configure a subject

Pass `ai.Postgres{Pool: runtimePool}` and `ai.NewSecret(string(keyBytes))` to New with AllowOwn enabled. Call Save with Credentials, then read Settings for Model and HasKey. Remove deletes the current record. Use an empty Secret to retain a key. An explicitly empty credential fails validation.

For a structured answer, set Request.Schema to `&ai.Schema{Name: "decision", Fields: map[string]string{"accept": "boolean"}}`. Integer fields require integer notation without a decimal point or exponent. Start with an optional system message. Set MaxTokens to a positive output limit. Use ErrRefused, ErrTruncated and ErrAnswer to distinguish unusable results. ErrProvider indicates a provider error and ErrTransport indicates a connection failure. Cancellation and deadlines use context errors.
