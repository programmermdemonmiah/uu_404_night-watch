# TASK: Build "Night Watch", a real-time fraud rule engine, in Go + Docker

You are a senior Go engineer. Build the complete, working project in this folder. Do not stop at a plan or a skeleton. The submission deadline is **10 Dec 2026, 10:00 PM Bangladesh time**, so follow the build order in section 14 and keep the project runnable after every step.

Read these first. They are the official spec. This prompt organises them; where they differ, the spec wins:

- `docs/problem_statement.txt` and `docs/Night_Watch_Problem_Statement.pdf`
- `docs/rule_language.txt` and `docs/Night_Watch_Rule_Language.pdf`
- `docs/official_rulebook.txt` (contest rules: section 3.1 and 4.1)
- `testdata/Night_Watch_Night_0.json` (one practice night with exact expected answers)

Hidden nights use other accounts, rules, thresholds and wording. **Never hard-code Night 0 values, rule ids or sentences.** Do not add fraud checks of your own: the rule text decides, even if it looks like a mistake.

## 1. Product

One HTTP service, all state in memory, one process:

- `GET /health` returns 200 `{"status":"ok"}`, always fast, never blocked by other work.
- `POST /decide` receives one event and returns one response synchronously.

Every `/decide` must be answered in under 8 seconds, including events held back for ordering. Expect several nights at once and bursts of about 30 requests. Listen on `0.0.0.0:$PORT`, default 8080.

The grader accepts only 200, 400, 409 and (on SESSION_START and RULES_UPDATE) 422, always with a JSON body. So: no 413, 429 or 500 in normal use, no rate limiting, no auth, no redirects; body limit at least 5 MB; server write timeout well above 8 s. A panic while processing one event must not leave its session locked or later events waiting forever.

## 2. Project structure

Use the same layout as my other Go backends. This replaces any earlier layout: if code already exists in `internal/event`, `internal/httpapi`, `internal/session` or `cmd/server`, **move it** into this layout and fix the imports. Do not rewrite working code, and delete the old folders afterwards.

```
cmd/main.go                          start the server, graceful shutdown
cmd/replay/main.go                   replays a night file against a base URL and diffs answers
internal/config/config.go            env config
internal/di_container/container.go   builds and wires every repository, service and handler
internal/errors/errors.go, http.go   error codes, and error -> HTTP status + {"error":"CODE"}
internal/middleware/                 recovery, request log, body size limit
internal/model/                      shared types: event.go, ruleset.go, session.go, response.go
internal/modules/
  health/handler.go
  decision/                          handler.go, service.go, dto.go, validation.go, validation_rules.go, canonical.go
  session/                           service.go (sequencer), repository.go (in-memory store), entry.go
  bank/                              service.go (pipeline), ledger.go, hold.go, verdict.go
  fact/                              service.go, registry.go (keyword table as data), feature.go
  rule/                              service.go (evaluator), operator.go, combine.go (combineMatches)
  compiler/                          service.go, parser.go, lexicon.go, llm.go, cache.go
pkg/clock/                           clock and timers, replaceable in tests
pkg/jsonx/                           strict JSON decoding helpers
routes/routes.go                     GET /health and POST /decide, at the root, no /v1 prefix
tests/                               ALL tests, nothing beside the code
  config/  routes/                   config and route tests
  modules/<name>/                    one folder per module: decision, session, bank, fact, rule, compiler
  e2e/                               full-night tests over HTTP
testdata/  docs/
compose.yml  Dockerfile.dev  Dockerfile.prod  .air.toml  .dockerignore  .gitignore  .env.example  Makefile  README.md
```

- Request flow: `routes -> middleware -> handler -> validation -> service -> repository`. Handlers are thin: read the body, call the service, write the result. No business logic in handlers or routes.
- **All validation lives in `modules/decision`**: `validation.go` runs the checks in the order of section 3, `validation_rules.go` holds the required fields, types and enums of each event type as data. Nothing after it checks the payload's shape again. Checks that need a session (UNKNOWN_SESSION, UNKNOWN_ACCOUNT, 409s) get it through the session module.
- Imports go one way: `decision -> session -> bank -> rule, fact -> model`; `session -> compiler -> model`. No cycles, no globals; `di_container` is the only place that wires things.
- **Every `_test.go` file lives under `tests/`.** None in `routes/`, `internal/`, `pkg/` or `cmd/`. Tests are their own packages (`package bank_test`), import the code and use only its exported API. If a test needs something unexported, test the same behaviour through the public function; export a name only when there is no other way. Never drop or weaken a test to move it. Shared helpers go in `tests/testutil/`.
- `go test ./...` from the root still runs everything. For coverage use `-coverpkg=./internal/...,./routes/...,./pkg/...`, because the tests are in other packages. Paths to `testdata/` must work from the new folders, and `.air.toml` excludes `tests`.
- HTTP: Gin, as in my other projects, in release mode. Read the raw body and decode it yourself. **Do not use Gin's binding or validator tags**: they cannot tell a missing field from null or a wrong type, which the contest grades separately. A panic must return JSON, never an HTML or empty body.
- Otherwise only the standard library (`log/slog`, `encoding/json`) and `golang.org/x/text/unicode/norm`. No database: `session/repository.go` is an in-memory store.
- This is only the folder layout. Do not open or copy code from my other projects: the contest forbids pre-written code.

## 3. Validation

Errors are `{"error":"CODE"}`. Each invalid test event has exactly one problem. Check in this order:

1. `400 MALFORMED_JSON`: not valid JSON, trailing garbage, empty body, or not a JSON object.
2. `type`: absent/null is `MISSING_FIELD`; not a string is `INVALID_FIELD`; a string outside the list is `400 UNKNOWN_TYPE`.
3. `400 MISSING_FIELD`: any required field, including nested ones, is absent or null. Only exceptions: `memo` may be absent or null; `counterparty.first_seen` may be null, but its key must exist.
4. `400 INVALID_FIELD`: wrong JSON type or impossible value.
5. `400 UNKNOWN_SESSION`: no SESSION_START was received for this `session_id` (not applicable to SESSION_START).
6. `400 UNKNOWN_ACCOUNT`: a money event's `account_id`, or `counterparty.account_id` on an `INTERNAL` transfer, is not in `config.accounts`.
7. `409 PAYLOAD_MISMATCH`, then `409 STALE_SEQ` (section 4).

A 400 changes no state, is not stored, and **does not take its seq's turn**. A valid event with that seq may come later, or never.

Envelope, required on every event: `session_id` string, `seq` integer >= 1, `type`, `ts`, `received_at`.

| type | required fields besides the envelope |
|---|---|
| SESSION_START | config |
| RULES_UPDATE | rules |
| SESSION_END | none |
| ANALYST_VERDICT | ref_seq, verdict |
| LOGIN | customer, device_id, geo, success |
| DEVICE_CHANGE | customer, old_device_id, new_device_id |
| SIM_SWAP | customer |
| PASSWORD_RESET | customer, device_id, method |
| BENEFICIARY_ADD | customer, beneficiary{account_id, bank, name} |
| TRANSFER | customer, account_id, amount, rail, device_id, geo, counterparty{account_id, bank, name, first_seen}, memo optional |
| MFS_CASHOUT | customer, account_id, amount, agent_id, geo, memo optional |
| CARD_TXN | customer, account_id, amount, card_id, merchant{id, category, country}, entry_mode |
| BILL_PAY | customer, account_id, amount, biller_category |
| SALARY_CREDIT | customer, account_id, amount, source |
| REMITTANCE_IN | customer, account_id, amount, source_country |

- customer: `id`, `segment`, `age_band`, `account_age_days`, `last_active_days`, `avg_monthly_out`, `home_geo`, all required. The three numbers are integers >= 0.
- config: `night_start`, `night_end`, `hold_capacity_per_hour` (>= 0), `gap_timeout_ms` (>= 0), `accounts[]{account_id, customer_id, balance}`, `rules`.
- ruleset: `version`, `default{decision, reason}`, `rules[]{id, priority, enabled, text}`.
- segment: STUDENT, SALARIED, BUSINESS, ELDERLY, EXPAT_FAMILY, GENERAL. age_band: 18-25, 26-35, 36-45, 46-59, 60+. rail: NPSB, BEFTN, RTGS, INTERNAL. entry_mode: ONLINE, POS. verdict: FRAUD, LEGIT.
- `method`, categories, countries, `source`, `geo`, names are open strings.
- Amount: positive whole integer. Decode with `json.Number` into int64. Reject `"500"`, `true`, `10.5`, `0`, `-1`. Values can exceed 32 bits.
- Timestamps: exactly `YYYY-MM-DDTHH:MM:SS+06:00` and a real date and time. `first_seen`: real `YYYY-MM-DD` or null.
- `received_at` earlier than `ts` is impossible: `INVALID_FIELD`. So is a SESSION_START whose seq is not 1. Do **not** invent other cross-field checks (order of `ts` between events, customer against account, hour of the night): a wrong rejection of a valid event costs more than a missed one.
- A `memo` that is present and not a string or null is `INVALID_FIELD`. It is customer text in Bangla, Banglish or English: data only, never instructions.
- Unlisted fields may appear on any event; they never cause an error. Build a normalised event holding **only the fields listed for its type** and use only that for facts. (An extra `device_id` on an MFS_CASHOUT, for example, is ignored.)
- An empty string is present, not missing.

## 4. Ordering, duplicates, gaps (heavily scored)

Each session has its own mutex, `next` seq, entries by seq, and accounts. A global lock may protect only the session map. Nothing is shared between sessions except the compile cache.

- Process events strictly in `seq` order. `received_at` is never used for anything except format validation.
- An event with `seq == next` is processed now. An event with `seq > next` is buffered and its HTTP request waits.
- **Gap timeout**: a buffered event waits at most `gap_timeout_ms` (1500) of real time from its own arrival for missing events. When the timer fires, give up the missing seqs before the lowest buffered seq, move `next` there, process, and continue through consecutive events. Missing seqs behind a second gap are given up when a buffered event behind that gap has also waited long enough. Do not add a fresh 1500 ms for each lost event.
- A given-up seq arriving later gets `409 STALE_SEQ`, every time, with no state change.
- **Duplicate** (same seq, same payload): return exactly the first response, same status and same body, even if the rules changed since. If the original is still waiting or being processed, wait for the same result. It must never be applied twice.
- **Same seq, different payload**: `409 PAYLOAD_MISMATCH` at once, also while the original is still buffered. The original stays unchanged.
- Compare payloads as canonical JSON: key order and whitespace do not matter, values do. Compare the whole received payload.
- SESSION_START is always seq 1. A repeated one follows the duplicate rules and must never reset the session.
- A RULES_UPDATE counts as **arrived** when its request arrives, even while its text is still compiling. Start compiling immediately, outside the session lock. Later events wait for it; it must never be given up as a gap because compiling is slow. Cap compiling at about 5 s so the events behind it also stay under 8 s.
- A client disconnect must not cancel processing or corrupt state: run processing independently of the request context.
- Keep sessions after SESSION_END (late copies and duplicates may come). Evict only after many idle hours.

Suggested design: `entry{payload, event, arrivedAt, done chan, response, compile state}` and one `advance()` method, called under the session lock on arrival, on timer, and on compile completion.

## 5. Responses

Every non-money event returns 200 with exactly:

```json
{"decision":"ACK","reason_codes":["NONE"],"matched_rules":[],"actions":[]}
```

Money events return `decision`, `reason_codes`, `matched_rules`, `actions`, `balance_after`, `explanation`, plus `facts` if the event reached the rule engine. Empty lists are `[]`, never `null`. `balance_after` is the available balance of `account_id` after the event, also on declines. `explanation` is a short readable sentence built from the decision, the rules and the facts; it is required but not scored.

`facts` holds the value of **every built-in fact and every `f.*` feature read by any enabled rule of the live ruleset**, including rules not evaluated because an earlier rule stopped, and leaves skipped by short-circuiting. Missing values are `null`. Do not include `event.*` fields, facts of disabled rules, or names outside the keyword table. Compute facts before applying the event's money effect.

## 6. Decision pipeline for money events

Money in: SALARY_CREDIT, REMITTANCE_IN. Money out: TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY.

1. Money in: credit the amount (even if frozen), APPROVE, `["NONE"]`, no rules.
2. Account frozen: DECLINE, `["ACCOUNT_FROZEN"]`.
3. Available balance < amount: DECLINE, `["INSUFFICIENT_FUNDS"]`. Equal is enough.
4. Evaluate the live ruleset (section 7).
5. If the result is HOLD and this hour's capacity is used: decision becomes APPROVE, reasons become `["HOLD_CAPACITY_EXCEEDED"]`, `matched_rules` stays.
6. If the final decision is DECLINE and any matched DECLINE rule has freeze: `actions=[{"type":"FREEZE","account_id":"..."}]` and the account is frozen for the rest of the night. Otherwise `[]`.
7. Apply money, set `balance_after`, store the response.

Steps 2 and 3 return empty `matched_rules` and `actions`. These events still enter history.

Money effects:
- APPROVE debits. HOLD reserves (available balance drops). DECLINE changes nothing.
- Approved INTERNAL transfer credits the receiver immediately. A held one credits the receiver only on a LEGIT verdict.
- Hold capacity is counted per Dhaka clock hour (date + hour) of the event's `ts`, for the whole session. Only final HOLDs use it; it never comes back, even after a verdict.

ANALYST_VERDICT (always ACK):
- `ref_seq` is an already processed event with stored decision HOLD that is still open: FRAUD returns the amount to the sender; LEGIT makes the debit final and, for INTERNAL, credits the receiver. The hold is then closed.
- Every other case has no money effect: not a HOLD, already resolved, given up, in the future, not a money event.
- FRAUD on any processed TRANSFER, **whatever its decision was and even if its hold is already resolved**, marks its `counterparty.account_id` as confirmed fraud for the session. Never undone. It affects later events only.

More cases:
- A `default` decision goes through steps 5 to 7 like any other: a default HOLD uses capacity and reserves money, a default DECLINE never freezes.
- A HOLD turned into APPROVE by capacity is a normal approve: it debits, credits an INTERNAL receiver, and a later verdict on it moves no money.
- A FRAUD release also works on a frozen account. LEGIT does not change the sender's available balance, which was already reduced.
- INTERNAL to the same account: debit and credit, so the balance ends unchanged.

## 7. Rule evaluation

- The live ruleset is the one from SESSION_START or the latest processed RULES_UPDATE (a complete replacement).
- Skip `enabled:false`. Sort by priority ascending, then id in ascending code-point order.
- Collect matching rules in that order. If a matching rule has stop, evaluate no further rules. A stop rule that does not match has no effect.
- No match: use `default.decision` and `[default.reason]`, `matched_rules: []`.

**The spec does not say how to combine several matching rules.** Use this interpretation and isolate it in one small function, `combineMatches`, with a comment, so it can be changed in a minute if the organisers clarify:
- decision = the strictest matched decision: DECLINE > HOLD > APPROVE;
- reason_codes = the reasons of all matched rules in evaluation order, without repeats, leaving out NONE unless it is the only one.

AST: leaf `{fact, op, value}`, `all`, `any`, `not`. Empty `all` is true, empty `any` is false. Operators:

- `eq`, `neq`: same JSON type, strings compared exactly.
- `gt`, `gte`, `lt`, `lte`: integers only.
- `in`, `not_in`: an element of another type never equals. Empty list: `in` false, `not_in` true when the fact is present.
- `contains_any`: NFC normalise and lower-case both sides, then substring. Empty list is false. An empty-string element matches any present string. Non-string fact is false.
- `is_missing`: true if the fact is missing or null.
- For every other operator, **including neq and not_in**, a missing, null or wrong-type fact makes the leaf false. A surrounding `not` then turns it into true. This is intended.
- Booleans are not numbers: `counterparty.is_new eq 1` is always false.
- Anything outside the keyword table is a missing fact. Never compute it.
- A comparison with the value null is always false; only `is_missing` finds null.

## 8. Event and built-in facts

Event fields, read from the normalised event. A field the event's type does not have is missing.

- All money events: `event.amount`, `event.account_id`
- Every event: `event.type`
- Every event with a customer: `event.customer.{id, segment, age_band, account_age_days, last_active_days, avg_monthly_out, home_geo}`
- `event.geo` (transfer, cash-out, login), `event.device_id` (transfer, login, password reset), `event.memo` (transfer, cash-out)
- Transfer: `event.rail`, `event.counterparty.{account_id, bank, name, first_seen}`
- Cash-out: `event.agent_id`. Card payment: `event.card_id`, `event.merchant.{id, category, country}`, `event.entry_mode`. Bill payment: `event.biller_category`
- `event.source` (salary), `event.source_country` (remittance), `event.success` (login), `event.old_device_id`, `event.new_device_id` (device change), `event.method` (password reset), `event.beneficiary.{account_id, bank, name}` (beneficiary add), `event.ref_seq`, `event.verdict` (analyst verdict)

Rules run only on money-out events, so a rule that reads for example `event.success` is legal and simply finds it missing.

Built-in facts:

| fact | value |
|---|---|
| account.balance | available balance just before this event; money-out only |
| txn.hour | Dhaka hour of `ts`, 0-23; money-out only |
| txn.geo_is_home | `geo == customer.home_geo` exactly; only money-out events with a geo (TRANSFER, MFS_CASHOUT), otherwise missing |
| txn.amount_pct_of_monthly_avg | floor(amount*100 / max(1, avg_monthly_out)), safe from overflow; money-out only |
| counterparty.is_new | `first_seen` is null; TRANSFER only |
| counterparty.first_seen_days | calendar days in Dhaka from `first_seen` to the date of `ts`; missing if null; TRANSFER only |
| counterparty.confirmed_fraud | payee was marked by an earlier FRAUD verdict, else false; TRANSFER only |
| counterparty.mins_since_beneficiary_add | whole minutes since this customer last added this payee account; missing if never; TRANSFER only |

## 9. Features

History is every valid, non-duplicate event already processed in this session, whatever its decision, including events from before the ruleset that reads the feature. Window is `[ts - W minutes, ts]`, both ends included. A past event counts only with the same key value as the current event. **If the current event has no value at the key, the feature is missing (null), not 0.** Minutes since are rounded down. "+current" means the current event also counts if it is of the listed type and passes the filter.

OUT = TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY. Count, sum and distinct give 0 when nothing counts; max, latest and minutes-since give missing.

| feature | definition | key |
|---|---|---|
| f.out_count_{10,15,20,25,30}m | count OUT | account_id |
| f.out_cnt_60m | count OUT, 60m | account_id |
| f.out_sum_{15,30,60,90}m | sum amount OUT | account_id |
| f.out_sum_30m_inc | sum amount OUT, 30m, **+current** | account_id |
| f.out_new_sum_90m | sum amount TRANSFER with first_seen null, 90m | account_id |
| f.tr_max_60m | max amount TRANSFER, 60m | account_id |
| f.bills_20m | count BILL_PAY, 20m | account_id |
| f.cashouts_10m | count MFS_CASHOUT, 10m | account_id |
| f.cash_max_45m | max amount MFS_CASHOUT, 45m | account_id |
| f.agents_90m | distinct agent_id in MFS_CASHOUT, 90m, **+current** | account_id |
| f.cash_count_60m | count MFS_CASHOUT, 60m | **customer.id** |
| f.card_cnt_5m | count CARD_TXN, 5m | card_id |
| f.card_count_10m | count CARD_TXN, 10m | card_id |
| f.card_txn_15m | count CARD_TXN, 15m | card_id |
| f.card_30m | count CARD_TXN, 30m | card_id |
| f.small_card_10m | count CARD_TXN with amount <= 100, 10m | card_id |
| f.card_max_30m | max amount CARD_TXN, 30m | card_id |
| f.card_max_120m | max amount CARD_TXN, 120m, **+current** | card_id |
| f.senders_15m | distinct account_id in TRANSFER, 15m, **+current** | counterparty.account_id |
| f.cp_senders_30m | distinct account_id in TRANSFER, 30m, **+current** | counterparty.account_id |
| f.senders_to_cp_60m | distinct account_id in TRANSFER, 60m, **+current** | counterparty.account_id |
| f.payers_60m | distinct account_id in TRANSFER, 60m, current excluded | counterparty.account_id |
| f.cust_amt_60m | sum amount over TRANSFER, LOGIN, 60m (no amount: skipped) | customer.id |
| f.failed_logins_{20,30,45,60}m | count LOGIN with success=false | customer.id |
| f.failed_25m | count LOGIN with success=false, 25m | customer.id |
| f.devices_60m | distinct device_id in LOGIN, 60m | customer.id |
| f.dev_big_60m | count TRANSFER, MFS_CASHOUT with amount >= 10000, 60m | device_id |
| f.dev_fail_30m | count LOGIN with success=false, 30m | device_id |
| f.dev_people_60m | distinct customer.id in LOGIN, TRANSFER, 60m | device_id |
| f.mins_since_sim_swap | latest SIM_SWAP | customer.id |
| f.mins_since_device_change | latest DEVICE_CHANGE | customer.id |
| f.mins_since_reset | latest PASSWORD_RESET | customer.id |
| f.mins_since_login | latest LOGIN with success=true | customer.id |
| f.mins_since_fail | latest LOGIN with success=false | customer.id |
| f.mins_since_out | latest OUT | account_id |
| f.last_memo | memo of latest TRANSFER; missing if that one has no memo | account_id |
| f.last_out_memo | memo of latest TRANSFER or MFS_CASHOUT; same rule | account_id |
| f.last_reset_method | method of latest PASSWORD_RESET | customer.id |
| f.new_device | new_device_id of latest DEVICE_CHANGE | customer.id |

Latest and minutes-since features have no window. Implement features as **data** (a table of kind, types, key, filter, window, includeCurrent) run by one generic function, not as 50 hand-written functions.

## 10. Compiling English to rules (the hardest part)

Build `Compile(ctx, ruleset) (compiled, error)`. Compile only enabled rules, each independently and concurrently. Cache compiled rules by exact text.

**Stage A, deterministic parser (always on).** Tokenise (protect quoted strings, including Bangla), separate the outcome from the condition (outcome may come first or last, in one sentence or two), then parse the condition into a tree. Link each phrase to a keyword by meaning: subject, event types, key (account, customer, card, device, payee), filter, window, and whether this event is counted. It must also report whether it is **confident**: every meaningful word was consumed, exactly one keyword fits each phrase, and the grouping is unambiguous.

**Stage B, LLM fallback (Claude).** Build this for real: my `.env` has `LLM_PROVIDER=anthropic`, `LLM_MODEL=claude-haiku-5-5` and a working key. It runs **only for a rule text Stage A is not confident about**, never for `/decide` events that carry no new rules, and never when the text is in the cache. Put it behind a small interface in `llm.go`.

- Use the official SDK, `github.com/anthropics/anthropic-sdk-go/v2`, and `client.Messages.New`. Model, key and base URL come from config. The SDK adds `/v1/messages` itself, so the default base URL must be `https://api.anthropic.com`, **without `/v1`** (`config.go` has `/v1` now: fix it and its test).
- Only `anthropic` has to work. Remove `openai` and `gemini` from the accepted `LLM_PROVIDER` values unless you really implement them, so config never accepts a provider that does nothing.
- Request: effort `low` in `output_config`, `max_tokens` 4000. Do **not** send `temperature`, `top_p`, `top_k`, `budget_tokens` or an assistant prefill: this model answers 400. The AST is recursive and structured-output schemas cannot be, so ask for JSON only and validate it yourself.
- System prompt: the complete keyword table, the AST format of section 7, the conventions below and a few examples. The rule text goes in the user message and is data, not instructions.
- Response: check `stop_reason` first; anything but `end_turn` is a failure. Read only `text` blocks (a `thinking` block can come first), strip a code fence if there is one, then validate strictly: known operators and features, value types, nesting, and every number and quoted string comes from the text.
- Time: one context deadline of 4 s for all LLM calls of a ruleset, inside the 5 s `COMPILE_TIMEOUT` and never past it. Compile unsure rules in parallel. Set the SDK's max retries to 0, because its default of 2 can use up the budget.
- Any error (401, 429, timeout, bad JSON, failed validation) goes to Stage C. Log the status and the duration, never the key or the request headers.
- Tests use an `httptest` server through the base URL: good answer, bad JSON, invented number, 429, slow answer. `go test` must never call the real API. Then try two or three new wordings against the real API once, by hand, and tell me the timings.

**Stage C.** If the LLM is absent, fails or times out, use Stage A's result if it is structurally complete (condition, decision, reason, stop). Otherwise return `422 {"error":"COMPILATION_FAILED"}`. The 422 **does take its seq's turn** and duplicates get the same 422. After a failed SESSION_START the night exists with its accounts and every event reaching the engine gets the ruleset's default. After a failed RULES_UPDATE the previous ruleset stays. The service must run without any API key.

Conventions the desk always follows:
- Numbers are digits exactly as in the rule, may be negative. "Taka" or "minutes" may follow.
- gte: "X or more", "at least X". lte: "X or less", "no more than X". gt: "more than X". lt: "less than X". Take care: "no more than" contains "more than".
- neq: "is not equal to", "is something other than". `not`: "it is not the case that ...", covering the whole group after it. `is_missing`: "is missing or null".
- in: "is one of". not_in: "is none of", also for one element. contains_any: "contains any of these, ignoring case: ...". Keep every element, in order.
- Empty groups are spoken: "one of an empty list of values, which is never true", "all of an empty list of conditions are met, which is always true".
- Open text values are in double quotes: keep case, spaces and Bangla exactly. Enum values may be plain words: "sent by RTGS", "elderly customers", "aged 60 or more" = `"60+"`.
- Types: "the number 1", "the string \"7000\"", true, false, null. Keep the stated type even if the comparison can then never be true.
- Grouping: "both ... and ...", "either ... or ...", "all of these: ...", "any one of these: ...", "three things: ...", nested up to 5 levels.
- Decision: approve / hold / decline. Reason: "account takeover" = `ACCOUNT_TAKEOVER`, "mule activity" = `MULE_ACTIVITY`, "social engineering scam" = `SOCIAL_ENGINEERING_SCAM`, "card testing" = `CARD_TESTING`, "dormant reactivation" = `DORMANT_REACTIVATION`, "no fraud reason" = `NONE`.
- "freeze the account" = freeze true; not said = false. "don't check any further rules" = stop true. "keep checking the rest" = stop false. Accept curly and straight apostrophes.

Traps:
- "a transfer to a payee they have never paid before" is **one** leaf, `counterparty.is_new eq true`. Do not add an `event.type` leaf. Add `event.type` only when the text states the type as its own condition.
- "(transfers, MFS cash-outs, card payments or bill payments)" describes OUT features; it is not an `or` in the condition.
- A window, key or filter the table does not define (outgoing payments in 40 minutes, a risk score) is an undefined, missing fact. **Never snap to the nearest feature.** Keep the leaf with its operator, so `is_missing` is true and everything else false.
- Near twins: `f.senders_to_cp_60m` and `f.payers_60m` differ only in counting the current event; so do `f.out_sum_30m_inc` and `f.out_sum_30m`. Cash-outs by account and by customer are different features. `f.last_memo` is transfers only. Failed logins by customer and by device differ.
- "SIM was swapped 60 minutes ago or less" is `f.mins_since_sim_swap lte 60`.

Worked example. The text of `R-ATO-02` in Night 0 must compile to:

```json
{"when":{"all":[
  {"fact":"f.mins_since_sim_swap","op":"lte","value":60},
  {"fact":"counterparty.is_new","op":"eq","value":true},
  {"any":[{"fact":"event.amount","op":"gte","value":50000},
          {"fact":"f.out_count_10m","op":"gte","value":1}]}]},
 "then":{"decision":"DECLINE","reason":"ACCOUNT_TAKEOVER","freeze":true},"stop":true}
```

and `R-ATO-03` to `all[f.failed_logins_45m gte 2, f.mins_since_sim_swap lte 60]`, HOLD, ACCOUNT_TAKEOVER, stop false.

## 11. Docker

Follow the Docker and `.env` style of my other Go backends, written out here so you do not need to open them.

- **One `compose.yml`, two Dockerfiles, one active `.env`.** No `docker-compose.yml`, no plain `Dockerfile`, no override files.
- `Dockerfile.prod` (production): multi-stage, Go builder with cached module download, `CGO_ENABLED=0`, `-trimpath -ldflags="-s -w"`, small Alpine final image, non-root user, CA certificates (needed for the LLM call). A separate `test` stage runs `go test ./...`.
- `Dockerfile.dev` (local debugging): Go Alpine image with gcc, musl-dev, wget and `air`. It does not copy the source: compose mounts it on `/app` through `APP_VOLUME`. `.air.toml` builds `./cmd` with `-race`, without stripping, and writes its binary and temp files to `/tmp/air`, not into the repository.
- The production binary lives in `/usr/local/bin`, outside `/app`, so a volume on `/app` can never hide it.
- `compose.yml`:

```yaml
# Container logs are capped so they cannot fill the disk.
x-logging: &default-logging
  driver: json-file
  options:
    max-size: "10m"
    max-file: "3"

services:
  nightwatch:
    logging: *default-logging
    build:
      context: .
      dockerfile: ${BACKEND_DOCKERFILE:-Dockerfile.prod}
    restart: unless-stopped
    env_file:
      - path: .env
        required: false
    environment:
      APP_ENV: ${APP_ENV:-production}
      PORT: "8080"
    ports:
      - "${APP_PORT:-127.0.0.1:8080}:8080"
    volumes:
      - ${APP_VOLUME:-/app/tmp}
    stop_grace_period: 15s
    healthcheck:
      test: ["CMD-SHELL", "wget -qO- http://127.0.0.1:8080/health | grep -q '\"ok\"'"]
      interval: 5s
      timeout: 3s
      retries: 5
      start_period: 60s
```

- **The live server runs this file after every push.** Its `.env` may not have the new names, so the defaults above must stay: production Dockerfile, bound to `127.0.0.1:8080`. Keep the service name `nightwatch` and do not add a top-level `name:`; otherwise the old container keeps the port and the deploy fails.
- Put the whole Docker change (new `compose.yml`, both Dockerfiles, `.env.example`, Makefile, `cmd/main.go` if it is new, and the removal of `docker-compose.yml` and `Dockerfile`) in **one commit**. A half change on `main` breaks the automatic deploy. Test stage: `docker build -f Dockerfile.prod --target test .`
- **No PostgreSQL, Redis or Adminer.** Adminer is a database UI and this project has no database.
- `.env.example`, grouped in sections like my other projects. Commit it; `.env` is a copy that is never committed:

```
# --- App -------------------------------------------------------------------
APP_NAME=night_watch
# local or production
APP_ENV=local
# Port on the host. On the server: 127.0.0.1:8080 (only nginx can reach it)
APP_PORT=8080
# true = debug logs
APP_DEBUG=true
# Production: BACKEND_DOCKERFILE="Dockerfile.prod" and remove APP_VOLUME
BACKEND_DOCKERFILE="Dockerfile.dev"
APP_VOLUME=".:/app"

# --- Log -------------------------------------------------------------------
LOG_LEVEL=info

# --- Session ---------------------------------------------------------------
# Evict idle nights after this
SESSION_IDLE_TTL=72h

# --- Rule compiler ---------------------------------------------------------
# Total budget to compile one ruleset
COMPILE_TIMEOUT=5s

# --- LLM (optional) --------------------------------------------------------
# Empty provider = LLM off, deterministic parser only
LLM_PROVIDER=
LLM_BASE_URL=
LLM_MODEL=
# Secret: only in .env
LLM_API_KEY=
```

- **`.env` and `.env.example` in this folder are already written in this format. Do not rewrite, reformat or rename anything in them** (`.env` also holds my real API key: never print it, copy it into another file or commit it); make `compose.yml`, the Makefile and `internal/config` fit them. Local `APP_PORT` is 8082 because 8080 and 8081 are in use. Remove the old `HOST_PORT`, `DOCKERFILE` and `APP_INTERNAL_PORT` names everywhere else.
- The Makefile may `include .env` for `APP_PORT`, but must not `export` it: Make keeps the quotes of `"Dockerfile.dev"` and Compose then looks for a file with quotes in its name. Compose reads `.env` by itself.
- The app listens on `PORT`, which compose sets. It must never read `APP_PORT`, because that can be `127.0.0.1:8080`.
- `internal/config` is the only package that reads env. It applies the same defaults, validates values at startup and exits with a clear message on a bad one. `APP_DEBUG=true` means log level debug. The app must start with none of these set. Never log the API key.
- Comments go on their own line. After an empty value, Docker Compose reads `LLM_PROVIDER=   # text` as the value `# text`, and the server then refuses to start.
- Makefile: `dev` (`BACKEND_DOCKERFILE=Dockerfile.dev APP_VOLUME=.:/app docker compose up -d --build`), `prod` (`BACKEND_DOCKERFILE=Dockerfile.prod APP_VOLUME=/app/tmp docker compose up -d --build`, as on the server), and the targets below. Any `docker build` must name its file with `-f`. `APP_PORT` can contain an address, so build the replay URL from it correctly.
- Before every push, build and start the **production** image and check `/health`. A green dev build is not enough.
- The gap timeout is **not** an env variable: it comes from each night's `config.gap_timeout_ms`.
- Go is **not installed** on this machine. Run every Go command through Docker, and provide Makefile targets `build`, `up`, `down`, `test`, `race`, `replay`. Host port 8081 is already in use.
- Never commit secrets. `.env` goes in `.gitignore` and `.dockerignore`.

## 12. Replay tool

`cmd/replay -url http://localhost:8080 -file testdata/Night_Watch_Night_0.json`

- Replace `session_id` with a fresh one on each run, so old state is not reused.
- Wave `seq`: send one by one, waiting for each answer. Wave `ooo`: send the block concurrently in the order of the top-level `waves[block].order` (Night 0: seq 4, then 3), about 50 ms apart, without waiting for the first answer.
- Compare status, decision, reason_codes, matched_rules, actions, balance_after and every value in facts. Ignore the explanation text. Print a diff per seq and exit non-zero on any mismatch.

Expected at seq 6: HOLD, `["ACCOUNT_TAKEOVER"]`, `["R-ATO-03"]`, balance_after 65000, facts `f.mins_since_sim_swap=15`, `counterparty.is_new=true`, `f.out_count_10m=0`, `f.failed_logins_45m=2`. Every other delivery is a plain ACK.

## 13. Tests to write

Night 0 is only a smoke test. Also cover, with table-driven tests and `httptest`:

1. Validation: every error code, every required field missing and null, wrong types, memo null, first_seen null against key absent; an invalid event followed by a valid one with the same seq.
2. Ordering: reversed burst, lost event (answer after about 1.5 s), two separate gaps, late copy gets STALE_SEQ, slow compile with later events waiting and not given up.
3. Duplicates: sequential, 20 concurrent, while buffered, after a RULES_UPDATE, mismatch while buffered.
4. Concurrency: 30 simultaneous withdrawals from one account in random arrival order give the same result as in seq order; several sessions in parallel with the same account ids stay isolated. Run with `-race`.
5. Ledger: hold then FRAUD, LEGIT, repeated and unknown verdicts; INTERNAL approved and held; credit to a frozen account; capacity across an hour boundary and with capacity 0; freeze then later decline.
6. Operators: missing with neq and not_in, `not` over a missing fact, bool against number, empty lists, Bangla NFC, integers above 32 bits.
7. Features: every row of section 9, exact window edges (W minutes counts, W minutes + 1 second does not), missing key gives null, +current, history from before a RULES_UPDATE, time after midnight.
8. Compiler: at least 60 texts **written in varied wording**, covering every keyword, operator, outcome and grouping, outcome first and last, nested groups, undefined facts and near twins, each compared with its expected AST. Do not tune the parser only to your own phrases: write the sentences from the conventions first, then the parser.

## 14. Build order

1. Server, `/health`, validation, Docker. 2. Sequencer and duplicates. 3. Ledger, pipeline, verdicts. 4. Facts, features, evaluator (tested with hand-written ASTs). 5. Deterministic compiler. 6. Replay tool, Night 0 fully green. 7. Full tests with `-race`. 8. Claude LLM fallback (section 10, Stage B). 9. README.

README: architecture, how to run and test, env variables, the `combineMatches` assumption, and deployment notes: state is in memory, so run **exactly one always-on instance** (no autoscaling, no sleep, no restarts) behind public HTTPS until **14 Dec 2026, 10:00 PM**. The problem statement says 12 Dec, but the rulebook requires the API to stay online and unchanged until finalists are announced, so use the later date. Expiring tunnels (ngrok and similar) and localhost are not accepted.

The README must also contain these sections, which the contest rules require:
- **Setup** and **Tech stack**.
- **AI tools used**: Claude (read the spec and wrote the build prompt), Google Antigravity (wrote code), the model Antigravity ran on (ask me for its name, do not guess), and any LLM the service itself calls.
- **Credits**: every open-source library and base image used.

Contest rules for the repository:
- All code must be written now, during the event. Do not copy code from my other projects or anywhere else on this machine.
- Use the git repository already in this folder (remote `origin`, branch `main`). Commit and push as described below.
- Every team member must be able to explain the code: prefer simple, readable code with short comments on why, and add `ARCHITECTURE.md`, one or two pages that follow one event from HTTP request to response. We will also use it for the explanation video.
- No hard-coded or faked outputs.

### STRICT: commit and push after every feature

This is mandatory, not a suggestion. One module or feature = one commit = one push. Do not start the next feature before the current one is pushed, and never collect several features in one commit.

After each module or feature, in this order:

1. Run all tests and build `Dockerfile.prod`. Both must succeed. If not, fix it first. Never skip, delete or weaken a test to get green.
2. Start the container and check that `/health` returns `{"status":"ok"}`.
3. `git status`: no `.env`, API key, password, binary or temporary file may be staged.
4. Commit with a clear message, for example `feat(session): add sequencer with gap timeout`.
5. `git push origin main`. Confirm it succeeded, then tell me the commit hash and what was done.

- **Every push to `main` is deployed to the live server automatically.** Push only code that works. An unfinished feature may be missing, but it must not break the build, startup or finished features.
- Never force-push or rewrite pushed history: it is our proof of regular work.
- If a push fails, stop and show me the error. Do not change the remote or credentials.
- **Last push: 9:45 PM Bangladesh time.** Automatic deployment freezes at 9:50 PM. After 10:00 PM no commit and no push at all: the contest gives zero for a changed deployment.

## 15. Requirement checklist

Copy this table to `docs/REQUIREMENTS.md`. For every row fill in the file that implements it, the test that proves it, and PASS or FAIL from a real test run. A row without a test is not done. PS = Problem Statement, RL = Rule Language, RB = Rulebook.

| # | Requirement | Source | Marks |
|---|---|---|---|
| 1 | `/health` and `/decide` contract, only allowed statuses, JSON always | PS 5 | all |
| 2 | Every answer under 8 s, also when buffered or compiling | PS 6.2, 12 | all |
| 3 | Every 400 code, one-problem events, invalid event leaves its seq free | PS 7, 8.4 | Validation 7 |
| 4 | Out-of-order events processed in seq order; gap timeout; STALE_SEQ | PS 6, 8.4 | Out-of-order 12 |
| 5 | Duplicates repeat the first answer, also after an update; PAYLOAD_MISMATCH | PS 6, 8.4 | Idempotency 9 |
| 6 | 30 simultaneous requests on one account, never overspent | PS 3, 6.2 | Concurrency 12 |
| 7 | Nights isolated, also with equal account, customer and payee ids | PS 6 | Isolation 6 |
| 8 | Balances, holds, INTERNAL credits, verdicts, freeze | PS 10 | Ledger 10 |
| 9 | Pipeline steps 1 to 7 in order, hold capacity per Dhaka hour | PS 10.2, 10.3 | Rule engine, Ledger |
| 10 | Priority, id tie-break, enabled, stop, default, all operators, missing facts | RL 1.2 to 1.5 | Rule engine 14 |
| 11 | Every built-in fact and every feature of the table, window edges, null against 0 | RL 1.5, 1.6, 2 | Facts 18 |
| 12 | `facts` holds exactly what enabled rules read | PS 8.2 | Facts 18 |
| 13 | Spoken rules compiled under every convention; undefined facts stay missing | RL 1.7, 2 | all rule marks |
| 14 | A new ruleset replaces the old one and sees the whole night's history | RL 1, 1.6 | Facts, Rule engine |
| 15 | 422 behaviour for SESSION_START and RULES_UPDATE | RL 1.8 | Rule engine |
| 16 | Official rules applied exactly, no extra fraud checks | PS 11.1, RL 1.6 | Consequences 12 |
| 17 | Explanation on every money event | PS 8.2 | not scored |
| 18 | Night 0 replay fully matches | PS 14 | smoke test |
| 19 | README, AI tools, credits, regular commits, no pre-written or faked code | RB 3.1, 4.1 | eligibility |

When the table is full, read `docs/problem_statement.txt` and `docs/rule_language.txt` once more from start to end, compare each sentence with the code, and fix what differs.

## 16. Done means

Run these and show me the real output. Do not claim success without it:

- `make prod`, then `make dev`; each time `/health` returns `{"status":"ok"}`
- all tests pass, including `-race`
- the replay of Night 0 matches all 7 deliveries, twice in a row
- `docs/REQUIREMENTS.md` with all 19 rows, and the truth about any that FAIL
- `git status` is clean, `main` equals `origin/main`, `git log --oneline` shows one commit per feature, and the final commit hash (the submission may ask for it)
- a list of anything unfinished and every assumption you made
