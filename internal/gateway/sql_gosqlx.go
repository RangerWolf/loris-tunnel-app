package gateway

import (
	"strings"

	"github.com/ajitpratap0/GoSQLX/pkg/sql/ast"
	"github.com/ajitpratap0/GoSQLX/pkg/sql/keywords"
	"github.com/ajitpratap0/GoSQLX/pkg/sql/parser"
)

type sqlWalkRules struct {
	checkFunction    func(name string) bool // returns true if allowed
	disallowCatalog  bool                   // PostgreSQL: reject 3-part catalog.schema.table names
}

func parseSingleSQL(query string, dialect keywords.SQLDialect) (ast.Statement, func(), error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, func() {}, errSQLSyntax
	}
	tree, err := parser.ParseWithDialect(trimmed, dialect)
	if err != nil || tree == nil || len(tree.Statements) != 1 || tree.Statements[0] == nil {
		if tree != nil {
			ast.ReleaseAST(tree)
		}
		return nil, func() {}, errSQLSyntax
	}
	return tree.Statements[0], func() { ast.ReleaseAST(tree) }, nil
}

func renderSQL(stmt ast.Statement) (string, error) {
	if s, ok := stmt.(interface{ SQL() string }); ok {
		canonical := strings.TrimSpace(s.SQL())
		if canonical != "" {
			return canonical, nil
		}
	}
	return "", errSQLSyntax
}

func isReadOnlyQueryStmt(stmt ast.Statement) bool {
	switch stmt.(type) {
	case *ast.SelectStatement, *ast.SetOperation:
		return true
	default:
		return false
	}
}

type readOnlyVisitor struct {
	root  ast.Statement
	rules sqlWalkRules
}

func (v *readOnlyVisitor) Visit(node ast.Node) (ast.Visitor, error) {
	if node == nil {
		return nil, nil
	}

	// Allowlist statement types anywhere in the AST so write/DDL/admin statements
	// (including inside CTEs like WITH d AS (DELETE ... RETURNING *) SELECT ...)
	// are always rejected by default.
	if stmt, ok := node.(ast.Statement); ok {
		switch stmt.(type) {
		case *ast.SelectStatement, *ast.SetOperation,
			*ast.WithClause, *ast.CommonTableExpr,
			*ast.TableReference, *ast.WindowSpec:
		case *ast.ExplainStatement, *ast.ShowStatement, *ast.DescribeStatement:
			if stmt != v.root {
				return nil, errSQLDenied
			}
		default:
			return nil, errSQLDenied
		}
	}

	switch n := node.(type) {
	case *ast.SelectStatement:
		if n.For != nil || len(n.Settings) > 0 {
			return nil, errSQLDenied
		}
		if n.Extras != nil {
			if n.Extras.Into != nil ||
				strings.TrimSpace(n.Extras.OutputFormat) != "" ||
				n.Extras.ForOutput != nil ||
				len(n.Extras.QueryHints) > 0 {
				return nil, errSQLDenied
			}
		}
	case *ast.CommonTableExpr:
		if n.Statement != nil && !isReadOnlyQueryStmt(n.Statement) {
			return nil, errSQLDenied
		}
	case *ast.FunctionCall:
		if v.rules.checkFunction != nil && !v.rules.checkFunction(n.Name) {
			return nil, errSQLDenied
		}
	case *ast.TableReference:
		if n.TableFunc != nil && v.rules.checkFunction != nil && !v.rules.checkFunction(n.TableFunc.Name) {
			return nil, errSQLDenied
		}
		if v.rules.disallowCatalog && n.Name != "" && strings.Count(n.Name, ".") >= 2 {
			return nil, errSQLDenied
		}
	}
	return v, nil
}

func walkReadOnlyAST(root ast.Statement, rules sqlWalkRules) error {
	return ast.Walk(&readOnlyVisitor{root: root, rules: rules}, root)
}
