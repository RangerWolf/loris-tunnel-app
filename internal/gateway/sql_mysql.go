package gateway

import (
	"strings"

	"github.com/ajitpratap0/GoSQLX/pkg/sql/ast"
	"github.com/ajitpratap0/GoSQLX/pkg/sql/keywords"
)

func allowedMySQLShow(sql string) bool {
	upper := strings.ToUpper(strings.TrimSpace(sql))
	for _, prefix := range []string{
		"SHOW TABLES",
		"SHOW FULL TABLES",
		"SHOW DATABASES",
		"SHOW SCHEMAS",
		"SHOW COLUMNS",
		"SHOW FULL COLUMNS",
		"SHOW FIELDS",
		"SHOW FULL FIELDS",
		"SHOW CREATE TABLE",
		"SHOW CREATE VIEW",
		"SHOW INDEX",
		"SHOW INDEXES",
		"SHOW KEYS",
		"SHOW TABLE STATUS",
		"SHOW PARTITIONS",
		"SHOW VIEWS",
	} {
		if upper == prefix || strings.HasPrefix(upper, prefix+" ") {
			return true
		}
	}
	return false
}

func dangerousMySQLFunction(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "load_file", "sleep", "benchmark",
		"get_lock", "release_lock", "release_all_locks", "is_free_lock", "is_used_lock",
		"sys_exec", "sys_eval", "url", "http_get", "http_post", "http_put", "http_delete",
		"master_pos_wait", "source_pos_wait", "wait_for_executed_gtid_set", "wait_until_sql_thread_after_gtids":
		return true
	default:
		return false
	}
}

func hasMySQLHintOrExecutableComment(query string) bool {
	return strings.Contains(query, "/*!") || strings.Contains(query, "/*+")
}

// validateMySQL accepts one read-only MySQL/Doris statement and returns its operation and canonical SQL.
func validateMySQL(query string) (string, string, error) {
	if hasMySQLHintOrExecutableComment(query) {
		return "", "", errSQLDenied
	}
	statement, release, err := parseSingleSQL(query, keywords.DialectMySQL)
	if err != nil {
		return "", "", err
	}
	defer release()

	canonical, err := renderSQL(statement)
	if err != nil {
		return "", "", err
	}

	operation := "SELECT"
	switch root := statement.(type) {
	case *ast.SelectStatement, *ast.SetOperation:
	case *ast.ExplainStatement:
		if !isReadOnlyQueryStmt(root.Statement) {
			return "", "", errSQLDenied
		}
		if strings.Contains(strings.ToUpper(root.Options), "ANALYZE") {
			return "", "", errSQLDenied
		}
		operation = "EXPLAIN"
	case *ast.ShowStatement:
		if !allowedMySQLShow(canonical) {
			return "", "", errSQLDenied
		}
		operation = "SHOW"
	case *ast.DescribeStatement:
		operation = "DESCRIBE"
	default:
		return "", "", errSQLDenied
	}

	err = walkReadOnlyAST(statement, sqlWalkRules{
		checkFunction: func(name string) bool {
			trimmed := strings.TrimSpace(name)
			if trimmed == "" || strings.Contains(trimmed, ".") {
				return false
			}
			return !dangerousMySQLFunction(trimmed)
		},
	})
	if err != nil {
		return "", "", err
	}
	return operation, canonical, nil
}
