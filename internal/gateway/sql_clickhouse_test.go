package gateway

import "testing"

func TestClickHouseReadOnlyValidation(t *testing.T) {
	for _, query := range []string{
		"SELECT 1", "SELECT * FROM events", "SELECT count(*) FROM events",
		"SELECT e.kind, count(*) FROM events AS e JOIN types AS t ON e.kind = t.kind GROUP BY e.kind",
		"WITH e AS (SELECT id FROM events) SELECT id FROM e",
		"SELECT id FROM events UNION ALL SELECT id FROM history",
		"SHOW TABLES", "SHOW DATABASES", "SHOW CREATE TABLE events",
		"DESCRIBE events", "EXPLAIN SYNTAX SELECT id FROM events", "EXPLAIN AST SELECT id FROM events",
		"SELECT version()", "SELECT currentDatabase()",
		"SELECT dictGetOrDefault('default.namemap_platform_id', 'group_name', tuple(toUInt16(platform_id)), platform_id) AS platform_group_name FROM events",
		"SELECT JSON_VALUE(body, '$.imp[0].ext.deeplink'), JSONExtractString(JSONExtractRaw(body, 'app'), 'content'), JSONExtractString(JSONExtractArrayRaw(body, 'imp')[1], 'id'), visitParamExtractString(body, 'displaymanager') FROM events",
		"SELECT CASE WHEN LENGTH(JSON_VALUE(body, '$.field')) > 0 THEN 'has_x' ELSE 'no_x' END AS has_x, any(fill_body) FROM events WHERE time >= now() - INTERVAL 1 HOUR GROUP BY has_x",
		"SELECT platform_id, count(1) AS cnt, sum(count(1)) OVER () AS total FROM events GROUP BY platform_id",
		"SELECT toStartOfHour(ts) AS h, uniqExact(user_id), countIf(ok = 1), sumIf(amount, ok = 1), quantile(0.95)(duration), groupArray(tag) FROM events FINAL PREWHERE ts >= now() - INTERVAL 1 DAY GROUP BY h ORDER BY h LIMIT 10 BY h",
		"SELECT arrayMap(x -> x + 1, arr), arrayJoin(tags) FROM events LIMIT 100",
	} {
		t.Run(query, func(t *testing.T) {
			_, canonical, err := validateClickHouse(query)
			if err != nil || canonical == "" {
				t.Fatalf("validateSQL = %q, %v", canonical, err)
			}
		})
	}
	for _, query := range []string{
		"SELECT 1; SELECT 2", "DELETE FROM events", "DROP TABLE events", "TRUNCATE TABLE events",
		"SELECT id FROM events FOR UPDATE", "SELECT id FROM events INTO OUTFILE '/tmp/output'",
		"SELECT * FROM url('http://example.org/table')", "SELECT * FROM file('/etc/passwd')",
		"SELECT * FROM s3('https://bucket/key')", "SELECT * FROM remote('10.0.0.1', default, events)",
		"SELECT load_file('/etc/hosts')",
		"SELECT id FROM events UNION ALL SELECT sleep(10)", "WITH e AS (SELECT sleep(10)) SELECT * FROM e",
		"SELECT 1 SETTINGS readonly = 0", "SELECT 1 FORMAT TabSeparated", "CALL routine()",
	} {
		t.Run(query, func(t *testing.T) {
			if _, _, err := validateClickHouse(query); err == nil {
				t.Fatal("unsafe statement was accepted")
			}
		})
	}
}
