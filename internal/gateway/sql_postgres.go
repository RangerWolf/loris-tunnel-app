package gateway

import (
	"regexp"
	"strings"

	"github.com/ajitpratap0/GoSQLX/pkg/sql/ast"
	"github.com/ajitpratap0/GoSQLX/pkg/sql/keywords"
)

var describeSQL = regexp.MustCompile(`(?i)^(?:describe|desc)\s+([A-Za-z_][A-Za-z0-9_]*)(?:\.([A-Za-z_][A-Za-z0-9_]*))?\s*$`)
var showTables = regexp.MustCompile(`(?i)^show\s+tables\s*$`)
var showDatabases = regexp.MustCompile(`(?i)^show\s+databases\s*$`)

func validatePostgres(query string) (string, string, error) {
	if operation, canonical, ok := rewriteUtility(strings.TrimSpace(query)); ok {
		return operation, canonical, nil
	}
	statement, release, err := parseSingleSQL(query, keywords.DialectPostgreSQL)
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
		if strings.TrimSpace(root.Options) != "" || !isReadOnlyQueryStmt(root.Statement) {
			return "", "", errSQLDenied
		}
		operation = "EXPLAIN"
	default:
		return "", "", errSQLDenied
	}

	err = walkReadOnlyAST(statement, sqlWalkRules{
		disallowCatalog: true,
		checkFunction: func(name string) bool {
			trimmed := strings.TrimSpace(name)
			if trimmed == "" || strings.Contains(trimmed, ".") {
				return false
			}
			return !dangerousPostgresFunction(trimmed)
		},
	})
	if err != nil {
		return "", "", err
	}
	return operation, canonical, nil
}

func rewriteUtility(query string) (string, string, bool) {
	if showTables.MatchString(query) {
		return "SHOW", "SELECT table_schema, table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY table_name", true
	}
	if showDatabases.MatchString(query) {
		return "SHOW", "SELECT datname FROM pg_database WHERE datistemplate = false ORDER BY datname", true
	}
	match := describeSQL.FindStringSubmatch(query)
	if match == nil {
		return "", "", false
	}
	schema, table := "", match[1]
	if match[2] != "" {
		schema, table = match[1], match[2]
	}
	where := "table_schema = current_schema()"
	if schema != "" {
		where = "table_schema = '" + schema + "'"
	}
	return "DESCRIBE", "SELECT column_name, data_type, is_nullable FROM information_schema.columns WHERE " + where + " AND table_name = '" + table + "' ORDER BY ordinal_position", true
}

func dangerousPostgresFunction(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{
		"dblink", "lo_", "pg_advisory_", "pg_ls_", "pg_read_", "pg_write_", "pg_file_",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	switch lower {
	case "pg_sleep", "pg_sleep_for", "pg_sleep_until",
		"pg_stat_file", "pg_execute_server_program",
		"pg_terminate_backend", "pg_cancel_backend",
		"pg_reload_conf", "pg_rotate_logfile", "pg_switch_wal", "pg_create_restore_point",
		"pg_try_advisory_lock", "pg_try_advisory_lock_shared",
		"pg_try_advisory_xact_lock", "pg_try_advisory_xact_lock_shared",
		"set_config", "query_to_xml", "table_to_xml", "database_to_xml", "cursor_to_xml",
		"pg_notify", "brin_summarize_new_values", "gin_clean_pending_list",
		"setval", "nextval":
		return true
	default:
		return false
	}
}
