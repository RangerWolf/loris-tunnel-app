package gateway

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"loris-tunnel/internal/model"
)

func TestNoSQLReadOnlyValidationAndCustomCategories(t *testing.T) {
	defaultPolicy := Policy{
		ID:            "sql-readonly",
		Type:          "sql",
		Mode:          "readonly",
		EnabledGroups: defaultDBReadonlyGroups(),
	}

	// Redis allowed
	for _, q := range []string{
		"PING", "GET user:1", "MGET a b", "HGETALL session:1", "LRANGE list 0 10",
		"SCAN 0 MATCH user:* COUNT 100", "TTL user:1", "DBSIZE", "INFO memory",
		"MEMORY USAGE user:1", "CLUSTER NODES", "JSON.GET doc $",
	} {
		if _, err := authorizedSQL("redis", "execute", q, "", defaultPolicy); err != nil {
			t.Errorf("redis rejected valid query %q: %v", q, err)
		}
	}
	// Redis denied
	for _, q := range []string{
		"SET a 1", "DEL a", "FLUSHDB", "FLUSHALL", "KEYS *", "EVAL 'return 1' 0", "CONFIG SET maxmemory 0", "GET a\nDEL b",
	} {
		if _, err := authorizedSQL("redis", "execute", q, "", defaultPolicy); err == nil {
			t.Errorf("redis accepted unsafe query %q", q)
		}
	}
	// Redis custom category allows user-approved command (e.g. KEYS)
	customPolicy := Policy{
		ID:            "custom-db",
		Type:          "sql",
		Mode:          "readonly",
		EnabledGroups: []string{"redis_read"},
		CustomCategories: []CustomCategory{
			{ID: "c1", Name: "Redis Extra", Commands: []string{"KEYS"}},
		},
	}
	if _, err := authorizedSQL("redis", "execute", "KEYS user:*", "", customPolicy); err != nil {
		t.Fatalf("redis custom category rejected KEYS: %v", err)
	}
	if _, err := authorizedSQL("redis", "execute", "FLUSHDB", "", customPolicy); err == nil {
		t.Fatal("redis custom category accepted FLUSHDB")
	}

	// Elasticsearch allowed
	for _, q := range []string{
		"GET /_cluster/health",
		"GET /_cat/indices?v",
		"/_mapping",
		"POST /logs-*/_search\n{\"size\":10,\"query\":{\"match_all\":{}}}",
		"POST /_count\n{\"query\":{\"match_all\":{}}}",
	} {
		if _, err := authorizedSQL("elasticsearch", "execute", q, "", defaultPolicy); err != nil {
			t.Errorf("es rejected valid query %q: %v", q, err)
		}
	}
	// Elasticsearch denied
	for _, q := range []string{
		"DELETE /logs-2026",
		"PUT /logs/_doc/1\n{\"a\":1}",
		"POST /logs/_delete_by_query\n{\"query\":{\"match_all\":{}}}",
		"POST /_bulk\n{}",
		"GET /../secret",
	} {
		if _, err := authorizedSQL("elasticsearch", "execute", q, "", defaultPolicy); err == nil {
			t.Errorf("es accepted unsafe query %q", q)
		}
	}

	// MongoDB allowed
	for _, q := range []string{
		"db.users.find({active: true}).limit(10)",
		"db.users.findOne({_id: 1})",
		"db.users.countDocuments({})",
		"db.users.aggregate([{$match: {ok: 1}}, {$limit: 5}])",
		"db.getCollectionNames()",
		"db.stats()",
	} {
		if _, err := authorizedSQL("mongodb", "execute", q, "", defaultPolicy); err != nil {
			t.Errorf("mongo rejected valid query %q: %v", q, err)
		}
	}
	// MongoDB denied
	for _, q := range []string{
		"db.users.drop()",
		"db.users.deleteMany({})",
		"db.users.insertOne({a: 1})",
		"db.users.aggregate([{$out: 'other'}])",
		"db.users.aggregate([{$merge: 'other'}])",
		"db.users.find(); db.users.drop()",
		"require('child_process')",
	} {
		if _, err := authorizedSQL("mongodb", "execute", q, "", defaultPolicy); err == nil {
			t.Errorf("mongo accepted unsafe query %q", q)
		}
	}
}

func TestNoSQLCLIInvocations(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("jumper uses a POSIX shell")
	}

	t.Run("redis", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "redis-cli")
		script := "#!/bin/sh\ntest \"$REDISCLI_AUTH\" = 'redis-pw' || exit 1\nIFS= read -r cmd || exit 2\ntest \"$cmd\" = 'PING' || exit 3\nprintf 'PONG\\n'\n"
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		cmd, input, _, err := databaseInvocation(Resource{Type: "redis", CLIPath: path, Database: "0", TimeoutSeconds: 15, MaxRows: 10}, model.Tunnel{RemoteHost: "10.0.0.1", RemotePort: 6379}, "redis-pw", "PING")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(cmd, "redis-pw") {
			t.Fatal("redis password leaked into command")
		}
		proc := exec.Command("sh", "-c", cmd)
		proc.Stdin = strings.NewReader(input)
		out, err := proc.Output()
		if err != nil {
			t.Fatalf("redis invoke: %v", err)
		}
		res, err := decodeDatabaseResult("redis", string(out), "", 10)
		if err != nil || verifyNoSQLResult("redis", res) != nil {
			t.Fatalf("redis decode/verify: %+v %v", res, err)
		}
	})

	t.Run("elasticsearch", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "curl")
		script := "#!/bin/sh\ncfg=$(cat /dev/fd/3) || exit 1\ntest \"$cfg\" = 'user = \"elastic:es-pw\"' || exit 2\nprintf '{\"status\":\"green\"}\\n'\n"
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		cmd, input, _, err := databaseInvocation(Resource{Type: "elasticsearch", CLIPath: path, Username: "elastic", TimeoutSeconds: 15, MaxRows: 10}, model.Tunnel{RemoteHost: "10.0.0.2", RemotePort: 9200}, "es-pw", "GET /_cluster/health")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(cmd, "es-pw") {
			t.Fatal("es password leaked into command")
		}
		proc := exec.Command("sh", "-c", cmd)
		proc.Stdin = strings.NewReader(input)
		out, err := proc.Output()
		if err != nil {
			t.Fatalf("es invoke: %v", err)
		}
		res, err := decodeDatabaseResult("elasticsearch", string(out), "", 10)
		if err != nil || verifyNoSQLResult("elasticsearch", res) != nil {
			t.Fatalf("es decode/verify: %+v %v", res, err)
		}
	})

	t.Run("mongodb", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "mongosh")
		script := "#!/bin/sh\nIFS= read -r js || exit 2\nprintf '{\"ok\":1}\\n'\n"
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		cmd, input, _, err := databaseInvocation(Resource{Type: "mongodb", CLIPath: path, Database: "admin", TimeoutSeconds: 15, MaxRows: 10}, model.Tunnel{RemoteHost: "10.0.0.3", RemotePort: 27017}, "", "JSON.stringify(db.runCommand({ ping: 1 }))")
		if err != nil {
			t.Fatal(err)
		}
		proc := exec.Command("sh", "-c", cmd)
		proc.Stdin = strings.NewReader(input)
		out, err := proc.Output()
		if err != nil {
			t.Fatalf("mongo invoke: %v", err)
		}
		res, err := decodeDatabaseResult("mongodb", string(out), "", 10)
		if err != nil || verifyNoSQLResult("mongodb", res) != nil {
			t.Fatalf("mongo decode/verify: %+v %v", res, err)
		}
	})
}
