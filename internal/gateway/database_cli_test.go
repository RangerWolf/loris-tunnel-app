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

func TestDatabaseCLIInvocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("jumper uses a POSIX shell")
	}
	for _, tc := range []struct{ kind, env, output string }{
		{"mysql", "MYSQL_PWD", "one\tvalue\n1\ta\\tb\n"},
		{"doris", "MYSQL_PWD", "one\tvalue\n1\ta\\tb\n"},
		{"clickhouse", "CLICKHOUSE_PASSWORD", "{\"meta\":[{\"name\":\"one\",\"type\":\"UInt8\"},{\"name\":\"value\",\"type\":\"String\"}],\"data\":[[1,\"a\\tb\"]]}"},
		{"postgres", "PGPASSWORD", "one,value\n1,\"a\tb\"\n"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			const password = "secret $& ' \" spaces"
			const query = "SELECT 1"
			path := filepath.Join(t.TempDir(), "test-cli")
			// The fake native client verifies exactly what the remote shell
			// supplies via its environment and stdin, not command-line args.
			script := "#!/bin/sh\n" +
				"test \"$" + tc.env + "\" = " + shellQuote(password) + " || exit 1\n" +
				"IFS= read -r sql || exit 2\n" +
				"test \"$sql\" = 'SELECT 1;' || exit 3\n" +
				"printf %s " + shellQuote(tc.output) + "\n"
			if err := os.WriteFile(path, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			resource := Resource{Type: tc.kind, CLIPath: path, Username: "reader", Database: "test", TimeoutSeconds: 30, MaxRows: 1}
			target := model.Tunnel{RemoteHost: "db.example", RemotePort: 9000}
			cmd, input, marker, err := databaseInvocation(resource, target, password, query)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(cmd, password) || strings.Contains(cmd, query) {
				t.Fatal("password or SQL leaked into command")
			}
			process := exec.Command("sh", "-c", cmd)
			process.Stdin = strings.NewReader(input)
			output, err := process.Output()
			if err != nil {
				t.Fatalf("invoke: %v", err)
			}
			result, err := decodeDatabaseResult(tc.kind, string(output), marker, 1)
			if err != nil || len(result.Rows) != 1 || len(result.Rows[0]) != 2 ||
				result.Rows[0][0] == nil || *result.Rows[0][0] != "1" ||
				result.Rows[0][1] == nil || *result.Rows[0][1] != "a\tb" {
				t.Fatalf("result: %+v, %v", result, err)
			}
		})
		t.Run(tc.kind+"_empty_password", func(t *testing.T) {
			const query = "SELECT 1"
			path := filepath.Join(t.TempDir(), "test-cli-empty-pw")
			script := "#!/bin/sh\n" +
				"test -z \"${" + tc.env + "+x}\" || exit 1\n" +
				"IFS= read -r sql || exit 2\n" +
				"test \"$sql\" = 'SELECT 1;' || exit 3\n" +
				"printf %s " + shellQuote(tc.output) + "\n"
			if err := os.WriteFile(path, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			resource := Resource{Type: tc.kind, CLIPath: path, Username: "default", Database: "test", TimeoutSeconds: 30, MaxRows: 1}
			target := model.Tunnel{RemoteHost: "db.example", RemotePort: 9000}
			cmd, input, marker, err := databaseInvocation(resource, target, "", query)
			if err != nil {
				t.Fatal(err)
			}
			process := exec.Command("sh", "-c", cmd)
			process.Env = append(os.Environ(), tc.env+"=ambient-secret")
			process.Stdin = strings.NewReader(input)
			output, err := process.Output()
			if err != nil {
				t.Fatalf("invoke empty password: %v", err)
			}
			result, err := decodeDatabaseResult(tc.kind, string(output), marker, 1)
			if err != nil || len(result.Rows) != 1 || len(result.Rows[0]) != 2 {
				t.Fatalf("result: %+v, %v", result, err)
			}
		})
	}
}

func TestClickHouseHTTPInvocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("jumper uses a POSIX shell")
	}
	const jsonOutput = "{\"meta\":[{\"name\":\"one\",\"type\":\"UInt8\"},{\"name\":\"value\",\"type\":\"String\"}],\"data\":[[1,\"a\\tb\"]]}"
	for _, password := range []string{"", "secret $& ' \" \\ spaces"} {
		name := "with_password"
		if password == "" {
			name = "empty_password"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "curl")
			var script string
			if password == "" {
				script = "#!/bin/sh\n" +
					"IFS= read -r sql || exit 2\n" +
					"test \"$sql\" = 'SELECT 1' || exit 3\n" +
					"printf %s " + shellQuote(jsonOutput) + "\n"
			} else {
				escaped := strings.ReplaceAll(strings.ReplaceAll(password, "\\", "\\\\"), "\"", "\\\"")
				script = "#!/bin/sh\n" +
					"cfg=$(cat /dev/fd/3) || exit 1\n" +
					"test \"$cfg\" = " + shellQuote("header = \"X-ClickHouse-Key: "+escaped+"\"") + " || exit 4\n" +
					"IFS= read -r sql || exit 2\n" +
					"test \"$sql\" = 'SELECT 1' || exit 3\n" +
					"printf %s " + shellQuote(jsonOutput) + "\n"
			}
			if err := os.WriteFile(path, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			resource := Resource{Type: "clickhouse", CLIPath: path, Username: "default", Database: "analytics", TimeoutSeconds: 15, MaxRows: 1}
			target := model.Tunnel{RemoteHost: "34.86.58.182", RemotePort: 8123}
			cmd, input, marker, err := databaseInvocation(resource, target, password, "SELECT 1")
			if err != nil {
				t.Fatal(err)
			}
			if password != "" && strings.Contains(cmd, password) {
				t.Fatal("password leaked into command")
			}
			if !strings.Contains(cmd, "http://34.86.58.182:8123/?") || !strings.Contains(cmd, "default_format=JSONCompact") {
				t.Fatalf("unexpected curl endpoint in command: %s", cmd)
			}
			process := exec.Command("sh", "-c", cmd)
			process.Stdin = strings.NewReader(input)
			output, err := process.Output()
			if err != nil {
				t.Fatalf("invoke curl: %v", err)
			}
			result, err := decodeDatabaseResult("clickhouse", string(output), marker, 1)
			if err != nil || len(result.Rows) != 1 || len(result.Rows[0]) != 2 || *result.Rows[0][0] != "1" {
				t.Fatalf("result: %+v, %v", result, err)
			}
		})
	}
}

func TestDatabaseCLIValidationAndLimits(t *testing.T) {
	policy := Policy{Rules: sqlReadOperations}
	for _, kind := range []string{"mysql", "doris", "clickhouse", "postgres"} {
		for _, query := range []string{"SELECT 1; DELETE FROM events", "DELETE FROM events", "SELECT * FROM events INTO OUTFILE '/tmp/out'", "SELECT 1\n\\! id", "DROP TABLE events"} {
			if _, err := authorizedSQL(kind, "execute", query, "", policy); err == nil {
				t.Errorf("%s accepted %q", kind, query)
			}
		}
		if _, err := authorizedSQL(kind, "execute", "SELECT 1", "", Policy{Rules: []string{"SHOW"}}); err == nil {
			t.Errorf("%s bypassed policy", kind)
		}
		if _, err := authorizedSQL(kind, "describe_table", "", "events; DROP TABLE events", policy); err == nil {
			t.Errorf("%s accepted unsafe table", kind)
		}
	}
	for _, path := range []string{"mysql;id", "./mysql", "-x", "mysql --password=x"} {
		if _, err := databaseCLI(Resource{Type: "mysql", CLIPath: path}); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	result, err := decodeDatabaseResult("mysql", "n\n1\n2\n", "", 1)
	if err != nil || len(result.Rows) != 1 || !result.Truncated {
		t.Fatalf("row limit: %+v %v", result, err)
	}
	result, err = decodeDatabaseResult("postgres", "n,value\n1,NULLMARK\n", "NULLMARK", 1)
	if err != nil || len(result.Rows) != 1 || result.Rows[0][1] != nil {
		t.Fatalf("NULL handling: %+v %v", result, err)
	}
	if _, err := decodeDatabaseResult("mysql", "a\tb\n1\n", "", 1); err == nil {
		t.Fatal("malformed output accepted")
	}
}
