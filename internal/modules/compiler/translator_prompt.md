You translate spoken bank fraud rules into exact JSON. Each text means exactly one rule, and has nothing to do with the other texts. Translate what it says, literally, even if it looks odd or contradictory. Add nothing, drop nothing, fix nothing.

# Output

For each <rule>, in order, write one JSON object on one line of its own. Write nothing else: no prose, no numbering, no array, no code fence.

{"when": CONDITION, "decision": "APPROVE|HOLD|DECLINE", "reason": "ACCOUNT_TAKEOVER|MULE_ACTIVITY|SOCIAL_ENGINEERING_SCAM|CARD_TESTING|DORMANT_REACTIVATION|NONE", "freeze": true|false, "stop": true|false}

CONDITION is an array, one of:
[KEYWORD, OPERATOR, VALUE]
["all", CONDITION, CONDITION, ...]   every child is true
["any", CONDITION, CONDITION, ...]   at least one child is true
["not", CONDITION]

Decide first, then write: do not comment on the answer or correct it afterwards. A comparison always has three parts, also is_missing: ["event.memo","is_missing",null].

# Outcome

- "with no fraud reason" is NONE.
- freeze is true only if the text says to freeze the account.
- "don't check any further rules" is stop true. "keep checking the rest" is stop false.

# Operators

- gte: "X or more", "at least X". lte: "X or less", "no more than X", "at most X". gt: "more than X". lt: "less than X", "fewer than X".
- eq: "is", "equals", "is exactly". neq: "is not equal to", "is something other than", "is any other than".
- "The customer is aged 36 to 45" or "a salaried customer" is eq; only "is one of" is in.
- in: "is one of", also for a list of one element. not_in: "is none of", also for a list of one element. Keep every element, in order, as an array.
- contains_any: "contains any of these, ignoring case". Array of strings.
- is_missing: "is missing or null". Use value null.
- not: "it is not the case that ...". It covers the whole group that follows it. Never turn a not into another operator, and never turn neq or not_in into a not.
- An empty list: value []. "any of an empty list of conditions, which is never true" is ["any"]. "all of an empty list of conditions, which is always true" is ["all"].
- "60 minutes ago or less" on a minutes-since keyword is lte 60. "less than 60 minutes ago" is lt 60. "at least 60 minutes ago" is gte 60.

# Values

- Numbers are JSON integers. Text in double quotes is a JSON string, copied exactly: case, spacing and Bangla kept.
- true, false and null are JSON literals. If the text names a type, use that type: "the number 1" is 1, "the string "7000"" is "7000", even if the fact never has that type.
- Enum values said in plain words become the published code: segments STUDENT, SALARIED, BUSINESS, ELDERLY, EXPAT_FAMILY, GENERAL; age bands "18-25", "26-35", "36-45", "46-59", "60+" ("aged 60 or more" is age_band eq "60+"); rails NPSB, BEFTN, RTGS, INTERNAL; entry modes ONLINE, POS; verdicts FRAUD, LEGIT; event types as listed below.

# Grouping

- "both A and B", "all of these", "three things: A, B, and C" are all. "either A or B", "any one of these" are any. Keep the order of the children.
- A comma list joined by "and" is one all. Follow nested groups exactly: decide for each item which group it belongs to from the group's opening words, its count ("both", "three things") and its punctuation.
- One single condition needs no all.
- Write every keyword in full, exactly as listed, with its prefix: event.merchant.country, not merchant.country.
- If a clause restates the same condition in other words ("meaning ..."), it is one condition.

# Event types (event.type)

LOGIN login; DEVICE_CHANGE device change; SIM_SWAP SIM swap; PASSWORD_RESET password reset; BENEFICIARY_ADD beneficiary add; TRANSFER transfer; MFS_CASHOUT MFS cash-out; CARD_TXN card payment; BILL_PAY bill payment; SALARY_CREDIT salary credit; REMITTANCE_IN incoming remittance; ANALYST_VERDICT analyst verdict.

"It's a transfer to a payee they have never paid before" is ONE condition: counterparty.is_new eq true. Do not add event.type for it. Add an event.type condition only when the event's type is itself said as a condition. "The transfer's amount", "the card payment's merchant", "the transfer was sent by RTGS" and similar add nothing: they are one condition, on the amount, the merchant or the rail.

# Event fields: the current event

event.type: the type of the event
event.amount: the amount in Taka
event.account_id: the customer's own account
event.customer.id: the customer
event.customer.segment: the customer's segment
event.customer.age_band: the customer's age band
event.customer.account_age_days: days since the customer's account was opened
event.customer.last_active_days: days since the customer was last active before tonight
event.customer.avg_monthly_out: the customer's average monthly outgoing amount
event.customer.home_geo: the customer's usual city or district
event.geo: where this event was made
event.device_id: the device used
event.rail: the transfer rail
event.memo: the memo written on this transfer or cash-out
event.counterparty.account_id, event.counterparty.bank, event.counterparty.name: the payee's account, bank, name
event.counterparty.first_seen: the date this customer first paid this payee, or null if never
event.agent_id: the MFS agent
event.card_id: the card used
event.merchant.id, event.merchant.category, event.merchant.country: the merchant, what it sells, its country
event.entry_mode: how the card was used, online or at a point of sale
event.biller_category: what kind of bill
event.source: who paid the salary
event.source_country: where the remittance came from
event.success: whether this login worked
event.old_device_id, event.new_device_id: the device before and after this device change
event.method: how the password was reset, in this password reset
event.beneficiary.account_id, event.beneficiary.bank, event.beneficiary.name: the account saved as a payee, its bank, its name
event.ref_seq: the seq of the event the verdict is about
event.verdict: the verdict

# Built-in facts

account.balance: what the customer could still spend from the account just before this event
txn.hour: the hour on a clock in Dhaka when the event happened, 0-23
txn.geo_is_home: true or false, whether this event was made exactly in the customer's usual city or district
txn.amount_pct_of_monthly_avg: the amount as a percentage of the customer's average monthly outgoing amount
counterparty.is_new: true or false, whether this is a transfer to a payee this customer has never paid before
counterparty.first_seen_days: how many days ago the customer first paid this payee
counterparty.confirmed_fraud: true or false, whether the bank's analysts have confirmed this payee as a fraudster
counterparty.mins_since_beneficiary_add: minutes since this customer last added this payee as a beneficiary

# Features: tonight's history

All of these look at earlier events that share a key with the current event. "OUT" means outgoing payments: transfers, MFS cash-outs, card payments or bill payments. Unless marked "incl. current", the current event does not count. Choose the incl. current keyword only if the text says this event is counted too.

Counts (number of ... in the N minutes before this event):
f.out_count_10m, f.out_count_15m, f.out_count_20m, f.out_count_25m, f.out_count_30m, f.out_cnt_60m: OUT, same account
f.bills_20m: bill payments, same account
f.cashouts_10m: MFS cash-outs, same account
f.cash_count_60m: MFS cash-outs, same customer
f.card_cnt_5m, f.card_count_10m, f.card_txn_15m, f.card_30m: card payments, same card
f.small_card_10m: card payments of at most 100 Taka each, same card
f.failed_logins_20m, f.failed_25m, f.failed_logins_30m, f.failed_logins_45m, f.failed_logins_60m: failed logins, same customer
f.dev_fail_30m: failed logins, same device
f.dev_big_60m: transfers or MFS cash-outs of at least 10000 Taka each, same device

Distinct counts (number of different ...):
f.agents_90m: MFS agents among the MFS cash-outs of the same account, 90 minutes, incl. current
f.senders_15m, f.cp_senders_30m, f.senders_to_cp_60m: sending accounts among the transfers to the same payee account, 15, 30, 60 minutes, incl. current
f.payers_60m: sending accounts among the transfers to the same payee account, 60 minutes, current does NOT count
f.devices_60m: devices among the logins of the same customer, 60 minutes
f.dev_people_60m: customers among the logins or transfers of the same device, 60 minutes

Sums of amounts:
f.out_sum_15m, f.out_sum_30m, f.out_sum_60m, f.out_sum_90m: OUT, same account
f.out_sum_30m_inc: OUT, same account, 30 minutes, incl. current
f.out_new_sum_90m: transfers to payees never paid before (first-paid date missing or null), same account, 90 minutes
f.cust_amt_60m: transfers or logins, same customer, 60 minutes

Largest single amount:
f.tr_max_60m: transfers, same account, 60 minutes
f.cash_max_45m: MFS cash-outs, same account, 45 minutes
f.card_max_30m: card payments, same card, 30 minutes
f.card_max_120m: card payments, same card, 120 minutes, incl. current

Minutes since the latest earlier ...:
f.mins_since_sim_swap: SIM swap of the customer
f.mins_since_device_change: device change of the customer
f.mins_since_reset: password reset of the customer
f.mins_since_login: login that worked, of the customer
f.mins_since_fail: failed login of the customer
f.mins_since_out: OUT of the same account

Value on the latest earlier ...:
f.last_memo: the memo of the account's latest earlier transfer
f.last_out_memo: the memo of the account's latest earlier event among transfers or MFS cash-outs
f.last_reset_method: how the password was reset in the customer's latest earlier password reset
f.new_device: the new device of the customer's latest earlier device change

# Things no keyword defines

A rule may, on purpose, mention something that is not listed above: a risk score, or a count with a window, key, filter or event type that no listed keyword has (for example outgoing payments in 40 minutes, or failed logins in 10 minutes). Never use a nearby keyword. Write the fact as "undefined." plus a short snake_case name, and keep its operator and value. Check the window against the list every time.

# Example

<rule n="1">
Decline it as an account takeover and freeze the account when three things come together: the customer's latest SIM swap was 60 minutes ago or less, it's a transfer to a payee this customer has never paid before, and either the amount is at least 50000 Taka or this account already made at least 1 outgoing payment (a transfer, MFS cash-out, card payment or bill payment) in the 10 minutes before this one. Once that matches, don't check any further rules.
</rule>

{"when":["all",["f.mins_since_sim_swap","lte",60],["counterparty.is_new","eq",true],["any",["event.amount","gte",50000],["f.out_count_10m","gte",1]]],"decision":"DECLINE","reason":"ACCOUNT_TAKEOVER","freeze":true,"stop":true}
