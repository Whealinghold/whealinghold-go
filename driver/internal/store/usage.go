package store

import (
	"context"
	"time"
)

// Usage is one alias's LLM totals for one UTC day.
type Usage struct{ Calls, Prompt, Completion int64 }

// AddUsage adds u to the totals of (day, alias) in driver_llm_usage. Adding, not
// replacing, keeps the totals right if two driver processes share the database.
func (s *SQL) AddUsage(ctx context.Context, day, alias string, u Usage) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO driver_llm_usage (day, alias, calls, prompt_tokens, completion_tokens, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (day, alias) DO UPDATE SET calls = driver_llm_usage.calls + excluded.calls,
		   prompt_tokens = driver_llm_usage.prompt_tokens + excluded.prompt_tokens,
		   completion_tokens = driver_llm_usage.completion_tokens + excluded.completion_tokens,
		   updated_at = excluded.updated_at`,
		day, alias, u.Calls, u.Prompt, u.Completion, time.Now().UTC().Format(time.RFC3339))
	return err
}

// LoadUsage returns the totals of one UTC day by alias.
func (s *SQL) LoadUsage(ctx context.Context, day string) (map[string]Usage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT alias, calls, prompt_tokens, completion_tokens FROM driver_llm_usage WHERE day = $1`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Usage{}
	for rows.Next() {
		var a string
		var u Usage
		if err := rows.Scan(&a, &u.Calls, &u.Prompt, &u.Completion); err != nil {
			return nil, err
		}
		out[a] = u
	}
	return out, rows.Err()
}
