package gateway

import (
	"slices"
	"strings"
)

var dbReadonlyGroups = []ReadonlyGroup{
	{"sql_query", "SELECT, WITH, UNION"},
	{"sql_meta", "SHOW DATABASES/TABLES/COLUMNS/CREATE/INDEX, DESCRIBE, EXPLAIN"},
	{"redis_read", "PING, GET, MGET, EXISTS, TYPE, TTL, HGET/HGETALL, LRANGE, SMEMBERS, ZRANGE, SCAN, DBSIZE, INFO"},
	{"es_read", "GET /_search, /_count, /_cat/*, /_mapping, /_settings, /_cluster/health, POST /_search"},
	{"mongo_read", "find, findOne, countDocuments, distinct, aggregate (read-only), getCollectionNames, stats, explain"},
}

func defaultDBReadonlyGroups() []string {
	out := make([]string, 0, len(dbReadonlyGroups))
	for _, group := range dbReadonlyGroups {
		out = append(out, group.ID)
	}
	return out
}

func validDBReadonlyGroup(id string) bool {
	return slices.ContainsFunc(dbReadonlyGroups, func(g ReadonlyGroup) bool { return g.ID == id })
}

func dbGroupsFromSQLRules(rules []string) []string {
	var groups []string
	for _, op := range rules {
		switch strings.ToUpper(strings.TrimSpace(op)) {
		case "SELECT":
			if !slices.Contains(groups, "sql_query") {
				groups = append(groups, "sql_query")
			}
		case "SHOW", "DESCRIBE", "EXPLAIN":
			if !slices.Contains(groups, "sql_meta") {
				groups = append(groups, "sql_meta")
			}
		}
	}
	return groups
}

func sqlRulesFromDBGroups(groups []string) []string {
	var rules []string
	if slices.Contains(groups, "sql_query") {
		rules = append(rules, "SELECT")
	}
	if slices.Contains(groups, "sql_meta") {
		rules = append(rules, "SHOW", "DESCRIBE", "EXPLAIN")
	}
	return rules
}

func effectiveDBGroups(p Policy) []string {
	if len(p.EnabledGroups) > 0 {
		return p.EnabledGroups
	}
	if p.ID == "sql-readonly" {
		return defaultDBReadonlyGroups()
	}
	return dbGroupsFromSQLRules(p.Rules)
}

func dbGroupEnabled(p Policy, groupID string) bool {
	return slices.Contains(effectiveDBGroups(p), groupID)
}

func dbSQLOperationAllowed(p Policy, operation string) bool {
	op := strings.ToUpper(strings.TrimSpace(operation))
	if len(p.EnabledGroups) > 0 {
		switch op {
		case "SELECT":
			return slices.Contains(p.EnabledGroups, "sql_query")
		case "SHOW", "DESCRIBE", "EXPLAIN":
			return slices.Contains(p.EnabledGroups, "sql_meta")
		}
	}
	if slices.Contains(p.Rules, op) {
		return true
	}
	return dbCustomCommandAllowed(p, op)
}

func dbCustomCommandAllowed(p Policy, command string) bool {
	target := strings.ToUpper(strings.TrimSpace(command))
	if target == "" {
		return false
	}
	for _, category := range p.CustomCategories {
		for _, allowed := range category.Commands {
			if strings.EqualFold(strings.TrimSpace(allowed), target) {
				return true
			}
		}
	}
	return false
}
