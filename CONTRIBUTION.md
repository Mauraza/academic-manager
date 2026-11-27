# Contributing to University Talks

## Get started

1. Fork or clone the repository and create a focused branch.
2. Follow the [README](README.md) for either the Docker setup or host Go setup.
3. For Go development, install Go 1.26 or later and run `go mod download`.
   Start only the Compose `db` service when running the server on the host.
4. Provision an organizer in a development database and use fictional accounts
   and talks to exercise the [user manual](USER_MANUAL.md).

Keep `.env`, database credentials, passwords, and real attendee information out
of source control, screenshots, logs, and issue reports.

## Code organization and conventions

- [cmd/server](cmd/server): startup, configuration, migrations, graceful shutdown.
- [cmd/admin](cmd/admin): terminal-based account provisioning and password resets.
- [internal/app](internal/app): handlers, authentication, validation, and PostgreSQL workflows.
- [migrations](migrations): ordered, embedded SQL migrations.
- [web](web): embedded HTML templates and locally served assets.

Prefer small changes using existing helpers and Go's standard HTTP/template
patterns. Format Go with `gofmt`; do not introduce a separate frontend build
pipeline for simple template or CSS changes.

Enforce ownership and roles on the server, not just through visible buttons.
Only speakers and organizers have accounts. Students browse publicly; RSVP
lists and counts represent speakers/organizers, not student attendance.
State-changing forms must retain CSRF protection. Never expose attendee names
or emails on public pages or to other attendees.

Talk transitions and RSVP eligibility checks must remain transactional.
Retain database uniqueness constraints and locking that serialize cancellation
with RSVP insertion. Surface invalid input and operational errors explicitly.

Store event instants as `timestamptz`; display and validate local times using
the configured university timezone. Preserve behavior without JavaScript.

For schema changes, add a new numbered migration, such as `004_description.sql`.
Do not edit migrations that have already been applied. Include tests for schema
constraints or data transformations and document deployment implications.
Preserve vendored third-party licenses when updating assets.

## Tests and checks

Run these checks before submitting:

```sh
gofmt -w cmd internal migrations/migrations.go web/web.go
go vet ./...
go test ./...
go build ./cmd/server ./cmd/admin
git diff --check
```

Add focused tests for behavior introduced or fixed by your change. Existing
unit tests cover timezone conversion and proposal permissions. Integration
tests skip without `TEST_DATABASE_URL`, so a plain `go test` is not sufficient
to validate a persistence or HTTP workflow change.

With the development Compose database running, create a separate test database:

```sh
docker compose exec db createdb -U academic academic_test
```

Run PostgreSQL-backed tests with the configured password and host database port:

```sh
TEST_DATABASE_URL='postgres://academic:local-development-only@localhost:5438/academic_test?sslmode=disable' \
  go test -race ./...
```

The example URL assumes the default development password and port; adapt it
to your environment and percent-encode reserved characters in passwords.
Database names must end in `_test`. Tests create and clean up isolated schemas;
the test user needs schema-creation permissions. Never use a production database.
If `academic_test` already exists, reuse it rather than running `createdb` again.

Browser UI tests (`internal/app/ui_test.go`) drive real headless Chromium via
Playwright and require a one-time install of its driver and browser binary:

```sh
go run github.com/mxschmitt/playwright-go/cmd/playwright install chromium
```

On Debian/Ubuntu, append `--with-deps` to also install Chromium's OS-level shared
libraries via `apt-get` (needs root and network access). `--with-deps` only
supports apt-based systems; on other distributions (Fedora, openSUSE, Arch, …),
run the plain `install chromium` command above and install any missing shared
libraries yourself using your distribution's package manager if Chromium fails
to launch. Without this step, the browser tests skip automatically (same as
`TEST_DATABASE_URL`-gated tests) rather than failing.

For Docker changes, also run:

```sh
docker compose config --quiet
docker compose up --build -d --wait
docker compose ps
curl --fail http://127.0.0.1:8080/healthz
```

Use a separate Compose project and unused `APP_PORT` / `DB_PORT` values when
testing alongside an existing instance. Verify organizer provisioning through
`docker compose exec app /usr/local/bin/admin`, timezone loading, static assets,
and data persistence after an app restart.

For UI changes, check desktop and mobile widths, keyboard navigation, calendar
previous/next and browser history, and forms with JavaScript disabled. Exercise
catalog browsing/editing and existing talk RSVP -> reschedule -> cancellation, and
confirm attendee privacy.

## Pull requests and reports

- Keep each pull request focused; explain the problem, behavior changes, and approach.
- List the exact checks run and their results, including any intentionally skipped tests.
- Update the [README](README.md) and [user manual](USER_MANUAL.md) when setup,
  configuration, or user-facing behavior changes.
- Include screenshots for meaningful UI changes using fictional data only.
- Report bugs with reproduction steps, expected/actual results, and sanitized
  environment details. Do not publish credentials or sensitive personal data.

Contributions retain the project's [Apache 2.0 license](LICENSE).
