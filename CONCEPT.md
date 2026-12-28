# ai-go

## Purpose

A Go application can use one model for the installation and let each subject choose another.

## Users

Developers integrate the library. Operators decide whether people, households or organizations can supply their own model.

## What it does

For each request, ai-go selects the subject's own model when policy allows it and a record exists. Otherwise it selects the operator model. Without either it returns an error. It sends messages to an OpenAI compatible endpoint or Claude and returns text or validated JSON with any reported usage.

## What it does not do

The library never switches models after a failure. The app controls identity, authorization, redaction and where data may go. Tool execution belongs to the app. Tool messages, budgets and capability checks are design goals only.

## Basics

One database holds one installation. The app supplies a stable subject ID and keeps the sealing key outside PostgreSQL. Read the [design](docs/design.md) for storage, request limits and planned extensions.
