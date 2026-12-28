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

The public API may change before 1.0.0. Tool calls and capability probes are planned.

## 🚀 Quick start

With Go 1.27.5, run the [offline example](example_test.go) from this checkout.

```sh
go test -run ExampleService_Complete -v .
```

The example returns `Blue`. For a live request, omit `Executor`, set the operator endpoint and model, and pass the credential through `ai.NewSecret`. The provider may charge for each request.

## 📚 Documentation

Read the [concept](CONCEPT.md), [English design](docs/design.md) or [German design](docs/design.de.md) before enabling own models.

## 📄 License

[Apache 2.0](LICENSE)
