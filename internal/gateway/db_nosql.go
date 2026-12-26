package gateway

import (
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
)

var (
	esIndexPattern   = regexp.MustCompile(`^[A-Za-z0-9_.*-]+$`)
	mongoCallPattern = regexp.MustCompile(`^db(?:\.[A-Za-z_][A-Za-z0-9_]*|\s*\.\s*getCollection\s*\(\s*['"][A-Za-z0-9_.-]+['"]\s*\))?\s*\.\s*([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
)

var redisReadOnlyCommands = map[string]bool{
	"PING": true, "ECHO": true,
	"GET": true, "MGET": true, "GETRANGE": true, "STRLEN": true, "GETBIT": true, "BITCOUNT": true, "BITPOS": true,
	"EXISTS": true, "TYPE": true, "TTL": true, "PTTL": true, "EXPIRETIME": true, "PEXPIRETIME": true,
	"HGET": true, "HMGET": true, "HGETALL": true, "HLEN": true, "HKEYS": true, "HVALS": true, "HEXISTS": true, "HSTRLEN": true,
	"LRANGE": true, "LLEN": true, "LINDEX": true, "LPOS": true,
	"SMEMBERS": true, "SCARD": true, "SISMEMBER": true, "SMISMEMBER": true, "SRANDMEMBER": true, "SINTER": true, "SUNION": true, "SDIFF": true,
	"ZRANGE": true, "ZREVRANGE": true, "ZRANGEBYSCORE": true, "ZREVRANGEBYSCORE": true, "ZRANGEBYLEX": true, "ZREVRANGEBYLEX": true,
	"ZCARD": true, "ZSCORE": true, "ZMSCORE": true, "ZCOUNT": true, "ZLEXCOUNT": true, "ZRANK": true, "ZREVRANK": true,
	"SCAN": true, "HSCAN": true, "SSCAN": true, "ZSCAN": true,
	"DBSIZE": true, "INFO": true, "TIME": true, "ROLE": true, "LASTSAVE": true,
	"XRANGE": true, "XREVRANGE": true, "XLEN": true, "XPENDING": true,
	"PFCOUNT": true, "GEOPOS": true, "GEODIST": true, "GEOHASH": true, "GEOSEARCH": true,
	"JSON.GET": true, "JSON.MGET": true, "JSON.TYPE": true, "JSON.STRLEN": true, "JSON.ARRLEN": true, "JSON.OBJLEN": true, "JSON.OBJKEYS": true,
	"FT.SEARCH": true, "FT.AGGREGATE": true, "FT.INFO": true, "FT._LIST": true,
}

var redisReadOnlySubcommands = map[string]map[string]bool{
	"MEMORY":  {"USAGE": true, "STATS": true, "DOCTOR": true},
	"OBJECT":  {"ENCODING": true, "IDLETIME": true, "REFCOUNT": true, "FREQ": true},
	"CLUSTER": {"INFO": true, "NODES": true, "SLOTS": true, "SHARDS": true},
	"CLIENT":  {"LIST": true, "INFO": true, "ID": true},
	"SLOWLOG": {"GET": true, "LEN": true},
	"XINFO":   {"STREAM": true, "GROUPS": true, "CONSUMERS": true},
	"MODULE":  {"LIST": true},
	"COMMAND": {"COUNT": true, "INFO": true},
}

func parseRedisTokens(line string) ([]string, error) {
	if strings.ContainsAny(line, "\r\n\x00") {
		return nil, errSQLSyntax
	}
	var tokens []string
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	hasToken := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			hasToken = true
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			hasToken = true
			continue
		}
		if inDouble {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDouble = false
			} else {
				cur.WriteByte(ch)
			}
			hasToken = true
			continue
		}
		switch ch {
		case ' ', '\t':
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		case '\'':
			inSingle = true
			hasToken = true
		case '"':
			inDouble = true
			hasToken = true
		case '\\':
			escaped = true
			hasToken = true
		default:
			cur.WriteByte(ch)
			hasToken = true
		}
	}
	if inSingle || inDouble || escaped {
		return nil, errSQLSyntax
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	if len(tokens) == 0 {
		return nil, errSQLSyntax
	}
	return tokens, nil
}

func validateRedis(query string, policy Policy) (string, error) {
	trimmed := strings.TrimSpace(query)
	tokens, err := parseRedisTokens(trimmed)
	if err != nil {
		return "", err
	}
	cmd := strings.ToUpper(tokens[0])
	allowed := false
	if dbGroupEnabled(policy, "redis_read") {
		if redisReadOnlyCommands[cmd] {
			allowed = true
		} else if len(tokens) >= 2 {
			if subs, ok := redisReadOnlySubcommands[cmd]; ok && subs[strings.ToUpper(tokens[1])] {
				allowed = true
			}
		}
	}
	if !allowed && dbCustomCommandAllowed(policy, cmd) {
		allowed = true
	}
	if !allowed {
		return "", errSQLDenied
	}
	return trimmed, nil
}

type esRequest struct {
	Method string
	Path   string
	Body   string
}

func parseElasticsearchRequest(query string) (esRequest, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return esRequest{}, errSQLSyntax
	}
	firstLine := trimmed
	body := ""
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		firstLine = strings.TrimSpace(trimmed[:idx])
		body = strings.TrimSpace(trimmed[idx+1:])
	}
	fields := strings.Fields(firstLine)
	method := "GET"
	reqPath := ""
	switch len(fields) {
	case 1:
		reqPath = fields[0]
	case 2:
		method = strings.ToUpper(fields[0])
		reqPath = fields[1]
	default:
		return esRequest{}, errSQLSyntax
	}
	if !strings.HasPrefix(reqPath, "/") || strings.HasPrefix(reqPath, "//") || strings.Contains(reqPath, "..") || strings.ContainsAny(reqPath, " \t\r\n") {
		return esRequest{}, errSQLSyntax
	}
	if body != "" && !json.Valid([]byte(body)) {
		return esRequest{}, errSQLSyntax
	}
	return esRequest{Method: method, Path: reqPath, Body: body}, nil
}

func isESReadOnlyPostPath(reqPath string) bool {
	clean := reqPath
	if idx := strings.IndexByte(clean, '?'); idx >= 0 {
		clean = clean[:idx]
	}
	clean = strings.TrimSuffix(clean, "/")
	for _, suffix := range []string{"/_search", "/_count", "/_msearch", "/_validate/query", "/_explain", "/_sql"} {
		if clean == suffix || strings.HasSuffix(clean, suffix) {
			return true
		}
	}
	return false
}

func validateElasticsearch(query string, policy Policy) (string, error) {
	req, err := parseElasticsearchRequest(query)
	if err != nil {
		return "", err
	}
	allowed := false
	if dbGroupEnabled(policy, "es_read") {
		if req.Method == "GET" || req.Method == "HEAD" {
			allowed = true
		} else if req.Method == "POST" && isESReadOnlyPostPath(req.Path) {
			allowed = true
		}
	}
	if !allowed && dbCustomCommandAllowed(policy, req.Method) {
		allowed = true
	}
	if !allowed {
		return "", errSQLDenied
	}
	if req.Body != "" {
		return req.Method + " " + req.Path + "\n" + req.Body, nil
	}
	return req.Method + " " + req.Path, nil
}

var mongoReadOnlyMethods = map[string]bool{
	"find": true, "findone": true, "count": true, "countdocuments": true, "estimateddocumentcount": true,
	"distinct": true, "aggregate": true, "getcollectionnames": true, "getcollectioninfos": true,
	"stats": true, "datasize": true, "storagesize": true, "totalindexsize": true, "getindexes": true,
	"explain": true, "version": true, "getname": true, "serverstatus": true, "hostinfo": true,
}

func validateMongoDB(query string, policy Policy) (string, error) {
	trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(query), ";"))
	if trimmed == "" || strings.ContainsAny(trimmed, ";\x00") {
		return "", errSQLSyntax
	}
	lower := strings.ToLower(trimmed)
	for _, forbidden := range []string{"require(", "load(", "eval(", "function(", "import(", "process.", "quit(", "exit(", "sleep(", "$out", "$merge"} {
		if strings.Contains(lower, forbidden) {
			return "", errSQLDenied
		}
	}
	match := mongoCallPattern.FindStringSubmatch(trimmed)
	if match == nil {
		return "", errSQLDenied
	}
	method := strings.ToLower(match[1])
	allowed := false
	if dbGroupEnabled(policy, "mongo_read") && mongoReadOnlyMethods[method] {
		allowed = true
	}
	if !allowed && dbCustomCommandAllowed(policy, match[1]) {
		allowed = true
	}
	if !allowed {
		return "", errSQLDenied
	}
	return trimmed, nil
}

func esCurlEndpoint(host, port string, tls bool, reqPath string) string {
	scheme := "http"
	if tls {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port) + reqPath
}

func decodeSingleTextColumn(colName, output string, maxRows int, splitLines bool) (DatabaseResult, error) {
	result := DatabaseResult{
		Success: true,
		Columns: []DatabaseColumn{{Name: colName}},
	}
	if !splitLines {
		val := strings.TrimSpace(output)
		result.Rows = [][]*string{{&val}}
		return result, nil
	}
	trimmed := strings.TrimSuffix(output, "\n")
	if trimmed == "" {
		return result, nil
	}
	lines := strings.Split(trimmed, "\n")
	for _, line := range lines {
		if len(result.Rows) >= maxRows {
			result.Truncated = true
			break
		}
		v := strings.TrimSuffix(line, "\r")
		result.Rows = append(result.Rows, []*string{&v})
	}
	return result, nil
}

func isValidRedisDBIndex(db string) bool {
	if db == "" {
		return false
	}
	n, err := strconv.Atoi(db)
	return err == nil && n >= 0 && n <= 1024
}

func verifyNoSQLResult(kind string, result DatabaseResult) error {
	switch kind {
	case "redis":
		if len(result.Rows) == 0 || len(result.Rows[0]) == 0 || result.Rows[0][0] == nil || !strings.EqualFold(strings.TrimSpace(*result.Rows[0][0]), "PONG") {
			return errors.New("CONNECTION_FAILED")
		}
	case "elasticsearch":
		if len(result.Rows) == 0 || len(result.Rows[0]) == 0 || result.Rows[0][0] == nil || !json.Valid([]byte(*result.Rows[0][0])) {
			return errors.New("CONNECTION_FAILED")
		}
	case "mongodb":
		if len(result.Rows) == 0 || len(result.Rows[0]) == 0 || result.Rows[0][0] == nil {
			return errors.New("CONNECTION_FAILED")
		}
		raw := strings.TrimSpace(*result.Rows[0][0])
		if !strings.Contains(raw, `"ok":1`) && !strings.Contains(raw, `"ok": 1`) && !strings.Contains(raw, `ok: 1`) {
			return errors.New("CONNECTION_FAILED")
		}
	}
	return nil
}
