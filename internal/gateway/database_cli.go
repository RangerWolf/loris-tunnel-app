package gateway

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/model"
)

type DatabaseColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type DatabaseResult struct {
	Success   bool             `json:"success"`
	Columns   []DatabaseColumn `json:"columns,omitempty"`
	Rows      [][]*string      `json:"rows,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
}

var (
	errSQLDenied   = errors.New("POLICY_DENIED")
	errSQLSyntax   = errors.New("SQL_PARSE_ERROR")
	tableName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	safeDBName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$-]{0,127}$`)
	cliPathPattern = regexp.MustCompile(`^[A-Za-z0-9_./+-]+$`)
)

func validateDatabaseOverride(kind, db string) (string, error) {
	db = strings.TrimSpace(db)
	if db == "" {
		return "", nil
	}
	if kind == "redis" {
		if !isValidRedisDBIndex(db) {
			return "", errSQLDenied
		}
		return db, nil
	}
	if !safeDBName.MatchString(db) {
		return "", errSQLDenied
	}
	return db, nil
}

func dbStrPtr(s string) *string {
	return &s
}

func jsonStringValue(v any) *string {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string:
		return dbStrPtr(val)
	default:
		b, err := json.Marshal(val)
		if err != nil {
			return nil
		}
		return dbStrPtr(string(b))
	}
}

// expandDatabaseListResult splits single-cell JSON array payloads returned by
// MongoDB and Elasticsearch list_databases/list_tables commands into one row
// per database, collection, or index so pattern filtering and limit apply accurately.
func expandDatabaseListResult(kind, action string, result DatabaseResult) DatabaseResult {
	if kind != "mongodb" && kind != "elasticsearch" {
		return result
	}
	if len(result.Rows) != 1 || len(result.Rows[0]) != 1 || result.Rows[0][0] == nil {
		return result
	}
	raw := strings.TrimSpace(*result.Rows[0][0])
	if raw == "" {
		return result
	}
	switch kind {
	case "mongodb":
		if action == "list_tables" {
			var names []string
			if err := json.Unmarshal([]byte(raw), &names); err != nil {
				return result
			}
			rows := make([][]*string, 0, len(names))
			for _, name := range names {
				rows = append(rows, []*string{dbStrPtr(name)})
			}
			return DatabaseResult{
				Success:   result.Success,
				Columns:   []DatabaseColumn{{Name: "collection"}},
				Rows:      rows,
				Truncated: result.Truncated,
			}
		}
		if action == "list_databases" {
			var payload struct {
				Databases []struct {
					Name string `json:"name"`
				} `json:"databases"`
			}
			if err := json.Unmarshal([]byte(raw), &payload); err != nil || payload.Databases == nil {
				return result
			}
			rows := make([][]*string, 0, len(payload.Databases))
			for _, db := range payload.Databases {
				rows = append(rows, []*string{dbStrPtr(db.Name)})
			}
			return DatabaseResult{
				Success:   result.Success,
				Columns:   []DatabaseColumn{{Name: "database"}},
				Rows:      rows,
				Truncated: result.Truncated,
			}
		}
	case "elasticsearch":
		var items []map[string]any
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			return result
		}
		colNames := []string{"index", "health", "status", "docs.count", "store.size"}
		cols := make([]DatabaseColumn, len(colNames))
		for i, name := range colNames {
			cols[i] = DatabaseColumn{Name: name}
		}
		rows := make([][]*string, 0, len(items))
		for _, item := range items {
			row := make([]*string, len(colNames))
			for i, name := range colNames {
				row[i] = jsonStringValue(item[name])
			}
			rows = append(rows, row)
		}
		return DatabaseResult{
			Success:   result.Success,
			Columns:   cols,
			Rows:      rows,
			Truncated: result.Truncated,
		}
	}
	return result
}

func filterDatabaseResult(result DatabaseResult, pattern string, limit int) DatabaseResult {
	needle := strings.ToLower(strings.TrimSpace(pattern))
	if limit > 500 {
		limit = 500
	}
	if needle == "" && (limit <= 0 || len(result.Rows) <= limit) {
		return result
	}
	filtered := make([][]*string, 0, len(result.Rows))
	for _, row := range result.Rows {
		if needle != "" {
			matched := false
			for _, cell := range row {
				if cell != nil && strings.Contains(strings.ToLower(*cell), needle) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if limit > 0 && len(filtered) >= limit {
			result.Truncated = true
			break
		}
		filtered = append(filtered, row)
	}
	result.Rows = filtered
	return result
}

func databaseAvailable(kind string) bool {
	switch kind {
	case "mysql", "doris", "clickhouse", "postgres", "redis", "elasticsearch", "mongodb":
		return true
	default:
		return false
	}
}

func databaseOptionalUsername(kind string) bool {
	switch kind {
	case "redis", "elasticsearch", "mongodb":
		return true
	default:
		return false
	}
}

func isClickHouseHTTPPort(port int) bool {
	return port == 8123 || port == 8443
}

func validDatabaseCLIName(kind, cliPath string) bool {
	if cliPath == "" {
		return true
	}
	var allowed []string
	switch kind {
	case "clickhouse":
		allowed = []string{"clickhouse-client", "curl"}
	case "postgres":
		allowed = []string{"psql"}
	case "mysql", "doris":
		allowed = []string{"mysql"}
	case "redis":
		allowed = []string{"redis-cli"}
	case "elasticsearch":
		allowed = []string{"curl"}
	case "mongodb":
		allowed = []string{"mongosh", "mongo"}
	default:
		return false
	}
	for _, name := range allowed {
		if cliPath == name || strings.HasSuffix(cliPath, "/"+name) {
			return true
		}
	}
	return false
}

func databaseCLI(r Resource) (string, error) {
	return databaseCLIForPort(r, r.TargetPort)
}

func databaseCLIForPort(r Resource, port int) (string, error) {
	if !databaseAvailable(r.Type) {
		return "", errors.New("unsupported resource type")
	}
	if r.CLIPath != "" {
		if !cliPathPattern.MatchString(r.CLIPath) || strings.HasPrefix(r.CLIPath, "-") ||
			(strings.Contains(r.CLIPath, "/") && !strings.HasPrefix(r.CLIPath, "/")) {
			return "", errors.New("invalid database CLI path")
		}
		return r.CLIPath, nil
	}
	switch r.Type {
	case "clickhouse":
		if isClickHouseHTTPPort(port) {
			return "curl", nil
		}
		return "clickhouse-client", nil
	case "postgres":
		return "psql", nil
	case "redis":
		return "redis-cli", nil
	case "elasticsearch":
		return "curl", nil
	case "mongodb":
		return "mongosh", nil
	default:
		return "mysql", nil
	}
}

func authorizedSQL(kind, action, query, table string, policy Policy) (string, error) {
	return authorizedSQLWithOptions(kind, databaseRequestOptions{
		Action: action,
		SQL:    query,
		Table:  table,
	}, policy)
}

func authorizedSQLWithOptions(kind string, opts databaseRequestOptions, policy Policy) (string, error) {
	action := opts.Action
	query := opts.SQL
	table := strings.TrimSpace(opts.Table)
	dbName, err := validateDatabaseOverride(kind, opts.Database)
	if err != nil {
		return "", err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	switch kind {
	case "redis":
		switch action {
		case "test_connection":
			return "PING", nil
		case "list_databases":
			if !dbGroupEnabled(policy, "redis_read") {
				return "", errSQLDenied
			}
			return "INFO keyspace", nil
		case "list_tables":
			if !dbGroupEnabled(policy, "redis_read") {
				return "", errSQLDenied
			}
			pattern := strings.TrimSpace(opts.Pattern)
			if pattern != "" {
				if strings.ContainsAny(pattern, " \t\r\n\x00") || len(pattern) > 128 {
					return "", errSQLDenied
				}
				if !strings.ContainsAny(pattern, "*?") {
					pattern = "*" + pattern + "*"
				}
				return "SCAN 0 MATCH " + pattern + " COUNT " + strconv.Itoa(limit), nil
			}
			return "SCAN 0 COUNT " + strconv.Itoa(limit), nil
		case "describe_table":
			if !dbGroupEnabled(policy, "redis_read") {
				return "", errSQLDenied
			}
			if table == "" {
				return "INFO keyspace", nil
			}
			if strings.ContainsAny(table, " \t\r\n\x00") || len(table) > 256 {
				return "", errSQLDenied
			}
			return "TYPE " + table, nil
		case "execute":
			if len(query) > 32<<10 {
				return "", errSQLSyntax
			}
			return validateRedis(query, policy)
		default:
			return "", errSQLDenied
		}
	case "elasticsearch":
		switch action {
		case "test_connection":
			return "GET /_cluster/health", nil
		case "list_databases", "list_tables":
			if !dbGroupEnabled(policy, "es_read") {
				return "", errSQLDenied
			}
			return "GET /_cat/indices?format=json&s=index", nil
		case "describe_table":
			if !dbGroupEnabled(policy, "es_read") {
				return "", errSQLDenied
			}
			if !esIndexPattern.MatchString(table) || len(table) > 128 {
				return "", errSQLDenied
			}
			return "GET /" + table + "/_mapping", nil
		case "execute":
			if len(query) > 32<<10 {
				return "", errSQLSyntax
			}
			return validateElasticsearch(query, policy)
		default:
			return "", errSQLDenied
		}
	case "mongodb":
		switch action {
		case "test_connection":
			return "JSON.stringify(db.runCommand({ ping: 1 }))", nil
		case "list_databases":
			if !dbGroupEnabled(policy, "mongo_read") {
				return "", errSQLDenied
			}
			return "JSON.stringify(db.adminCommand({ listDatabases: 1, nameOnly: true }))", nil
		case "list_tables":
			if !dbGroupEnabled(policy, "mongo_read") {
				return "", errSQLDenied
			}
			return "JSON.stringify(db.getCollectionNames())", nil
		case "describe_table":
			if !dbGroupEnabled(policy, "mongo_read") {
				return "", errSQLDenied
			}
			if !tableName.MatchString(table) || len(table) > 128 {
				return "", errSQLDenied
			}
			if opts.IncludeDDL {
				return "JSON.stringify({ sample: db.getCollection(" + strconv.Quote(table) + ").findOne(), indexes: db.getCollection(" + strconv.Quote(table) + ").getIndexes() })", nil
			}
			return "JSON.stringify(db.getCollection(" + strconv.Quote(table) + ").findOne())", nil
		case "execute":
			if len(query) > 32<<10 {
				return "", errSQLSyntax
			}
			return validateMongoDB(query, policy)
		default:
			return "", errSQLDenied
		}
	}
	switch action {
	case "test_connection":
		return "SELECT 1", nil
	case "list_databases":
		if !dbSQLOperationAllowed(policy, "SHOW") {
			return "", errSQLDenied
		}
		switch kind {
		case "mysql", "doris", "clickhouse":
			return "SHOW DATABASES", nil
		case "postgres":
			return "SELECT datname AS database_name FROM pg_database WHERE datistemplate = false ORDER BY datname", nil
		default:
			return "", errSQLDenied
		}
	case "list_tables":
		if !dbSQLOperationAllowed(policy, "SHOW") {
			return "", errSQLDenied
		}
		switch kind {
		case "mysql", "doris":
			if dbName != "" {
				return "SELECT table_schema, table_name, table_type, engine, table_rows, table_comment FROM information_schema.tables WHERE table_schema = '" + dbName + "' ORDER BY table_name", nil
			}
			return "SELECT table_schema, table_name, table_type, engine, table_rows, table_comment FROM information_schema.tables WHERE table_schema NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys', '__internal_schema') ORDER BY table_schema, table_name", nil
		case "clickhouse":
			if dbName != "" {
				return "SELECT database, name, engine, total_rows, comment FROM system.tables WHERE database = '" + dbName + "' ORDER BY name", nil
			}
			return "SELECT database, name, engine, total_rows, comment FROM system.tables WHERE database NOT IN ('system', 'INFORMATION_SCHEMA', 'information_schema') ORDER BY database, name", nil
		case "postgres":
			return "SELECT table_schema, table_name, table_type FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog', 'information_schema') ORDER BY table_schema, table_name", nil
		default:
			return "", errSQLDenied
		}
	case "describe_table":
		if !tableName.MatchString(table) || len(table) > 128 {
			return "", errSQLDenied
		}
		if !dbSQLOperationAllowed(policy, "DESCRIBE") {
			return "", errSQLDenied
		}
		qualified := table
		if dbName != "" && !strings.Contains(table, ".") && (kind == "mysql" || kind == "doris" || kind == "clickhouse") {
			qualified = dbName + "." + table
		}
		switch kind {
		case "mysql", "doris":
			if opts.IncludeDDL {
				return "SHOW CREATE TABLE " + qualified, nil
			}
			return "SHOW FULL COLUMNS FROM " + qualified, nil
		case "clickhouse":
			if opts.IncludeDDL {
				return "SHOW CREATE TABLE " + qualified, nil
			}
			return "DESCRIBE TABLE " + qualified, nil
		case "postgres":
			schema, tbl := "", table
			if left, right, ok := strings.Cut(table, "."); ok {
				schema, tbl = left, right
			}
			where := "table_schema = current_schema()"
			if schema != "" {
				where = "table_schema = '" + schema + "'"
			}
			return "SELECT column_name, data_type, is_nullable, column_default, col_description((quote_ident(table_schema) || '.' || quote_ident(table_name))::regclass, ordinal_position) AS column_comment FROM information_schema.columns WHERE " + where + " AND table_name = '" + tbl + "' ORDER BY ordinal_position", nil
		default:
			return "", errSQLDenied
		}
	case "execute":
	default:
		return "", errSQLDenied
	}
	if strings.TrimSpace(query) == "" || len(query) > 32<<10 || strings.ContainsRune(query, 0) {
		return "", errSQLSyntax
	}
	var validate func(string) (string, string, error)
	switch kind {
	case "mysql", "doris":
		validate = validateMySQL
	case "clickhouse":
		validate = validateClickHouse
	case "postgres":
		validate = validatePostgres
	default:
		return "", errSQLDenied
	}
	operation, canonical, err := validate(query)
	if err != nil {
		return "", err
	}
	if !dbSQLOperationAllowed(policy, operation) || canonical == "" {
		return "", errSQLDenied
	}
	// psql accepts backslash meta-commands on stdin. Conservatively reject
	// backslashes even in literals rather than allowing client-side execution.
	if kind == "postgres" && strings.Contains(canonical, "\\") {
		return "", errSQLDenied
	}
	return strings.TrimSuffix(strings.TrimSpace(canonical), ";"), nil
}

// The password is sent as the first stdin line, not in an SSH exec request,
// argv, or a temporary file. The trusted jumper's same-UID/root processes
// can still inspect CLI environment variables while the query is running.
func databaseInvocation(r Resource, target model.Tunnel, password, query string) (command, input, nullMarker string, err error) {
	cli, err := databaseCLIForPort(r, target.RemotePort)
	if err != nil {
		return "", "", "", err
	}
	if strings.ContainsAny(password, "\x00\r\n") {
		return "", "", "", errors.New("CLI_CREDENTIAL_UNSUPPORTED")
	}
	if target.RemoteHost == "" || target.RemotePort < 1 || target.RemotePort > 65535 ||
		strings.ContainsAny(target.RemoteHost+r.Username+r.Database, "\x00\r\n") {
		return "", "", "", errors.New("CONNECTION_FAILED")
	}
	host, port := target.RemoteHost, strconv.Itoa(target.RemotePort)
	timeout := strconv.Itoa(r.TimeoutSeconds)
	if r.Type == "clickhouse" && isClickHouseHTTPPort(target.RemotePort) {
		if r.CLIPath != "" && path.Base(cli) != "curl" {
			return "", "", "", errors.New("invalid database CLI path")
		}
		scheme := "http"
		if r.TLS {
			scheme = "https"
		}
		params := url.Values{}
		params.Set("default_format", "JSONCompact")
		params.Set("readonly", "1")
		params.Set("max_execution_time", timeout)
		if r.Database != "" {
			params.Set("database", r.Database)
		}
		endpoint := scheme + "://" + net.JoinHostPort(host, port) + "/?" + params.Encode()
		args := []string{
			"--silent", "--show-error", "--fail", "--max-redirs", "0",
			"--connect-timeout", "10", "--max-time", timeout,
			"-H", "X-ClickHouse-User: " + r.Username,
			"--data-binary", "@-",
		}
		if password != "" {
			args = append(args, "-K", "/dev/fd/3")
		}
		args = append(args, endpoint)
		quoted := make([]string, 0, len(args)+1)
		quoted = append(quoted, shellQuote(cli))
		for _, arg := range args {
			quoted = append(quoted, shellQuote(arg))
		}
		if password == "" {
			script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
				"exec " + strings.Join(quoted, " ")
			return "sh -c " + shellQuote(script), query + "\n", "", nil
		}
		script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
			"IFS= read -r CH_PW || exit 126; " +
			"CH_PW_ESC=$(printf '%s' \"$CH_PW\" | sed 's/\\\\/\\\\\\\\/g; s/\"/\\\\\"/g'); " +
			"exec " + strings.Join(quoted, " ") + " 3<<EOF\nheader = \"X-ClickHouse-Key: $CH_PW_ESC\"\nEOF"
		return "sh -c " + shellQuote(script), password + "\n" + query + "\n", "", nil
	}
	if r.Type == "redis" {
		args := []string{"-h", host, "-p", port, "--raw", "--no-auth-warning"}
		if isValidRedisDBIndex(r.Database) {
			args = append(args, "-n", r.Database)
		}
		if r.Username != "" {
			args = append(args, "--user", r.Username)
		}
		if r.TLS {
			args = append(args, "--tls")
		}
		quoted := make([]string, 0, len(args)+1)
		quoted = append(quoted, shellQuote(cli))
		for _, arg := range args {
			quoted = append(quoted, shellQuote(arg))
		}
		if password == "" {
			script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
				"unset REDISCLI_AUTH; exec " + strings.Join(quoted, " ")
			return "sh -c " + shellQuote(script), query + "\n", "", nil
		}
		script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
			"IFS= read -r REDISCLI_AUTH || exit 126; export REDISCLI_AUTH; exec " + strings.Join(quoted, " ")
		return "sh -c " + shellQuote(script), password + "\n" + query + "\n", "", nil
	}
	if r.Type == "elasticsearch" {
		if r.CLIPath != "" && path.Base(cli) != "curl" {
			return "", "", "", errors.New("invalid database CLI path")
		}
		req, err := parseElasticsearchRequest(query)
		if err != nil {
			return "", "", "", err
		}
		endpoint := esCurlEndpoint(host, port, r.TLS, req.Path)
		args := []string{
			"--silent", "--show-error", "--fail", "--max-redirs", "0",
			"--connect-timeout", "10", "--max-time", timeout,
			"-X", req.Method,
		}
		if req.Body != "" {
			args = append(args, "-H", "Content-Type: application/json", "--data-binary", "@-")
		}
		hasAuth := r.Username != "" || password != ""
		if hasAuth {
			args = append(args, "-K", "/dev/fd/3")
		}
		args = append(args, endpoint)
		quoted := make([]string, 0, len(args)+1)
		quoted = append(quoted, shellQuote(cli))
		for _, arg := range args {
			quoted = append(quoted, shellQuote(arg))
		}
		if !hasAuth {
			script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
				"exec " + strings.Join(quoted, " ")
			return "sh -c " + shellQuote(script), req.Body, "", nil
		}
		userEsc := strings.ReplaceAll(strings.ReplaceAll(r.Username, "\\", "\\\\"), "\"", "\\\"")
		script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
			"IFS= read -r ES_PW || exit 126; " +
			"ES_PW_ESC=$(printf '%s' \"$ES_PW\" | sed 's/\\\\/\\\\\\\\/g; s/\"/\\\\\"/g'); " +
			"exec " + strings.Join(quoted, " ") + " 3<<EOF\nuser = \"" + userEsc + ":$ES_PW_ESC\"\nEOF"
		return "sh -c " + shellQuote(script), password + "\n" + req.Body, "", nil
	}
	if r.Type == "mongodb" {
		args := []string{"--quiet", "--norc", "--host", host, "--port", port}
		if r.Username != "" {
			args = append(args, "--username", r.Username)
		}
		if r.TLS {
			args = append(args, "--tls")
		}
		if r.Database != "" {
			args = append(args, r.Database)
		}
		quoted := make([]string, 0, len(args)+1)
		quoted = append(quoted, shellQuote(cli))
		for _, arg := range args {
			quoted = append(quoted, shellQuote(arg))
		}
		if password == "" {
			script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
				"exec " + strings.Join(quoted, " ") + " --file /dev/stdin"
			return "sh -c " + shellQuote(script), query + "\n", "", nil
		}
		script := "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
			"IFS= read -r MONGO_PW || exit 126; " +
			"exec " + strings.Join(quoted, " ") + " --password \"$MONGO_PW\" --file /dev/stdin"
		return "sh -c " + shellQuote(script), password + "\n" + query + "\n", "", nil
	}
	var args []string
	var passwordEnv string
	var prefix string
	switch r.Type {
	case "mysql", "doris":
		passwordEnv = "MYSQL_PWD"
		prefix = "export MYSQL_TEST_LOGIN_FILE=/dev/null; "
		args = []string{"--no-defaults", "--protocol=TCP", "--batch", "--binary-mode", "--skip-reconnect",
			"--column-names", "--default-character-set=utf8mb4", "--connect-timeout=10",
			"--host=" + host, "--port=" + port, "--user=" + r.Username}
		if r.Database != "" {
			args = append(args, "--database="+r.Database)
		}
		if r.TLS {
			args = append(args, "--ssl-mode=VERIFY_IDENTITY")
		} else {
			args = append(args, "--ssl-mode=DISABLED")
		}
	case "clickhouse":
		passwordEnv = "CLICKHOUSE_PASSWORD"
		args = []string{"--host=" + host, "--port=" + port, "--user=" + r.Username,
			"--format=JSONCompact", "--readonly=1", "--connect_timeout=10",
			"--receive_timeout=" + timeout, "--send_timeout=" + timeout, "--max_execution_time=" + timeout}
		if r.Database != "" {
			args = append(args, "--database="+r.Database)
		}
		if r.TLS {
			args = append(args, "--secure")
		}
	case "postgres":
		passwordEnv = "PGPASSWORD"
		// libpq treats dbname as a connection string if it contains '=' or
		// begins with a PostgreSQL URI. Prevent overriding host/user/TLS.
		if strings.Contains(r.Database, "=") || strings.HasPrefix(r.Database, "postgresql://") || strings.HasPrefix(r.Database, "postgres://") {
			return "", "", "", errors.New("CONNECTION_FAILED")
		}
		nullMarker = "__loris_null_" + randomSecret()
		args = []string{"--no-psqlrc", "--no-password", "--quiet", "--csv", "--set=ON_ERROR_STOP=1",
			"--pset=null=" + nullMarker, "--host=" + host, "--port=" + port, "--username=" + r.Username, "--file=-"}
		if r.Database != "" {
			args = append(args, "--dbname="+r.Database)
		}
		mode := "disable"
		if r.TLS {
			mode = "verify-full"
		}
		prefix = "export PGSSLMODE=" + shellQuote(mode) + " PGCONNECT_TIMEOUT=10 PGOPTIONS=" + shellQuote("-c default_transaction_read_only=on -c statement_timeout="+strconv.Itoa(r.TimeoutSeconds*1000)) + "; "
	}
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, shellQuote(cli))
	for _, arg := range args {
		quoted = append(quoted, shellQuote(arg))
	}
	var script, stdin string
	if password == "" {
		script = "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
			"unset " + passwordEnv + "; " + prefix +
			"exec " + strings.Join(quoted, " ")
		stdin = query + ";\n"
	} else {
		script = "set +x; command -v " + shellQuote(cli) + " >/dev/null 2>&1 || exit 127; " +
			"IFS= read -r " + passwordEnv + " || exit 126; export " + passwordEnv + "; " + prefix +
			"exec " + strings.Join(quoted, " ")
		stdin = password + "\n" + query + ";\n"
	}
	return "sh -c " + shellQuote(script), stdin, nullMarker, nil
}

func runDatabaseCLI(ctx context.Context, client *ssh.Client, r Resource, command, input, nullMarker string, verify bool) (DatabaseResult, error) {
	session, err := client.NewSession()
	if err != nil {
		return DatabaseResult{}, requestError(ctx, "CONNECTION_FAILED")
	}
	defer session.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Signal(ssh.SIGTERM)
			_ = session.Close()
		case <-done:
		}
	}()
	session.Stdin = strings.NewReader(input)
	limit := outputLimit{remaining: 1 << 20}
	var stdout, stderr strings.Builder
	session.Stdout, session.Stderr = limit.writer(&stdout), limit.writer(&stderr)
	err = session.Run(command)
	if ctx.Err() != nil {
		return DatabaseResult{}, requestError(ctx, "EXECUTION_FAILED")
	}
	if err != nil {
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 127 {
			return DatabaseResult{}, errors.New("CLI_NOT_INSTALLED")
		}
		// Never expose raw CLI stderr in logs or MCP; it can contain credentials
		// or sensitive SQL. Distinguish the connection test from query failures.
		if verify {
			return DatabaseResult{}, errors.New("CONNECTION_FAILED")
		}
		return DatabaseResult{}, errors.New("EXECUTION_FAILED")
	}
	if limit.truncated {
		return DatabaseResult{}, errors.New("OUTPUT_LIMIT_EXCEEDED")
	}
	result, err := decodeDatabaseResult(r.Type, stdout.String(), nullMarker, r.MaxRows)
	if err != nil {
		return DatabaseResult{}, err
	}
	if verify {
		if r.Type == "redis" || r.Type == "elasticsearch" || r.Type == "mongodb" {
			if err := verifyNoSQLResult(r.Type, result); err != nil {
				return DatabaseResult{}, err
			}
		} else if len(result.Rows) != 1 || len(result.Rows[0]) != 1 || result.Rows[0][0] == nil || *result.Rows[0][0] != "1" {
			return DatabaseResult{}, errors.New("CONNECTION_FAILED")
		}
	}
	return result, nil
}

func decodeDatabaseResult(kind, output, nullMarker string, maxRows int) (DatabaseResult, error) {
	result := DatabaseResult{Success: true}
	maxRows = min(max(maxRows, 1), 10000)
	add := func(row []*string) error {
		if len(row) != len(result.Columns) {
			return errors.New("CLI_INVALID_OUTPUT")
		}
		if len(result.Rows) >= maxRows {
			result.Truncated = true
			return nil
		}
		result.Rows = append(result.Rows, row)
		return nil
	}
	switch kind {
	case "clickhouse":
		var payload struct {
			Meta []DatabaseColumn    `json:"meta"`
			Data [][]json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(output), &payload); err != nil || payload.Meta == nil || payload.Data == nil {
			return DatabaseResult{}, errors.New("CLI_INVALID_OUTPUT")
		}
		result.Columns = payload.Meta
		for _, values := range payload.Data {
			row := make([]*string, len(values))
			for i, raw := range values {
				if string(raw) == "null" {
					continue
				}
				value := string(raw)
				if len(raw) > 0 && raw[0] == '"' {
					if err := json.Unmarshal(raw, &value); err != nil {
						return DatabaseResult{}, errors.New("CLI_INVALID_OUTPUT")
					}
				}
				row[i] = &value
			}
			if err := add(row); err != nil {
				return DatabaseResult{}, err
			}
		}
	case "postgres":
		reader := csv.NewReader(strings.NewReader(output))
		header, err := reader.Read()
		if err != nil {
			return DatabaseResult{}, errors.New("CLI_INVALID_OUTPUT")
		}
		for _, name := range header {
			result.Columns = append(result.Columns, DatabaseColumn{Name: name})
		}
		for {
			values, err := reader.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return DatabaseResult{}, errors.New("CLI_INVALID_OUTPUT")
			}
			row := make([]*string, len(values))
			for i, value := range values {
				if value != nullMarker {
					row[i] = &value
				}
			}
			if err := add(row); err != nil {
				return DatabaseResult{}, err
			}
		}
	case "mysql", "doris":
		if output == "" {
			return DatabaseResult{}, errors.New("CLI_INVALID_OUTPUT")
		}
		lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
		for _, name := range strings.Split(strings.TrimSuffix(lines[0], "\r"), "\t") {
			result.Columns = append(result.Columns, DatabaseColumn{Name: unescapeMySQL(name)})
		}
		for _, line := range lines[1:] {
			values := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
			row := make([]*string, len(values))
			for i, value := range values {
				// mysql batch output does not distinguish SQL NULL from the
				// literal string NULL. Preserve the CLI's text without guessing.
				value = unescapeMySQL(value)
				row[i] = &value
			}
			if err := add(row); err != nil {
				return DatabaseResult{}, err
			}
		}
	case "redis":
		res, err := decodeSingleTextColumn("value", output, maxRows, true)
		if err != nil {
			return DatabaseResult{}, err
		}
		result = res
	case "elasticsearch", "mongodb":
		res, err := decodeSingleTextColumn("result", output, maxRows, false)
		if err != nil {
			return DatabaseResult{}, err
		}
		result = res
	default:
		return DatabaseResult{}, errors.New("CLI_INVALID_OUTPUT")
	}
	// Bound encoded MCP results as well as raw CLI output.
	for len(result.Rows) > 0 {
		encoded, err := json.Marshal(result)
		if err != nil {
			return DatabaseResult{}, errors.New("CLI_INVALID_OUTPUT")
		}
		if len(encoded) <= 1<<20 {
			break
		}
		result.Rows = result.Rows[:len(result.Rows)/2]
		result.Truncated = true
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > 1<<20 {
		return DatabaseResult{}, errors.New("OUTPUT_LIMIT_EXCEEDED")
	}
	return result, nil
}

func unescapeMySQL(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) {
			switch value[i+1] {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			case '0':
				out.WriteByte(0)
			case '\\':
				out.WriteByte('\\')
			default:
				out.WriteByte(value[i])
				continue
			}
			i++
		} else {
			out.WriteByte(value[i])
		}
	}
	return out.String()
}
