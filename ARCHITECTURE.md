# How Night Watch works

This follows one event from the HTTP request to the answer.

```
POST /decide
  -> decision    is the JSON valid?                        400
  -> session     whose turn is it? seen before?            409, or wait
       -> compiler   English rules to exact rules          only SESSION_START and RULES_UPDATE
  -> bank        frozen? enough money?
       -> fact       what do the rules need to know?
       -> rule       which rules match?
  -> bank        move the money, keep the answer
  -> answer      (a copy goes to PostgreSQL afterwards)
```

Each box is a folder in `internal/modules`. `internal/di_container` connects them.

## 1. Validation (`decision`)

The fields of every event type are a table in `validation_rules.go`, and one function checks an event against it. Numbers are read as whole 64-bit numbers, never as floats. The order of the checks is fixed: broken JSON, unknown type, missing field, invalid field. An event that fails here leaves no trace, so a valid event with the same `seq` can still come.

## 2. Turn taking (`session`)

Every night has its own state and its own lock. Nights never share anything, also when they use the same account ids.

Inside a night, events are processed strictly by `seq`:

- **The next one** is processed at once, and then every waiting event that follows it.
- **One from the future** waits. If the missing event does not come within `gap_timeout_ms`, the night goes on without it.
- **One that comes after the night went on without it** gets `409 STALE_SEQ`.
- **One we already have** gets the stored answer, byte for byte. If its content differs, it gets `409 PAYLOAD_MISMATCH`. To compare, both are first written in one standard form, so the order of the keys does not matter.

This is why 30 withdrawals at the same moment cannot spend the same money twice: they arrive together but are decided one after the other.

## 3. From English to exact rules (`compiler`)

A rule arrives as a sentence. It becomes a small tree of comparisons, for example `f.mins_since_sim_swap lte 60`.

1. **Claude translates.** The prompt, `translator_prompt.md`, holds the keyword table and the conventions of the desk. Normally each rule is one request, and all rules of a ruleset are sent at the same time. When many nights start together, up to two rules share a request, because the API limits how many requests may run at once.
2. **We check the translation** (`vet.go`). The conventions make many mistakes visible: every number and quoted word of the sentence must be in the translation, "missing or null" must be `is_missing`, and so on. A doubtful translation is asked for again. It counts only when a second request gives the same one, or when time runs out and there is nothing better.
3. **Time is limited.** The grader waits 8 seconds and we stop at 6. A slow request gets a second one beside it. Shortly before the end, or when an answer cannot be read, we also ask for a quick answer without thinking. It is used only if no careful one comes.
4. **The parser is the backup** for a rule that Claude did not translate. If it cannot read the rule either, the answer is `422 COMPILATION_FAILED`.

Claude only translates. It never sees an event and never decides about money. The same rules and events always go through the same exact code.

## 4. The decision (`bank`)

The seven steps of the problem statement, in order: money coming in, frozen account, funds, rules, hold capacity, freeze, apply. The ledger keeps the balances, the open holds, the frozen accounts and how many holds each hour had.

An analyst's verdict closes a hold. FRAUD gives the money back, LEGIT makes the debit final. FRAUD on a transfer also marks its payee for the rest of the night.

## 5. Facts (`fact`) and rules (`rule`)

The 49 features are a table in `registry.go`: what to count, of which event types, with the same what, in which window. One function computes them all from the history of the night. The history holds every processed event, whatever was decided, so a new ruleset also sees what happened before it.

A missing fact makes every comparison false, except `is_missing`. `not` then turns that false into true, as the rule language wants.

## 6. Surviving a restart (`archive`)

Decisions use memory only and never wait for the database. After each answer, the event, the answer and the translated rules go into a queue, and a background worker writes them to PostgreSQL. After a restart the saved events are applied again in order, with the saved rules, so Claude is not asked again.

If the database is down, the service keeps working and tries again later. The last moments before a crash can be lost, because the writing happens after the answer. We chose that over a slower answer to every event.
