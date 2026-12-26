package gateway

import "testing"

func TestMySQLReadOnlyValidation(t *testing.T) {
	for _, query := range []string{
		"SELECT 1", "SELECT * FROM events", "SELECT count(*) FROM events",
		"SELECT e.kind, count(*) FROM events AS e JOIN types AS t ON e.kind = t.kind GROUP BY e.kind",
		"WITH e AS (SELECT id FROM events) SELECT id FROM e",
		"SELECT id FROM events UNION ALL SELECT id FROM history",
		"SHOW TABLES", "SHOW DATABASES", "SHOW CREATE TABLE events", "SHOW COLUMNS FROM events", "SHOW INDEX FROM events",
		"DESCRIBE events", "EXPLAIN SELECT id FROM events",
		"SELECT version()", "SELECT database()",
		"SELECT CASE WHEN status = 1 THEN 'ok' ELSE 'other' END AS state, DATE_FORMAT(created_at, '%Y-%m-%d'), JSON_EXTRACT(payload, '$.id') FROM events WHERE created_at >= DATE_SUB(NOW(), INTERVAL 1 DAY)",
		"SELECT kind, GROUP_CONCAT(id ORDER BY id) FROM events GROUP BY kind",
		"SELECT IF(status = 1, 'on', 'off'), IFNULL(note, ''), JSON_UNQUOTE(JSON_EXTRACT(payload, '$.name')), TIMESTAMPDIFF(MINUTE, created_at, updated_at) FROM events LIMIT 10, 20",
		"SELECT DATE_ADD(created_at, INTERVAL 7 DAY) AS next_week FROM events ORDER BY id DESC LIMIT 50",
		"SELECT id, ROW_NUMBER() OVER (PARTITION BY kind ORDER BY id DESC) AS rn FROM events",
	} {
		t.Run(query, func(t *testing.T) {
			_, canonical, err := validateMySQL(query)
			if err != nil || canonical == "" {
				t.Fatalf("Validate = %q, %v", canonical, err)
			}
		})
	}
	for _, query := range []string{
		"SELECT 1; SELECT 2", "DELETE FROM events", "DROP TABLE events", "TRUNCATE TABLE events",
		"SELECT id FROM events FOR UPDATE", "SELECT id FROM events INTO OUTFILE '/tmp/output'",
		"SELECT * FROM url('http://example.org/table')", "SELECT load_file('/etc/hosts')",
		"SELECT id FROM events UNION ALL SELECT sleep(10)", "WITH e AS (SELECT sleep(10)) SELECT * FROM e",
		"SELECT benchmark(1000000, md5('a'))", "SELECT get_lock('x', 1)",
		"SELECT 1 SETTINGS readonly = 0", "CALL routine()", "SHOW GRANTS", "SHOW PROCESSLIST",
		"SELECT /*+ MAX_EXECUTION_TIME(1000) */ id FROM events",
		"SELECT /*!50000 sleep(5) */ 1",
		"EXPLAIN ANALYZE SELECT id FROM events",
		"SELECT * FROM (SELECT sleep(1)) AS t",
	} {
		t.Run(query, func(t *testing.T) {
			if _, _, err := validateMySQL(query); err == nil {
				t.Fatal("unsafe statement was accepted")
			}
		})
	}
}
