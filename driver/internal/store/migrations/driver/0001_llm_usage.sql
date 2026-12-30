-- Daily LLM token totals per alias (ADR 0008). day is the UTC date, YYYY-MM-DD.
CREATE TABLE driver_llm_usage (
    day               TEXT NOT NULL,
    alias             TEXT NOT NULL,
    calls             BIGINT NOT NULL,
    prompt_tokens     BIGINT NOT NULL,
    completion_tokens BIGINT NOT NULL,
    updated_at        TEXT NOT NULL,
    PRIMARY KEY (day, alias)
)
