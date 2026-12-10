# Night Watch (team uu_404)

A bank's fraud desk as an API. It receives the events of a night, understands fraud rules written in plain English, and answers each event with a decision, the rules that matched, the facts they read and the balance that is left.

Built for the AI Hackathon preliminary of RUET CSE Fest 2K27. Live at https://uu404.erpbus.tech

| Method | Path | Answer |
|---|---|---|
| GET | `/health` | `{"status":"ok"}` |
| POST | `/decide` | The answer to one event |

How it works, step by step: [ARCHITECTURE.md](ARCHITECTURE.md). Which code and test covers which requirement: [docs/REQUIREMENTS.md](docs/REQUIREMENTS.md).

## Setup

You need Docker with Compose, and `make`. Go runs inside Docker.

```bash
cp .env.example .env
make dev     # live reload, Dockerfile.dev
make prod    # production image, Dockerfile.prod
curl localhost:8080/health
```

It starts without a database and without an API key. Two optional parts are turned on in `.env`:

- **Claude, to understand the rules.** Set `LLM_PROVIDER=anthropic`, `LLM_MODEL=claude-haiku-5-5` and `LLM_API_KEY`. Turn this on for real use. Without it only the small built-in parser works, and it fails on or misreads many free wordings.
- **PostgreSQL, so that a restart does not lose a running night.** Set `DB_CONNECTION=postgres`, `DB_PASSWORD` and `COMPOSE_PROFILES=db`. Add `adminer` to the profiles to look at the data on `127.0.0.1:8083`.

All settings are explained in [.env.example](.env.example). `.env` holds secrets and is never committed.

## Tests

```bash
make test     # all tests
make race     # all tests with the Go race detector
make replay   # sends the official Night 0 to the running service and compares every answer
```

All tests are in `tests/`. The main one is `tests/reference`: a second, simple implementation of the problem statement, which reads the feature definitions from the text of the Rule Language document. Random nights go to both, in shuffled bursts with duplicates and lost events, and every answer must be equal.

To try the API by hand, import [docs/postman/Night_Watch_API.postman_collection.json](docs/postman/Night_Watch_API.postman_collection.json) into Postman.

## Errors

An error has the status and the `error` code of the problem statement. We add a `message` for people, and the `field` at fault when there is one:

```json
{"error":"INVALID_FIELD","message":"The field 'amount' must be a whole number, 1 or more, but it is '50'.","field":"amount"}
```

## Deployment

- Run **exactly one** instance behind HTTPS. The state of a night is in the memory of the process, so two instances would each see half of it.
- Every push to `main` is deployed. No push after the deadline: the service must stay online and unchanged until 14 December 2026, 10:00 PM.
- Never run `docker compose down -v` on the server. It deletes the saved nights.

## What we assumed

The documents do not say how several matched rules make one decision. We take the strictest one (DECLINE, then HOLD, then APPROVE). `reason_codes` has the reasons of all matched rules in evaluation order, each once, and `NONE` only when there is no other. This is in one place, `internal/modules/rule/combine.go`.

## Tech stack

Go 1.26, Gin, Claude API, PostgreSQL 16, Docker Compose.

## AI tools used

- **Google Antigravity** wrote the first version of the modules.
- **Claude** (Claude Code) read the problem statement, wrote the build instructions for Antigravity, reviewed the result, and wrote much of the code: the translation with Claude, PostgreSQL, the error messages, the replay tool, most of the tests, and these documents.
- **Claude Haiku 5.5** is called by the running service to translate the English rules.

## Credits

- [Gin](https://github.com/gin-gonic/gin), HTTP router
- [Anthropic Go SDK](https://github.com/anthropics/anthropic-sdk-go), Claude API client
- [pgx](https://github.com/jackc/pgx), PostgreSQL driver
- [golang.org/x/text](https://pkg.go.dev/golang.org/x/text) and [golang.org/x/sync](https://pkg.go.dev/golang.org/x/sync), Unicode normalization and shared requests
- [Air](https://github.com/air-verse/air), live reload in development
- Docker images: `golang`, `alpine`, `postgres`, `adminer`; `postman/newman` to check the Postman collection
- The problem statement, the rule language and Night 0 are by the organisers of RUET CSE Fest 2K27

The libraries these depend on are listed in [go.mod](go.mod).
