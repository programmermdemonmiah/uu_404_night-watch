// Package reference_test checks the service against a second, much simpler implementation of the
// problem statement. The second one shares no code with the service: it works on raw JSON, keeps the
// whole history, and reads the feature definitions from the text of docs/rule_language.txt.
package reference_test

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"
)

type object = map[string]any

// feature is one row of the keyword table, as its sentence says it.
type feature struct {
	kind    string // count, distinct, sum, largest, minutes, value
	field   string
	types   []string
	key     string
	window  int64
	current bool
	filter  func(object) bool
}

var (
	reRow    = regexp.MustCompile(`^ (f\.\S+)\s{2,}(.*)$`)
	reTypes  = regexp.MustCompile(`\(([A-Z_]{4,}(?:, [A-Z_]{4,})*)\)`)
	reKey    = regexp.MustCompile(`of the same [a-z ]+\(([a-z_.]+)\)`)
	reField  = regexp.MustCompile(`event\.([a-z_]+(?:\.[a-z_]+)*)`)
	reWindow = regexp.MustCompile(`in the (\d+|N) minutes before`)
	reFilter = regexp.MustCompile(`whose event\.([a-z_.]+) (equals|is at least|is at most|is missing or null) ?(\w*)`)
	reN      = regexp.MustCompile(`N is ([\d, or]+);`)
	reNumber = regexp.MustCompile(`\d+`)
)

func readFeatures(t *testing.T) map[string]feature {
	t.Helper()
	raw, err := os.ReadFile("../../docs/rule_language.txt")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	name := ""
	for line := range strings.Lines(string(raw)) {
		line = strings.TrimRight(strings.ReplaceAll(line, "\f", ""), "\n ")
		if m := reRow.FindStringSubmatch(line); m != nil {
			name = m[1]
			rows[name] = m[2]
			continue
		}
		if !strings.HasPrefix(line, strings.Repeat(" ", 30)) || name == "" {
			if strings.TrimSpace(line) != "" {
				name = "" // a page header or the end of the table
			}
			continue
		}
		if half, cut := strings.CutSuffix(rows[name], "-"); cut {
			rows[name] = half + strings.TrimSpace(line)
		} else {
			rows[name] += " " + strings.TrimSpace(line)
		}
	}

	out := map[string]feature{}
	for name, text := range rows {
		f := feature{filter: func(object) bool { return true }}
		for prefix, kind := range map[string]string{
			"Number of different": "distinct", "Number of earlier": "count", "Sum of": "sum",
			"Largest": "largest", "Whole minutes": "minutes", "The event.": "value",
		} {
			if strings.HasPrefix(text, prefix) {
				f.kind = kind
			}
		}
		types, key := reTypes.FindStringSubmatch(text), reKey.FindStringSubmatch(text)
		if f.kind == "" || types == nil || key == nil {
			t.Fatalf("cannot read %s: %q", name, text)
		}
		f.types, f.key = strings.Split(types[1], ", "), key[1]
		if f.kind != "count" && f.kind != "minutes" {
			f.field = reField.FindStringSubmatch(text)[1]
		}
		f.current = strings.Contains(text, "The current event also counts")
		if m := reFilter.FindStringSubmatch(text); m != nil {
			f.filter = func(ev object) bool {
				v := at(ev, m[1])
				n, isNumber := v.(int64)
				limit, _ := strconv.ParseInt(m[3], 10, 64)
				switch m[2] {
				case "equals":
					return v == (m[3] == "true")
				case "is at least":
					return isNumber && n >= limit
				case "is at most":
					return isNumber && n <= limit
				default:
					return v == nil
				}
			}
		}
		windows := []string{""}
		if m := reWindow.FindStringSubmatch(text); m != nil {
			windows[0] = m[1]
		}
		if windows[0] == "N" {
			windows = reNumber.FindAllString(reN.FindStringSubmatch(text)[1], -1)
		}
		for _, w := range windows {
			f.window, _ = strconv.ParseInt(w, 10, 64)
			out[strings.Replace(name, "{N}", w, 1)] = f
		}
	}
	if len(out) != 49 {
		t.Fatalf("read %d features from the table, want 49", len(out))
	}
	return out
}

// at reads a dotted path. A missing or null value is nil.
func at(v any, path string) any {
	for part := range strings.SplitSeq(path, ".") {
		m, ok := v.(object)
		if !ok {
			return nil
		}
		v = m[part]
	}
	return v
}

func when(ev object) time.Time {
	ts, err := time.Parse(time.RFC3339, ev["ts"].(string))
	if err != nil {
		panic(err)
	}
	return ts
}

// night is the whole state of the second implementation.
type night struct {
	features map[string]feature
	balance  map[string]int64
	frozen   map[string]bool
	capacity int64
	holds    map[string]int64
	open     map[int64]object // held events that no analyst has decided
	seen     map[int64]object
	fraud    map[string]bool
	history  []object
	rules    object
}

func newNight(features map[string]feature, start object) *night {
	n := &night{
		features: features, balance: map[string]int64{}, frozen: map[string]bool{}, holds: map[string]int64{},
		open: map[int64]object{}, seen: map[int64]object{}, fraud: map[string]bool{},
		capacity: at(start, "config.hold_capacity_per_hour").(int64), rules: at(start, "config.rules").(object),
	}
	for _, a := range at(start, "config.accounts").([]any) {
		n.balance[at(a, "account_id").(string)] = at(a, "balance").(int64)
	}
	return n
}

func (n *night) value(name string, ev object) any {
	if path, ok := strings.CutPrefix(name, "event."); ok {
		return at(ev, path)
	}
	transfer := ev["type"] == "TRANSFER"
	switch name {
	case "account.balance":
		return n.balance[ev["account_id"].(string)]
	case "txn.hour":
		return int64(when(ev).UTC().Add(6 * time.Hour).Hour())
	case "txn.geo_is_home":
		if ev["geo"] == nil {
			return nil
		}
		return ev["geo"] == at(ev, "customer.home_geo")
	case "txn.amount_pct_of_monthly_avg":
		return ev["amount"].(int64) * 100 / max(1, at(ev, "customer.avg_monthly_out").(int64))
	case "counterparty.is_new":
		if transfer {
			return at(ev, "counterparty.first_seen") == nil
		}
	case "counterparty.first_seen_days":
		if first, ok := at(ev, "counterparty.first_seen").(string); ok {
			from, _ := time.Parse(time.DateOnly, first)
			to, _ := time.Parse(time.DateOnly, ev["ts"].(string)[:10])
			return int64(to.Sub(from).Hours()) / 24
		}
	case "counterparty.confirmed_fraud":
		if transfer {
			return n.fraud[at(ev, "counterparty.account_id").(string)]
		}
	case "counterparty.mins_since_beneficiary_add":
		for _, past := range slices.Backward(n.history) {
			if transfer && past["type"] == "BENEFICIARY_ADD" && at(past, "customer.id") == at(ev, "customer.id") &&
				at(past, "beneficiary.account_id") == at(ev, "counterparty.account_id") {
				return int64(when(ev).Sub(when(past)) / time.Minute)
			}
		}
	}
	f, ok := n.features[name]
	if !ok || at(ev, f.key) == nil {
		return nil
	}

	var events []object
	for _, past := range n.history {
		events = append(events, past)
	}
	if f.current {
		events = append(events, ev)
	}
	events = slices.DeleteFunc(events, func(e object) bool {
		old := f.window > 0 && when(ev).Sub(when(e)) > time.Duration(f.window)*time.Minute
		return old || !slices.Contains(f.types, e["type"].(string)) || at(e, f.key) != at(ev, f.key) || !f.filter(e)
	})
	var values []any
	for _, e := range events {
		if v := at(e, f.field); v != nil {
			values = append(values, v)
		}
	}
	switch f.kind {
	case "count":
		return int64(len(events))
	case "distinct":
		set := map[any]bool{}
		for _, v := range values {
			set[v] = true
		}
		return int64(len(set))
	case "sum":
		var sum int64
		for _, v := range values {
			sum += v.(int64)
		}
		return sum
	case "largest":
		if len(values) == 0 {
			return nil
		}
		return slices.MaxFunc(values, func(a, b any) int { return int(a.(int64) - b.(int64)) })
	}
	if len(events) == 0 {
		return nil
	}
	latest := events[len(events)-1]
	if f.kind == "minutes" {
		return int64(when(ev).Sub(when(latest)) / time.Minute)
	}
	return at(latest, f.field)
}

func (n *night) holdsTrue(c, ev object) bool {
	if all, ok := c["all"].([]any); ok {
		return !slices.ContainsFunc(all, func(x any) bool { return !n.holdsTrue(x.(object), ev) })
	}
	if anyOf, ok := c["any"].([]any); ok {
		return slices.ContainsFunc(anyOf, func(x any) bool { return n.holdsTrue(x.(object), ev) })
	}
	if not, ok := c["not"].(object); ok {
		return !n.holdsTrue(not, ev)
	}
	got, want := n.value(c["fact"].(string), ev), c["value"]
	if c["op"] == "is_missing" || got == nil {
		return c["op"] == "is_missing" && got == nil
	}
	kind := func(v any) string {
		switch v.(type) {
		case string:
			return "string"
		case bool:
			return "bool"
		case int64:
			return "number"
		}
		return "other"
	}
	list, isList := want.([]any)
	a, aOK := got.(int64)
	b, bOK := want.(int64)
	switch c["op"] {
	case "eq":
		return kind(got) == kind(want) && got == want
	case "neq":
		return kind(got) == kind(want) && got != want
	case "gt":
		return aOK && bOK && a > b
	case "gte":
		return aOK && bOK && a >= b
	case "lt":
		return aOK && bOK && a < b
	case "lte":
		return aOK && bOK && a <= b
	case "in":
		return isList && slices.Contains(list, got)
	case "not_in":
		return isList && !slices.Contains(list, got)
	case "contains_any":
		s, ok := got.(string)
		fold := func(s string) string { return strings.ToLower(norm.NFC.String(s)) }
		return ok && slices.ContainsFunc(list, func(x any) bool { return strings.Contains(fold(s), fold(x.(string))) })
	}
	panic(c["op"])
}

func factNames(c object, names map[string]bool) {
	if name, ok := c["fact"].(string); ok {
		names[name] = true
	}
	if not, ok := c["not"].(object); ok {
		factNames(not, names)
	}
	for _, group := range []string{"all", "any"} {
		children, _ := c[group].([]any)
		for _, ch := range children {
			factNames(ch.(object), names)
		}
	}
}

// answer processes the next event of the night and returns the expected response.
func (n *night) answer(ev object) object {
	seq := ev["seq"].(int64)
	defer func() { n.history = append(n.history, ev); n.seen[seq] = ev }()
	reply := func(decision string, reasons, matched []any) object {
		out := object{"decision": decision, "reason_codes": reasons, "matched_rules": matched, "actions": []any{}}
		if ev["amount"] != nil {
			out["balance_after"] = n.balance[ev["account_id"].(string)]
		}
		return out
	}
	nothing := []any{}

	switch ev["type"] {
	case "RULES_UPDATE":
		n.rules = ev["rules"].(object)
	case "ANALYST_VERDICT":
		ref := ev["ref_seq"].(int64)
		fraud := ev["verdict"] == "FRAUD"
		if held, ok := n.open[ref]; ok {
			if fraud {
				n.balance[held["account_id"].(string)] += held["amount"].(int64)
			} else if held["rail"] == "INTERNAL" {
				n.balance[at(held, "counterparty.account_id").(string)] += held["amount"].(int64)
			}
			delete(n.open, ref)
		}
		if past := n.seen[ref]; fraud && past != nil && past["type"] == "TRANSFER" {
			n.fraud[at(past, "counterparty.account_id").(string)] = true
		}
	}
	if ev["amount"] == nil {
		return reply("ACK", []any{"NONE"}, nothing)
	}

	account, amount := ev["account_id"].(string), ev["amount"].(int64)
	switch {
	case ev["type"] == "SALARY_CREDIT" || ev["type"] == "REMITTANCE_IN":
		n.balance[account] += amount
		return reply("APPROVE", []any{"NONE"}, nothing)
	case n.frozen[account]:
		return reply("DECLINE", []any{"ACCOUNT_FROZEN"}, nothing)
	case n.balance[account] < amount:
		return reply("DECLINE", []any{"INSUFFICIENT_FUNDS"}, nothing)
	}

	var rules []object
	names := map[string]bool{}
	for _, r := range n.rules["rules"].([]any) {
		if rule := r.(object); rule["enabled"] == true {
			compiled := decode([]byte(rule["text"].(string)))
			compiled["id"], compiled["priority"] = rule["id"], rule["priority"]
			factNames(compiled["when"].(object), names)
			rules = append(rules, compiled)
		}
	}
	sort.Slice(rules, func(i, j int) bool {
		a, b := rules[i], rules[j]
		if a["priority"] != b["priority"] {
			return a["priority"].(int64) < b["priority"].(int64)
		}
		return a["id"].(string) < b["id"].(string)
	})
	facts := object{}
	for name := range names {
		if !strings.HasPrefix(name, "event.") && !strings.HasPrefix(name, "undefined.") {
			facts[name] = n.value(name, ev)
		}
	}

	// How several matched rules make one decision is our reading, see the README.
	matched, reasons, decisions, freeze := []any{}, []any{}, []string{}, false
	for _, r := range rules {
		if !n.holdsTrue(r["when"].(object), ev) {
			continue
		}
		matched = append(matched, r["id"])
		decisions = append(decisions, at(r, "then.decision").(string))
		if reason := at(r, "then.reason"); reason != "NONE" && !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
		freeze = freeze || at(r, "then.decision") == "DECLINE" && at(r, "then.freeze") == true
		if r["stop"] == true {
			break
		}
	}
	if len(matched) == 0 {
		decisions, reasons = []string{at(n.rules, "default.decision").(string)}, []any{at(n.rules, "default.reason")}
	}
	if len(reasons) == 0 {
		reasons = []any{"NONE"}
	}
	decision := "APPROVE"
	for _, d := range []string{"HOLD", "DECLINE"} {
		if slices.Contains(decisions, d) {
			decision = d
		}
	}

	hour := when(ev).UTC().Add(6 * time.Hour).Format("02 15")
	if decision == "HOLD" && n.holds[hour] >= n.capacity {
		decision, reasons = "APPROVE", []any{"HOLD_CAPACITY_EXCEEDED"}
	}
	if decision != "DECLINE" {
		n.balance[account] -= amount
	}
	if decision == "HOLD" {
		n.holds[hour]++
		n.open[seq] = ev
	}
	if decision == "APPROVE" && ev["rail"] == "INTERNAL" {
		n.balance[at(ev, "counterparty.account_id").(string)] += amount
	}
	out := reply(decision, reasons, matched)
	out["facts"] = facts
	if decision == "DECLINE" && freeze {
		n.frozen[account] = true
		out["actions"] = []any{object{"type": "FREEZE", "account_id": account}}
	}
	return out
}

// decode reads a JSON object with whole numbers as int64.
func decode(raw []byte) object {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		panic(err)
	}
	var fix func(any) any
	fix = func(v any) any {
		switch x := v.(type) {
		case json.Number:
			n, err := x.Int64()
			if err != nil {
				panic(err)
			}
			return n
		case object:
			for k := range x {
				x[k] = fix(x[k])
			}
		case []any:
			for i := range x {
				x[i] = fix(x[i])
			}
		}
		return v
	}
	return fix(v).(object)
}
