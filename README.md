# University Talks

A responsive university talks organizer built with Go, server-rendered HTML,
HTMX, and PostgreSQL.

## Features

- Public month calendar, upcoming talks, and talk details.
- Signed-in talk options with titles and descriptions, created by speakers or organizers.
- Organizer editing, rescheduling, and cancellation of existing scheduled talks.
- Unlimited RSVPs with withdrawal and duplicate prevention.
- Public attendance counts; names and emails are visible only to organizers.
- Organizer-created accounts, email/password login, and persistent cookie sessions.
- English interface, configurable university timezone, and mobile-friendly views.

Canceled talks remain labeled on the calendar and retain existing RSVPs. New
RSVPs close when a talk starts or is canceled. Rescheduling preserves RSVPs.
Forms and navigation work without JavaScript; HTMX enhances calendar navigation.
Accounts are for speakers and organizers only. Students browse the public
calendar without accounts, and student attendance is not recorded. RSVP counts
and private attendee lists cover signed-in speakers and organizers only; there
is no My attendance page.

## Visual style

University Talks uses a SUSE-inspired theme based on the public
[SUSE design language](https://brand.suse.com/design-language): Pine (`#0c322c`),
Jungle (`#30ba78`), Fog (`#efefef`), and horizontal green accents. Dark green
text and light surfaces keep small text and controls legible.

The SUSE variable typeface is served locally, with Verdana as its fallback.
Its source is [Google Fonts](https://github.com/google/fonts/tree/main/ofl/suse)
and its SIL Open Font License is included in `web/static/SUSE.OFL.txt`.
No third-party font requests are made by the app. The application retains the
University Talks name and does not use SUSE logos or imply SUSE endorsement.

## Documentation

- [User manual](USER_MANUAL.md): student visitor, speaker, and organizer workflows.
- [Contribution guide](CONTRIBUTION.md): development setup, tests, and pull requests.

## Run everything with Docker

Requirements: Docker with the Compose plugin, and a terminal for administrator
password entry. No local Go or PostgreSQL installation is necessary.

1. Copy `.env.example` to `.env`. Replace `APP_SECRET` with at least 32 random
   characters and set `POSTGRES_PASSWORD` and `UNIVERSITY_TIMEZONE`.
   Compose reads `.env` automatically; do not commit it.

   ```sh
   cp .env.example .env
   ```

   For example, `openssl rand -hex 32` generates a suitable random secret.
2. Build and start the application and database:

   ```sh
   docker compose up --build -d --wait
   ```

3. Create the first organizer from an interactive terminal:

   ```sh
   docker compose exec app /usr/local/bin/admin -action create \
     -email organizer@example.edu -name "Talk Organizer"
   ```

   Enter and confirm a 12-72-byte password at the hidden prompts.
4. Open <http://127.0.0.1:8080>, sign in, and create other accounts using **Accounts**.

The image includes the server, admin command, templates, assets, and timezone
data. It runs as a non-root user; Compose uses a read-only application filesystem.
Database migrations run at startup after PostgreSQL becomes healthy. The app
health check verifies database connectivity through `/healthz`.

`DATABASE_URL` is for Go commands running on the host. Compose supplies a
separate URL using `db:5432`. Its default interpolates `POSTGRES_PASSWORD`;
use a URL-safe password (for example, random hexadecimal characters), or set
`DOCKER_DATABASE_URL` with a percent-encoded password if it contains reserved URL
characters. Keep `DATABASE_URL` consistent when switching to host development.

Useful commands:

```sh
docker compose ps
docker compose logs --tail=100 app
docker compose exec app /usr/local/bin/admin -action reset-password -email speaker@example.edu
docker compose up --build -d --wait app
docker compose down
```

Stopping with `docker compose down` preserves the database volume. **Do not add
`--volumes` unless you intend to delete all accounts, talks, and RSVPs.**
Changing `POSTGRES_PASSWORD` does not change credentials in an already
initialized database; coordinate password rotation with PostgreSQL.

Host ports default to 8080 for the app and 5438 for PostgreSQL; override
`APP_PORT` or `DB_PORT` if occupied. Update the host `DATABASE_URL` when changing
`DB_PORT`. `HTTP_ADDR` is fixed to `0.0.0.0:8080` inside Compose so published
ports and the health check work.

## Local setup

Requirements: Go 1.26 or later, PostgreSQL 17 (or Docker Compose), and a terminal
for secure administrator password entry.

1. Download dependencies:

   ```sh
   go mod download
   ```

2. Copy `.env.example` to `.env`, replace `APP_SECRET` with at least 32 random
   characters (for example, the output of `openssl rand -hex 32`), and choose an
   IANA timezone such as `Europe/Madrid`. `.env` is ignored by Git.

3. Start PostgreSQL using the settings in `.env`:

   ```sh
   docker compose up -d --wait db
   ```

   The sample password matches the development URL in `.env.example`. Use a different
   password for a real deployment and update `DATABASE_URL` accordingly.
   Compose reads `.env` automatically and validates application variables even when only
   starting the database. Do not start the Docker `app` service when running the
   Go server on the same port.

4. Load environment variables in the shell. The app does **not** load `.env`
   automatically:

   ```sh
   set -a
   . ./.env
   set +a
   ```

5. Apply schema migrations and create the first organizer:

   ```sh
   go run ./cmd/server -migrate-only
   go run ./cmd/admin -action create -email organizer@example.edu -name "Talk Organizer"
   ```

   The administrator command securely prompts for a password and confirmation.
   Passwords must contain 12–72 bytes; never put them in command-line arguments.

6. Start the application:

   ```sh
   go run ./cmd/server
   ```

   Open <http://127.0.0.1:8080>. Sign in as the organizer and use **Accounts** to
   create speaker or organizer accounts. Share credentials through an approved
   secure channel.

Migrations are also applied on normal server startup. They are embedded in the
binary, recorded by filename, and applied transactionally under a database lock.
For future schema changes, add a new numbered SQL migration rather than editing
an already-applied migration. Back up the database before deploying migrations.
Migration `002_speaker_accounts.sql` converts existing `attendee` accounts to
`speaker` accounts, preserving passwords, sessions, talks, and RSVPs.

## Typical workflow

1. An organizer creates a speaker account.
2. Speakers and organizers browse **Talk options**, or add an informational title and description.
3. Students browse existing scheduled talks on the public calendar; signed-in speakers and organizers can RSVP or withdraw.
4. Organizers can reschedule, edit scheduled talk details, inspect private
   attendee lists, and cancel scheduled talks.

Talk options are informational only: adding one does not assign a speaker,
request approval, or schedule an event. Speakers can edit their own options;
organizers can edit any option. The catalog is available to signed-in users.
Topic-request pages, controls, submission, and review actions have been removed.
`/proposals` and `/proposals/new` return 404. Historical request data remains in
PostgreSQL but is not exposed as application pages. Existing scheduled talks
remain available; there is no new-talk request/scheduling form in the UI.
Migration `003_talk_options.sql` adds the catalog without changing existing data.

## Configuration

| Variable | Purpose |
| --- | --- |
| `DATABASE_URL` | Required PostgreSQL connection URL. |
| `APP_SECRET` | Required random secret of at least 32 bytes for CSRF signatures. |
| `UNIVERSITY_TIMEZONE` | IANA timezone; defaults to `UTC`. |
| `HTTP_ADDR` | Listen address; defaults to `127.0.0.1:8080`. |
| `SECURE_COOKIES` | Boolean; defaults to `false` for local HTTP only. Set `true` behind HTTPS. |
| `POSTGRES_PASSWORD` | Compose database password; required for initial database setup. |
| `DOCKER_DATABASE_URL` | Optional Compose-only database URL override; defaults to the `db` service. |
| `APP_PORT` / `DB_PORT` | Compose host ports; default to `8080` / `5438`. |

Scheduling forms accept local university times. Missing or repeated times during
daylight-saving clock changes are rejected with field-level feedback. Instants
are stored using PostgreSQL `timestamptz`.
Reschedules must take place entirely Monday-Friday in the
university timezone. Saturdays, Sundays, and intervals that cross a weekend are
rejected. A talk ending exactly at Saturday midnight is allowed, because it
occupies no weekend time. Existing schedules are not automatically changed.

`GET /healthz` reports database readiness (`200` when available, `503` otherwise).
Application data and sessions persist in PostgreSQL. Compose stores data in a
named volume; ordinary `docker compose down` preserves it.

## Account recovery

There is no public signup, university SSO, email verification, or self-service
password recovery. Accounts are application accounts provisioned by organizers,
not independently verified university identities.

An administrator with database access can reset a password from a terminal:

```sh
go run ./cmd/admin -action reset-password -email speaker@example.edu
```

This invalidates that account's existing sessions. The same command's `create`
action can provision additional accounts locally; `-role speaker` selects the
speaker role instead of the default organizer role.

## Validation

```sh
go test ./...
go vet ./...
go build ./cmd/server ./cmd/admin
```

Unit tests cover proposal permissions and timezone boundaries. PostgreSQL-backed
tests cover HTTP workflows, privacy, CSRF, sessions and recovery, database
constraints, concurrent duplicate RSVPs, cancellation races, and restart
persistence. They explicitly skip unless `TEST_DATABASE_URL` is set.

Create a dedicated database whose name ends in `_test`, then run:

```sh
TEST_DATABASE_URL='postgres://USER:PASSWORD@localhost:5432/academic_test?sslmode=disable' \
  go test -race ./...
```

Tests create and remove their own isolated schemas and require schema-creation
permissions. Never point test configuration at a production database.

For a browser smoke check, exercise anonymous calendar browsing, organizer
account creation, catalog browsing/editing, speaker RSVP/withdrawal, rescheduling,
and cancellation. Check desktop and narrow mobile widths, keyboard focus,
calendar back/forward navigation, and form submission with JavaScript disabled.

## Deployment

Build and run `cmd/server` as a non-root user with PostgreSQL access. Terminate
HTTPS at a trusted reverse proxy, set `SECURE_COOKIES=true`, use a random
`APP_SECRET`, protect database credentials, and configure encrypted database
connections outside local development. Restrict the application's listening
interface to the proxy and back up PostgreSQL regularly.
The supplied Compose configuration is for local use: HTTP is bound to loopback
and database TLS is disabled. Adapt the network and database URL for your
deployment rather than exposing the local configuration directly.

Sessions expire after 12 hours and are rotated at login. Passwords use bcrypt;
state-changing requests require signed CSRF tokens. Login attempts are bounded
per direct client IP (10 attempts per 15 minutes per process). The app does not
trust forwarded IP headers: when using a proxy, configure additional login
rate-limiting there so users do not share the application's proxy-IP quota.
Operational errors are logged without passwords or session tokens.

## Project layout

- `cmd/server`: configuration, migrations, HTTP server, graceful shutdown.
- `cmd/admin`: secure account provisioning and password reset.
- `internal/app`: PostgreSQL persistence, authentication, workflows, HTTP handlers, tests.
- `migrations`: embedded versioned SQL schema migrations.
- `web`: embedded templates, CSS, JavaScript, and locally served HTMX.

HTMX 2.0.8 is vendored with its license in `web/static/htmx.LICENSE`. The
SUSE typeface is distributed under its separate SIL Open Font License in
`web/static/SUSE.OFL.txt`. The application is licensed under Apache 2.0; see `LICENSE`.

## Not included yet

Email notifications, university SSO, public registration, recovery emails,
recurring talks, waitlists/capacity limits, room booking/conflict detection,
calendar integrations, multiple universities, and additional interface languages.