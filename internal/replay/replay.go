// Package replay sends a recorded night to a running service and compares every answer.
package replay

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
)

type waveSpec struct {
	Kind  string  `json:"kind"`
	Order []int64 `json:"order"`
}

type deliverySpec struct {
	Event  map[string]any `json:"event"`
	Wave   string         `json:"wave"`
	Block  *int           `json:"block,omitempty"`
	Status int            `json:"status"`
	Body   map[string]any `json:"body"`
}

type nightFile struct {
	Night      string         `json:"night"`
	Waves      []waveSpec     `json:"waves"`
	Deliveries []deliverySpec `json:"deliveries"`
}

type actualReply struct {
	Status int
	Body   map[string]any
	Raw    string
	Err    error
}

// Run replays the night file at path against baseURL, prints one line per delivery to out,
// and returns an error if any graded field differs.
func Run(baseURL, path string, stagger time.Duration, out io.Writer) error {
	rawFile, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	nf, err := decodeNightFile(rawFile)
	if err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}

	freshSessionID := generateSessionID(nf.Night)
	decideURL := strings.TrimRight(baseURL, "/") + "/decide"
	client := &http.Client{Timeout: 10 * time.Second}

	fmt.Fprintf(out, "Replaying night %s (%d deliveries) against %s [session_id=%s]\n",
		nf.Night, len(nf.Deliveries), decideURL, freshSessionID)

	// Clone and rewrite session_id on every delivery event.
	payloads := make([][]byte, len(nf.Deliveries))
	seqs := make([]int64, len(nf.Deliveries))
	for i, d := range nf.Deliveries {
		evCopy := make(map[string]any, len(d.Event))
		for k, v := range d.Event {
			evCopy[k] = v
		}
		evCopy["session_id"] = freshSessionID
		seqs[i] = extractSeq(evCopy["seq"])
		b, err := json.Marshal(evCopy)
		if err != nil {
			return fmt.Errorf("marshal delivery %d: %w", i, err)
		}
		payloads[i] = b
	}

	replies := make([]actualReply, len(nf.Deliveries))

	// Execute waves in order.
	i := 0
	for i < len(nf.Deliveries) {
		d := nf.Deliveries[i]
		if d.Wave != "ooo" {
			replies[i] = sendEvent(client, decideURL, payloads[i])
			i++
			continue
		}

		// Collect contiguous ooo block with the same block index.
		blockIdx := 0
		if d.Block != nil {
			blockIdx = *d.Block
		}
		j := i + 1
		for j < len(nf.Deliveries) && nf.Deliveries[j].Wave == "ooo" {
			nextBlock := 0
			if nf.Deliveries[j].Block != nil {
				nextBlock = *nf.Deliveries[j].Block
			}
			if nextBlock != blockIdx {
				break
			}
			j++
		}

		// Order indices [i..j-1] according to nf.Waves[blockIdx].Order.
		orderedIndices := orderOOOBlock(i, j, seqs, nf.Waves, blockIdx)

		var wg sync.WaitGroup
		for k, delivIdx := range orderedIndices {
			if k > 0 && stagger > 0 {
				time.Sleep(stagger)
			}
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				replies[idx] = sendEvent(client, decideURL, payloads[idx])
			}(delivIdx)
		}
		wg.Wait()
		i = j
	}

	// Compare every delivery response against expected status and graded fields.
	mismatches := 0
	for idx, d := range nf.Deliveries {
		sq := seqs[idx]
		rep := replies[idx]
		diffs := compareDelivery(d.Status, d.Body, rep)
		if len(diffs) == 0 {
			fmt.Fprintf(out, "  [PASS] delivery #%d (seq=%d, wave=%s): status=%d\n", idx+1, sq, d.Wave, rep.Status)
			continue
		}
		mismatches++
		fmt.Fprintf(out, "  [FAIL] delivery #%d (seq=%d, wave=%s):\n", idx+1, sq, d.Wave)
		for _, diff := range diffs {
			fmt.Fprintf(out, "         - %s\n", diff)
		}
	}

	if mismatches > 0 {
		return fmt.Errorf("%d/%d deliveries mismatched", mismatches, len(nf.Deliveries))
	}
	fmt.Fprintf(out, "SUCCESS: all %d/%d deliveries matched.\n", len(nf.Deliveries), len(nf.Deliveries))
	return nil
}

func decodeNightFile(raw []byte) (*nightFile, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var nf nightFile
	if err := dec.Decode(&nf); err != nil {
		return nil, err
	}
	return &nf, nil
}

func decodeJSONMap(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func generateSessionID(nightName string) string {
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	if nightName == "" {
		nightName = "N"
	}
	return fmt.Sprintf("S-%s-%s", nightName, hex.EncodeToString(rnd[:]))
}

func extractSeq(v any) int64 {
	if num, ok := v.(json.Number); ok {
		if n, err := num.Int64(); err == nil {
			return n
		}
	}
	return 0
}

func orderOOOBlock(start, end int, seqs []int64, waves []waveSpec, blockIdx int) []int {
	used := make([]bool, end-start)
	var ordered []int

	if blockIdx >= 0 && blockIdx < len(waves) {
		for _, wantSeq := range waves[blockIdx].Order {
			for idx := start; idx < end; idx++ {
				if !used[idx-start] && seqs[idx] == wantSeq {
					used[idx-start] = true
					ordered = append(ordered, idx)
					break
				}
			}
		}
	}
	for idx := start; idx < end; idx++ {
		if !used[idx-start] {
			ordered = append(ordered, idx)
		}
	}
	return ordered
}

func sendEvent(client *http.Client, url string, payload []byte) actualReply {
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return actualReply{Err: err}
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return actualReply{Err: err}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return actualReply{Status: resp.StatusCode, Err: err}
	}
	parsed, err := decodeJSONMap(raw)
	if err != nil {
		return actualReply{Status: resp.StatusCode, Raw: string(raw), Err: fmt.Errorf("non-JSON response: %w", err)}
	}
	return actualReply{Status: resp.StatusCode, Body: parsed, Raw: string(raw)}
}

func compareDelivery(wantStatus int, wantBody map[string]any, got actualReply) []string {
	if got.Err != nil {
		return []string{fmt.Sprintf("request error: %v (raw=%q)", got.Err, got.Raw)}
	}
	var diffs []string
	if got.Status != wantStatus {
		diffs = append(diffs, fmt.Sprintf("status: got %d, want %d (body=%s)", got.Status, wantStatus, got.Raw))
	}

	// Error response check (400 / 409 / 422)
	if wantErr, hasErr := wantBody["error"]; hasErr {
		if !valuesEqual(got.Body["error"], wantErr) {
			diffs = append(diffs, fmt.Sprintf("error: got %v, want %v", got.Body["error"], wantErr))
		}
		return diffs
	}

	for _, field := range []string{"decision", "reason_codes", "matched_rules", "actions"} {
		if !valuesEqual(got.Body[field], wantBody[field]) {
			diffs = append(diffs, fmt.Sprintf("%s: got %s, want %s", field, formatVal(got.Body[field]), formatVal(wantBody[field])))
		}
	}

	// balance_after: present on money events, omitted or null on non-money events
	wantBal, wantHasBal := wantBody["balance_after"]
	gotBal, gotHasBal := got.Body["balance_after"]
	if wantHasBal && wantBal != nil {
		if !gotHasBal || !valuesEqual(gotBal, wantBal) {
			diffs = append(diffs, fmt.Sprintf("balance_after: got %s, want %s", formatVal(gotBal), formatVal(wantBal)))
		}
	} else if gotHasBal && gotBal != nil {
		diffs = append(diffs, fmt.Sprintf("balance_after: got %s, want omitted/null", formatVal(gotBal)))
	}

	// facts: compare every key and value when expected has facts
	if wantFactsRaw, hasFacts := wantBody["facts"]; hasFacts && wantFactsRaw != nil {
		wantFacts, _ := wantFactsRaw.(map[string]any)
		gotFacts, ok := got.Body["facts"].(map[string]any)
		if !ok {
			diffs = append(diffs, fmt.Sprintf("facts: got %s, want %s", formatVal(got.Body["facts"]), formatVal(wantFactsRaw)))
		} else {
			diffs = append(diffs, compareFactsMap(gotFacts, wantFacts)...)
		}
	}

	return diffs
}

func compareFactsMap(got, want map[string]any) []string {
	var diffs []string
	keySet := make(map[string]bool, len(got)+len(want))
	for k := range want {
		keySet[k] = true
	}
	for k := range got {
		keySet[k] = true
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		wv, wOK := want[k]
		gv, gOK := got[k]
		if !wOK {
			diffs = append(diffs, fmt.Sprintf("facts[%s]: unexpected extra key with value %s", k, formatVal(gv)))
			continue
		}
		if !gOK {
			diffs = append(diffs, fmt.Sprintf("facts[%s]: missing key (want %s)", k, formatVal(wv)))
			continue
		}
		if !valuesEqual(gv, wv) {
			diffs = append(diffs, fmt.Sprintf("facts[%s]: got %s, want %s", k, formatVal(gv), formatVal(wv)))
		}
	}
	return diffs
}

func valuesEqual(a, b any) bool {
	na := normalizeCompareVal(a)
	nb := normalizeCompareVal(b)
	return reflect.DeepEqual(na, nb)
}

func normalizeCompareVal(v any) any {
	switch val := v.(type) {
	case json.Number:
		if i, err := val.Int64(); err == nil {
			return i
		}
		if f, err := val.Float64(); err == nil {
			return f
		}
		return val.String()
	case []any:
		out := make([]any, len(val))
		for i := range val {
			out[i] = normalizeCompareVal(val[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, child := range val {
			out[k] = normalizeCompareVal(child)
		}
		return out
	default:
		return v
	}
}

func formatVal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}
