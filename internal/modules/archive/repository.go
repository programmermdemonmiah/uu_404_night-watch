package archive

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nightwatch/internal/database"
	"nightwatch/internal/model"
	"nightwatch/internal/modules/rule"
)

// Repository stores processed events in PostgreSQL.
type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Prepare(ctx context.Context) error {
	return database.Migrate(ctx, r.pool)
}

type storedRule struct {
	ID       string          `json:"id"`
	Priority int64           `json:"priority"`
	When     model.Condition `json:"when"`
	Then     model.Outcome   `json:"then"`
	Stop     bool            `json:"stop"`
}

type storedRuleset struct {
	Version string            `json:"version"`
	Default model.RuleDefault `json:"default"`
	Rules   []storedRule      `json:"rules"`
}

func encodeRules(rs *model.CompiledRuleset) ([]byte, error) {
	if rs == nil {
		return nil, nil
	}
	out := storedRuleset{Version: rs.Version, Default: rs.Default, Rules: make([]storedRule, 0, len(rs.Rules))}
	for _, r := range rs.Rules {
		out.Rules = append(out.Rules, storedRule(r))
	}
	return json.Marshal(out)
}

func decodeRules(raw []byte) (*model.CompiledRuleset, error) {
	if raw == nil {
		return nil, nil
	}
	var in storedRuleset
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	rules := make([]model.CompiledRule, 0, len(in.Rules))
	for _, r := range in.Rules {
		rules = append(rules, model.CompiledRule(r))
	}
	return rule.BuildCompiledRuleset(in.Version, in.Default, rules), nil
}

// Save writes a batch in one transaction. Saving the same event again changes nothing.
func (r *Repository) Save(ctx context.Context, events []model.ProcessedEvent) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	batch := &pgx.Batch{}
	touched := make(map[string]bool)
	for _, e := range events {
		rules, err := encodeRules(e.Rules)
		if err != nil {
			return fmt.Errorf("encode rules: %w", err)
		}
		if !touched[e.NightID] {
			touched[e.NightID] = true
			batch.Queue(`INSERT INTO nights (id, session_id) VALUES ($1, $2)
				ON CONFLICT (id) DO UPDATE SET updated_at = now()`, e.NightID, e.SessionID)
		}
		batch.Queue(`INSERT INTO events (night_id, seq, type, payload, status, response, compiled_rules)
			VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (night_id, seq) DO NOTHING`,
			e.NightID, e.Seq, string(e.Type), string(e.Payload), e.Status, string(e.Response), rules)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// LoadRecent returns the newest night of every session_id used after since, each in seq order.
func (r *Repository) LoadRecent(ctx context.Context, since time.Time) ([][]model.ProcessedEvent, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT n.id, n.session_id, e.seq, e.type, e.payload, e.status, e.response, e.compiled_rules
		FROM (SELECT DISTINCT ON (session_id) id, session_id, updated_at
		      FROM nights ORDER BY session_id, created_at DESC) n
		JOIN events e ON e.night_id = n.id
		WHERE n.updated_at > $1
		ORDER BY n.id, e.seq`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nights [][]model.ProcessedEvent
	for rows.Next() {
		var e model.ProcessedEvent
		var typ, payload, response string
		var rules []byte
		if err := rows.Scan(&e.NightID, &e.SessionID, &e.Seq, &typ, &payload, &e.Status, &response, &rules); err != nil {
			return nil, err
		}
		e.Type, e.Payload, e.Response = model.EventType(typ), []byte(payload), []byte(response)
		if e.Rules, err = decodeRules(rules); err != nil {
			return nil, fmt.Errorf("night %s seq %d rules: %w", e.NightID, e.Seq, err)
		}
		if n := len(nights); n > 0 && nights[n-1][0].NightID == e.NightID {
			nights[n-1] = append(nights[n-1], e)
		} else {
			nights = append(nights, []model.ProcessedEvent{e})
		}
	}
	return nights, rows.Err()
}
