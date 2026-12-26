package gateway

import (
	"strings"
	"testing"
)

func TestPostgresReadOnlyValidation(t *testing.T) {
	for _, query := range []string{
		"SELECT 1", "SELECT 1.5", "SELECT 'ok'", "SELECT * FROM events", "SELECT count(*) FROM events",
		"SELECT e.kind, count(*) FROM events AS e JOIN types AS t ON e.kind = t.kind GROUP BY e.kind",
		"WITH e AS (SELECT id FROM events) SELECT id FROM e",
		"SELECT id FROM events UNION ALL SELECT id FROM history",
		"SELECT id FROM events WHERE name LIKE 'a' AND id BETWEEN 1 AND 3",
		"SELECT version()", "SELECT current_database()",
		"SELECT CASE WHEN id > 0 THEN 'pos' ELSE 'other' END, jsonb_extract_path_text(payload, 'a') FROM events WHERE created_at >= now() - interval '1 hour'",
		"SELECT DISTINCT ON (kind) kind, id::text, payload->>'name' AS name FROM events WHERE name ILIKE '%test%' ORDER BY kind, id DESC",
		"SELECT DATE_TRUNC('day', created_at) AS d, COUNT(*) FILTER (WHERE status = 1) AS ok_cnt, STRING_AGG(name, ',') FROM events GROUP BY 1",
		"SHOW TABLES", "SHOW DATABASES", "DESCRIBE events", "DESC public.events", "EXPLAIN SELECT id FROM events",
	} {
		t.Run(query, func(t *testing.T) {
			operation, canonical, err := validatePostgres(query)
			if err != nil || canonical == "" {
				t.Fatalf("validateSQL = %q, %v", canonical, err)
			}
			if (operation == "SHOW" || operation == "DESCRIBE") && !strings.Contains(canonical, "information_schema") && !strings.Contains(canonical, "pg_database") {
				t.Fatalf("utility rewrite = %s", canonical)
			}
		})
	}
	for _, query := range []string{
		"SELECT 1; SELECT 2", "DELETE FROM events", "DROP TABLE events", "TRUNCATE TABLE events",
		"SELECT id FROM events FOR UPDATE", "SELECT pg_sleep(10)", "SELECT pg_read_file('/etc/passwd')",
		"SELECT pg_catalog.pg_read_file('/etc/passwd')", "SELECT dblink('host=127.0.0.1', 'SELECT 1')",
		"WITH d AS (DELETE FROM events RETURNING *) SELECT * FROM d",
		"COPY events TO STDOUT", "EXPLAIN ANALYZE SELECT id FROM events", "CALL routine()",
		"SHOW work_mem", "SELECT * FROM pg_read_file('/etc/passwd')",
	} {
		t.Run(query, func(t *testing.T) {
			if _, _, err := validatePostgres(query); err == nil {
				t.Fatal("unsafe statement was accepted")
			}
		})
	}
}
