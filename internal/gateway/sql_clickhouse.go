package gateway

import (
	"strings"

	"github.com/ajitpratap0/GoSQLX/pkg/sql/ast"
	"github.com/ajitpratap0/GoSQLX/pkg/sql/keywords"
)

func allowedClickHouseShowType(showType string) bool {
	switch strings.ToUpper(strings.TrimSpace(showType)) {
	case "TABLES", "DATABASES", "DICTIONARIES", "COLUMNS", "FIELDS", "INDEX", "INDEXES", "KEYS",
		"CREATE TABLE", "CREATE VIEW", "CREATE DICTIONARY", "CREATE":
		return true
	default:
		return false
	}
}

func allowedClickHouseExplainType(explainType string) bool {
	switch strings.ToUpper(strings.TrimSpace(explainType)) {
	case "", "AST", "SYNTAX", "PLAN", "PIPELINE", "ESTIMATE":
		return true
	default:
		return false
	}
}

func dangerousClickHouseFunction(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "url", "urlcluster", "remote", "remotesecure", "cluster", "clusterallreplicas",
		"file", "filecluster", "s3", "s3cluster", "gcs", "cosn", "oss",
		"azureblobstorage", "azureblobstoragecluster", "hdfs", "hdfscluster", "hive",
		"iceberg", "icebergs3", "icebergazure", "iceberghdfs", "iceberglocal",
		"deltalake", "deltalakes3", "deltalakeazure", "deltalakelocal", "hudi",
		"jdbc", "odbc", "mysql", "postgresql", "mongodb", "redis", "sqlite",
		"input", "executable", "executablepool", "fuzzquery", "loop", "viewifpermitted",
		"sleep", "sleepeachrow", "throwif", "load_file", "benchmark",
		"get_lock", "release_lock", "sys_exec", "sys_eval", "evalmlmethod":
		return true
	default:
		return false
	}
}

func validateClickHouse(query string) (string, string, error) {
	statement, release, err := parseSingleSQL(query, keywords.DialectClickHouse)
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
	case *ast.DescribeStatement:
		operation = "DESCRIBE"
	case *ast.ShowStatement:
		if !allowedClickHouseShowType(root.ShowType) {
			return "", "", errSQLDenied
		}
		upper := strings.ToUpper(canonical)
		if strings.Contains(upper, " INTO OUTFILE ") || strings.Contains(upper, " FORMAT ") {
			return "", "", errSQLDenied
		}
		operation = "SHOW"
	case *ast.ExplainStatement:
		if !isReadOnlyQueryStmt(root.Statement) || !allowedClickHouseExplainType(root.Options) {
			return "", "", errSQLDenied
		}
		operation = "EXPLAIN"
	default:
		return "", "", errSQLDenied
	}

	err = walkReadOnlyAST(statement, sqlWalkRules{
		checkFunction: func(name string) bool {
			trimmed := strings.TrimSpace(name)
			if trimmed == "" {
				return false
			}
			if dangerousClickHouseFunction(trimmed) {
				return false
			}
			if idx := strings.LastIndex(trimmed, "."); idx >= 0 {
				if dangerousClickHouseFunction(trimmed[idx+1:]) {
					return false
				}
			}
			return true
		},
	})
	if err != nil {
		return "", "", err
	}
	return operation, canonical, nil
}
