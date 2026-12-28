# ai-go

## Purpose

A Go application can use one model for the installation and let each subject choose another.

## Users

Developers integrate the library. Operators decide whether people, households or organizations can supply their own model.

## What it does

For each request, ai-go selects the subject's own model when policy allows it and a record exists. Otherwise it selects the operator model. Without either it returns an error. It sends messages to an OpenAI compatible endpoint or Claude and returns text, validated JSON or tool calls with any reported usage. The app supplies the conversation history and pairs each tool reply with its call ID. Applications can restrict the operator model to named subjects. Before a paid call, the library can reserve tokens against daily UTC limits for the installation and the subject. Own models have a separate limit per subject. Reported usage replaces the reservation on its original day.

An authorized application can check one feature of the selected model or an unsaved own model with invented data. Each check asks for a structured answer or a single tool call. It reports whether that sample worked, who supplied the model, the provider and any usage. A draft check leaves saved settings intact and uses the subject’s own budget. The same charges apply as for other requests.

## What it does not do

The library never switches models after a failure. The app controls identity, authorization, redaction and where data may go. Only the app knows which actions a subject may perform. It validates arguments, authorizes and executes tools, and decides when to stop. The library leaves unresolved charges open because an interrupted call can still cost money. The application reconciles them with reliable counts.

## Basics

One database holds one installation. The app supplies a stable subject ID and keeps the sealing key outside PostgreSQL. Read the [design](docs/design.md) for storage, request limits and accounting.
