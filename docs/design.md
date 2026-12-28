# Model selection and storage

[Deutsch](design.de.md)

Authenticate and authorize every subject before calling the service. Use a stable, opaque ID without surrounding whitespace. Redact messages and enforce location policy before sending data. For personal data use only local models or models in Germany. Restrict outbound access independently of DNS checks.

Set Config.Operator to a model and credential or leave it nil. With AllowOwn, an existing subject record wins. Without a record the operator wins. With own models disabled, reads ignore records and Save returns ErrForbidden. Remove still deletes a record. With neither source Resolve returns ErrNoModel. Treat a preview as a snapshot. Complete resolves again and never switches on a storage, key or provider error. A paid POST can succeed even if its response is lost. The library never retries it.

Use PostgreSQL 18 or newer for uuidv7(). Run Migrate with a dedicated owner that can create schemas and tables, with public first on the search path. Reserve ai_go_version and ai_rollback for this library. Give the runtime role USAGE on public and only SELECT, INSERT, UPDATE and DELETE on public.ai_models. Revoke CREATE on public from PUBLIC. Use a separate login without ownership, role inheritance from the owner, superuser or BYPASSRLS. Grant no rights on migration metadata or rollback storage. Down moves the table into a private schema. Up restores it. Stop clients before rollback.

Each transaction sets ai.subject_id locally and filters by subject. Forced row policies guard against missing predicates. A client with arbitrary SQL can set its own scope. Keep the pool inside trusted code. Keep one random 32 byte sealing key per installation in secret storage and back it up separately. Losing it requires replacing stored credentials. Supply a new credential on creation or when changing provider or endpoint. Omission retains it for model changes.

Use an HTTPS base ending in /v1 for both APIs. The client appends /chat/completions or /messages. AllowLocalOperator permits private and loopback addresses for the operator model. HTTP requires that option and a private or loopback address on every connection. Public addresses always require HTTPS. Redirects and proxies are disabled. The deadline is at most 60 seconds and the body limit is 4 MiB. Treat successful text as untrusted. Check errors with errors.Is and inspect usage even on refusal, truncation or invalid output. Nil counts mean unknown. Avoid logging requests or answers.

Schema names use 1 to 64 ASCII letters, digits, underscores or hyphens. Supply a closed object with all properties required and primitive string, integer, number or boolean values. Other shapes and constraints fail before dispatch.

## Reply to tool calls

The [offline example](../example_test.go) asks how many pens remain. It offers `stock` with one required string field, `item`. The model requests `{"item":"pen"}` with ID `a`. The app checks the name, arguments and permission to read pen stock. It appends the assistant message and a tool reply with ToolCallID `a` and Content `3`. It offers no tools on the next turn. The final answer is “Three pens remain.”

Give each tool a unique name under the schema naming rules. Fields follow the same closed object rules. An empty field map allows a parameterless tool. Each call needs a nonblank ID and one JSON object in Arguments. Use UTF-8 throughout. Treat arguments as untrusted. Check the actual fields, types and values before authorizing and executing each action.

When Finish is ToolRequested, copy Answer and the ordered ToolCalls into one assistant message. Text is optional. Immediately append one message with role `tool` and nonblank Content per ID, in any order. IDs must be unique within that batch. End the history with the complete batch or user text. Earlier calls may name tools you no longer offer. The app keeps history and decides when to stop.

Before every Complete, authorize the subject, redact history and results and enforce data location. Each turn selects the model again and makes at most one attempt. Check Usage on every turn, even on failure. ErrInvalid rejects invalid history or tools before selection. ErrAnswer rejects the whole batch for a malformed call or an unoffered name. Errors clear both Answer and ToolCalls. Schema checks only the final answer.

Use keyed literals for Request, Message and Result. Message and Result now contain slices. Compare fields individually and use stable IDs as map keys.

## Planned extensions

An optional admission dependency can allow named subjects on the operator model and reserve estimated input plus maximum output atomically against both installation and subject UTC daily limits. Own models use a separate optional budget. Settle actual usage even for unusable answers. Keep reservations for missing counts, interrupted calls and failed settlement until reconciliation. Retry settlement by reservation ID without repeating the request. Synthetic capability probes use the same selection, network and accounting path with schema and tool examples free of user content.

## Configure a subject

Pass `ai.Postgres{Pool: runtimePool}` and `ai.NewSecret(string(keyBytes))` to New with AllowOwn enabled. Call Save with Credentials, then read Settings for Model and HasKey. Remove deletes the current record. Use an empty Secret to retain a key. An explicitly empty credential fails validation.

For a structured answer, set Request.Schema to `&ai.Schema{Name: "decision", Fields: map[string]string{"accept": "boolean"}}`. Integer fields require integer notation without a decimal point or exponent. Start with an optional system message. Set MaxTokens to a positive output limit. Use ErrRefused, ErrTruncated and ErrAnswer to distinguish unusable results. ErrProvider indicates a provider error and ErrTransport indicates a connection failure. Cancellation and deadlines use context errors.
