# Requirements and where they are covered

PS = Problem Statement, RL = Rule Language, RB = Rulebook. Code is under `internal/modules` and tests under `tests`, unless another path is given. Results are from 10 December 2026.

| # | Requirement | Source | Code | Proof | Result |
|---|---|---|---|---|---|
| 1 | `/health` and `/decide`, only the allowed statuses, always JSON | PS 5 | `routes/`, `decision/handler.go` | `routes/routes_test.go`, Postman collection on the live server | PASS |
| 2 | Every answer within 8 seconds | PS 6.2, 12 | `compiler/llm.go`, `session/service.go` | Measured by hand, see below | PASS, see limits |
| 3 | Every 400 code, an invalid event leaves its seq free | PS 7, 8.4 | `decision/validation.go` | `reference/validation_test.go`, `reference/random_nights_test.go` | PASS |
| 4 | Processing in seq order, gap timeout, STALE_SEQ | PS 6, 8.4 | `session/service.go` | `reference/random_nights_test.go`, `modules/session` | PASS |
| 5 | Duplicates get the first answer, PAYLOAD_MISMATCH | PS 6, 8.4 | `session/service.go`, `decision/canonical.go` | `reference/random_nights_test.go`, `modules/session`, `routes/routes_test.go` | PASS |
| 6 | 30 requests at once never overspend | PS 3, 6.2 | `session/service.go` | `reference/random_nights_test.go`, also with the race detector | PASS |
| 7 | Nights are isolated, also with equal ids | PS 6 | `session/repository.go` | `reference/random_nights_test.go` | PASS |
| 8 | Balances, holds, INTERNAL credits, verdicts, freeze | PS 10 | `bank/` | `reference/random_nights_test.go`, `modules/bank` | PASS |
| 9 | Pipeline order, hold capacity per Dhaka hour | PS 10.2, 10.3 | `bank/service.go`, `bank/hold.go` | `reference/random_nights_test.go` | PASS |
| 10 | Priority, id order, enabled, stop, default, all operators, missing facts | RL 1.2 to 1.5 | `rule/` | `reference/random_nights_test.go`, `modules/rule` | PASS, with one assumption |
| 11 | All built-in facts and all 49 features | RL 1.5, 1.6, 2 | `fact/` | `reference/random_nights_test.go`, which reads the table from the document | PASS |
| 12 | `facts` has exactly what the enabled rules read | PS 8.2 | `rule/service.go` | `reference/random_nights_test.go` | PASS |
| 13 | English rules are understood | RL 1.7, 2 | `compiler/` | Measured by hand, see below; `modules/compiler` | 198 of 200 |
| 14 | A new ruleset replaces the old one and sees the whole history | RL 1, 1.6 | `bank/service.go`, `fact/feature.go` | `reference/random_nights_test.go` | PASS |
| 15 | What happens after a 422 | RL 1.8 | `bank/service.go` | `reference/failed_ruleset_test.go` | PASS |
| 16 | The official rules exactly, no extra fraud checks | PS 11.1, RL 1.6 | `bank/service.go` | `reference/random_nights_test.go` | PASS |
| 17 | An explanation on every money event | PS 8.2 | `bank/service.go` | `reference/random_nights_test.go` | PASS |
| 18 | Night 0 | PS 14 | `internal/replay` | `e2e/night0_test.go`, `make replay` | PASS, 7 of 7 |
| 19 | README, AI tools, credits, regular commits | RB 3.1, 4.1 | `README.md` | `git log` | Done |

## Measured by hand

These call the real Claude API, so they are not part of `make test`.

- **Understanding rules (13).** 200 rules in free wording, written by a language model from known exact rules, so that the right translation is known. 198 were translated exactly. Of the other two, one text can be read in two ways, and the other says the same condition twice and was translated once, which decides the same. We looked at the mistakes of earlier versions on these same rules while improving the translator, so expect a somewhat lower number on new rules. In this test each rule had up to 30 seconds. On the server a ruleset has 6, and a few answers took longer than that.
- **Time (2).** 22 nights on the live server, started in groups of 5 and 12 with 5 or 12 new rules each: all compiled, the slowest in 5.98 seconds. Events without rules to translate take a few milliseconds.

## Known limits

- How several matched rules make one decision is not in the documents. Our reading is in the README.
- When Claude cannot be reached, the parser alone understands only simple wordings. In an early test it got 18 of 80 free wordings right.
- Under heavy load a rule can get the quick translation without thinking. That one is less exact: 107 of 120 in an early test, before we checked translations against the text.
