<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/wordmark-dark.svg">
    <img src=".github/assets/wordmark.svg" alt="ai-go" height="48">
  </picture>
</h1>

**Select a model for each subject and request text or structured answers from Go.**

[![License](https://img.shields.io/badge/license-Apache--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE) [![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/ai-go/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/ai-go/actions/workflows/check.yaml) [![Scorecard](https://img.shields.io/ossf-scorecard/github.com/ostendorf-cloud/ai-go?label=scorecard&style=flat-square&labelColor=24292f&color=00656e)](https://scorecard.dev/viewer/?uri=github.com/ostendorf-cloud/ai-go)

**[📚 Documentation](docs/design.md)** · **[🤝 Contributing](CONTRIBUTING.md)** · **[🔒 Security](SECURITY.md)**

</div>

<!-- markdownlint-configure-file { "MD033": { "allowed_elements": ["div", "h1", "picture", "source", "img"] }, "MD041": { "allow_preamble": true } } -->

---

## ✨ What it is

Import `github.com/ostendorf-cloud/ai-go` as `ai`. Use the same request for Claude and OpenAI compatible endpoints. A subject can use its own model when the operator permits it. The library stores credentials in PostgreSQL with authenticated encryption. Use `NewWithAdmission` to restrict the operator model to named subjects without a database. For daily token limits, supply a budget store such as `ai.Postgres`. Operator calls can share an installation limit and have a limit per subject. Own models have a separate limit per subject.

## 🚧 Status

The public API may change before 1.0.0.

## 🚀 Quick start

With Go 1.27.5, run the [offline example](example_test.go) from this checkout.

```sh
go test -run ExampleService_Complete -v .
```

The example returns `Blue`. For a live request, omit `Executor`, set the operator endpoint and model, and pass the credential through `ai.NewSecret`. The provider may charge for each request.

## Check a model feature

Authorize the subject and check where data may go before calling `service.CheckCapability(ctx, id, ai.CapabilityJSONSchema, 0)`. This asks for one invented JSON object. Use `ai.CapabilityTools` separately to request one tool call without executing it. Each check selects the model again and tests one sample. Checking both can mean two paid requests, including input and output charges for unusable answers.

Use `service.CheckOwnCapability(ctx, id, draft, ai.CapabilityTools, 0)` to check unsaved credentials without changing the saved model. Translate `Diagnostic.Reason` for the user. The [design guide](docs/design.md#operator-settings) covers keyless endpoints, reasoning effort and separate network permissions.

Zero allows 1,024 output tokens. Pass a positive limit to override it. Reasoning can consume that allowance and cause truncation. Inspect status, error and usage as in the [offline example](example_test.go). Keep the reservation ID for [reconciliation](docs/design.md#daily-token-limits).

## 📚 Documentation

Read the [concept](CONCEPT.md), [English design](docs/design.md) or [German design](docs/design.de.md) before enabling own models.

## 📄 License

[Apache 2.0](LICENSE)
