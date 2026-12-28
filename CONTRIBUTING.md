# Contributing

## Set up

```sh
task setup
```

`task setup` installs the tools that `mise.toml` pins and sets `core.hooksPath` to `hooks/git`. The commit hook needs `python3` on the path. Turn on commit signing with `git config commit.gpgsign true`: the check `commit-signatures` fails for a commit that GitHub does not report as verified.

## Checks

```sh
task check
```

`task --list` names every check. CI runs one job per check, named like the check, and each job runs the task of that name. Commit and secret checks run independently of changed paths. For other checks, a job is skipped when no changed file can affect it: the map is in `.github/affected-checks.json`. The release pull request, from the branch `release-me/main` of this repository, runs every check, and so does every run in which the job `affected` fails.

## Commits and pull requests

The rules are the skills `commit` and `pull-request`: Conventional Commit, signed, signed off, squash merge. The checks `commit-subjects`, `commit-signoff` and `commit-signatures` enforce the first three.

## Go and PostgreSQL

Use a disposable PostgreSQL 18 cluster with a superuser. Set `AI_TEST_DATABASE` to a pgx
connection string for a role allowed to create databases. Each test creates
and drops its own database. If unset, pgx uses the standard PG environment.
Run `task generate` after changing SQL queries or migrations.
Commit generated files. Use `task fmt` before `task check`. The latter runs
local checks. GitHub verifies commit signatures and reviews dependencies
on pull requests. The Markdown linter excludes the one-line CLAUDE.md
include, whose exact content is checked by agents-md.
