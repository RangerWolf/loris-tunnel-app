package gateway

import (
	"slices"
	"strings"
	"testing"
)

func TestDatabaseMetadataDiscoveryQueries(t *testing.T) {
	metaOnly := Policy{Type: "sql", Mode: "readonly", EnabledGroups: []string{"sql_meta"}}
	allDB := Policy{Type: "sql", Mode: "readonly", EnabledGroups: defaultDBReadonlyGroups()}
	queryOnly := Policy{Type: "sql", Mode: "readonly", EnabledGroups: []string{"sql_query"}}

	// list_databases across engines
	q, err := authorizedSQLWithOptions("mysql", databaseRequestOptions{Action: "list_databases"}, metaOnly)
	if err != nil || q != "SHOW DATABASES" {
		t.Fatalf("mysql list_databases = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("doris", databaseRequestOptions{Action: "list_databases"}, metaOnly)
	if err != nil || q != "SHOW DATABASES" {
		t.Fatalf("doris list_databases = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("clickhouse", databaseRequestOptions{Action: "list_databases"}, metaOnly)
	if err != nil || q != "SHOW DATABASES" {
		t.Fatalf("clickhouse list_databases = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("postgres", databaseRequestOptions{Action: "list_databases"}, metaOnly)
	if err != nil || !strings.Contains(q, "pg_database") {
		t.Fatalf("postgres list_databases = %q, %v", q, err)
	}
	if _, err := authorizedSQLWithOptions("mysql", databaseRequestOptions{Action: "list_databases"}, queryOnly); err == nil {
		t.Fatal("list_databases should require sql_meta")
	}

	// list_tables with and without database override
	q, err = authorizedSQLWithOptions("doris", databaseRequestOptions{Action: "list_tables", Database: "adx_prod"}, metaOnly)
	if err != nil || !strings.Contains(q, "table_schema = 'adx_prod'") || !strings.Contains(q, "table_comment") {
		t.Fatalf("doris list_tables with db = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("mysql", databaseRequestOptions{Action: "list_tables"}, metaOnly)
	if err != nil || !strings.Contains(q, "table_schema NOT IN") {
		t.Fatalf("mysql list_tables without db = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("clickhouse", databaseRequestOptions{Action: "list_tables", Database: "analytics"}, metaOnly)
	if err != nil || !strings.Contains(q, "system.tables") || !strings.Contains(q, "database = 'analytics'") {
		t.Fatalf("clickhouse list_tables = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("postgres", databaseRequestOptions{Action: "list_tables"}, metaOnly)
	if err != nil || !strings.Contains(q, "information_schema.tables") {
		t.Fatalf("postgres list_tables = %q, %v", q, err)
	}

	// Reject SQL injection in database override
	if _, err := authorizedSQLWithOptions("mysql", databaseRequestOptions{Action: "list_tables", Database: "adx' OR '1'='1"}, metaOnly); err == nil {
		t.Fatal("expected invalid database override to be rejected")
	}

	// Enhanced describe_table with comments and optional DDL
	q, err = authorizedSQLWithOptions("mysql", databaseRequestOptions{Action: "describe_table", Table: "orders", Database: "shop"}, metaOnly)
	if err != nil || q != "SHOW FULL COLUMNS FROM shop.orders" {
		t.Fatalf("mysql describe_table = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("doris", databaseRequestOptions{Action: "describe_table", Table: "ad_events", Database: "rtb", IncludeDDL: true}, metaOnly)
	if err != nil || q != "SHOW CREATE TABLE rtb.ad_events" {
		t.Fatalf("doris describe_table DDL = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("clickhouse", databaseRequestOptions{Action: "describe_table", Table: "impressions", IncludeDDL: true}, metaOnly)
	if err != nil || q != "SHOW CREATE TABLE impressions" {
		t.Fatalf("clickhouse describe_table DDL = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("postgres", databaseRequestOptions{Action: "describe_table", Table: "public.orders"}, metaOnly)
	if err != nil || !strings.Contains(q, "column_comment") || !strings.Contains(q, "table_schema = 'public'") {
		t.Fatalf("postgres describe_table = %q, %v", q, err)
	}

	// NoSQL list_databases / list_tables / describe_table
	q, err = authorizedSQLWithOptions("redis", databaseRequestOptions{Action: "list_tables", Pattern: "user", Limit: 50}, allDB)
	if err != nil || q != "SCAN 0 MATCH *user* COUNT 50" {
		t.Fatalf("redis list_tables = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("elasticsearch", databaseRequestOptions{Action: "list_tables"}, allDB)
	if err != nil || q != "GET /_cat/indices?format=json&s=index" {
		t.Fatalf("es list_tables = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("mongodb", databaseRequestOptions{Action: "list_databases"}, allDB)
	if err != nil || !strings.Contains(q, "listDatabases") {
		t.Fatalf("mongo list_databases = %q, %v", q, err)
	}
	q, err = authorizedSQLWithOptions("mongodb", databaseRequestOptions{Action: "describe_table", Table: "users", IncludeDDL: true}, allDB)
	if err != nil || !strings.Contains(q, "getIndexes") {
		t.Fatalf("mongo describe_table DDL = %q, %v", q, err)
	}

	// Filter & limit helper
	s := func(v string) *string { return &v }
	res := DatabaseResult{
		Success: true,
		Columns: []DatabaseColumn{{Name: "table_name"}, {Name: "table_comment"}},
		Rows: [][]*string{
			{s("ad_clicks"), s("Click events")},
			{s("ad_impressions"), s("Impression logs")},
			{s("ad_revenue"), s("Revenue daily")},
			{s("users"), s("Account table")},
		},
	}
	filtered := filterDatabaseResult(res, "AD_", 2)
	if len(filtered.Rows) != 2 || !filtered.Truncated {
		t.Fatalf("expected 2 filtered rows with Truncated=true, got len=%d truncated=%v", len(filtered.Rows), filtered.Truncated)
	}
	if *filtered.Rows[0][0] != "ad_clicks" || *filtered.Rows[1][0] != "ad_impressions" {
		t.Fatalf("unexpected filtered rows: %v", filtered.Rows)
	}

	// Decoding full metadata list (1000 tables) before filtering finds row #500.
	var sb strings.Builder
	sb.WriteString("table_name\n")
	for i := 1; i <= 1000; i++ {
		if i == 500 {
			sb.WriteString("target_orders_500\n")
		} else {
			sb.WriteString("other_table\n")
		}
	}
	decoded, err := decodeDatabaseResult("mysql", sb.String(), "", 10000)
	if err != nil {
		t.Fatalf("decodeDatabaseResult 1000 rows: %v", err)
	}
	matched := filterDatabaseResult(decoded, "target_orders", 100)
	if len(matched.Rows) != 1 || *matched.Rows[0][0] != "target_orders_500" || matched.Truncated {
		t.Fatalf("expected row #500 to match without truncation, got len=%d truncated=%v", len(matched.Rows), matched.Truncated)
	}

	// MongoDB list_tables JSON array expands to individual collection rows before filter & limit.
	mongoTablesRaw, err := decodeDatabaseResult("mongodb", `["alpha","orders_2025","orders_2026","orders_archive","users"]`, "", 10000)
	if err != nil {
		t.Fatalf("decode mongo list_tables: %v", err)
	}
	mongoTables := filterDatabaseResult(expandDatabaseListResult("mongodb", "list_tables", mongoTablesRaw), "orders", 2)
	if len(mongoTables.Rows) != 2 || !mongoTables.Truncated || *mongoTables.Rows[0][0] != "orders_2025" || *mongoTables.Rows[1][0] != "orders_2026" {
		t.Fatalf("unexpected mongo list_tables result: rows=%d truncated=%v", len(mongoTables.Rows), mongoTables.Truncated)
	}

	// MongoDB list_databases JSON object expands databases array before filter & limit.
	mongoDBsRaw, err := decodeDatabaseResult("mongodb", `{"databases":[{"name":"admin"},{"name":"app_prod"},{"name":"app_staging"}],"ok":1}`, "", 10000)
	if err != nil {
		t.Fatalf("decode mongo list_databases: %v", err)
	}
	mongoDBs := filterDatabaseResult(expandDatabaseListResult("mongodb", "list_databases", mongoDBsRaw), "app_", 1)
	if len(mongoDBs.Rows) != 1 || !mongoDBs.Truncated || *mongoDBs.Rows[0][0] != "app_prod" {
		t.Fatalf("unexpected mongo list_databases result: rows=%d truncated=%v", len(mongoDBs.Rows), mongoDBs.Truncated)
	}

	// Elasticsearch _cat/indices JSON array expands to one row per index before filter & limit.
	esRaw, err := decodeDatabaseResult("elasticsearch", `[{"health":"green","status":"open","index":"logs-2025","docs.count":"10","store.size":"1kb"},{"health":"green","status":"open","index":"logs-2026","docs.count":"20","store.size":"2kb"},{"health":"yellow","status":"open","index":"metrics-2026","docs.count":"5","store.size":"500b"}]`, "", 10000)
	if err != nil {
		t.Fatalf("decode es list_tables: %v", err)
	}
	esFiltered := filterDatabaseResult(expandDatabaseListResult("elasticsearch", "list_tables", esRaw), "logs-", 1)
	if len(esFiltered.Rows) != 1 || !esFiltered.Truncated || *esFiltered.Rows[0][0] != "logs-2025" {
		t.Fatalf("unexpected es list_tables result: rows=%d truncated=%v", len(esFiltered.Rows), esFiltered.Truncated)
	}
}

func TestRotateMCPTokenCleansLegacyKeys(t *testing.T) {
	svc, vault, _ := testService(t)

	_ = vault.Set(legacyProdMCPTokenKey, "legacy-prod-token")
	_ = vault.Set(svc.credentialKey("mcp"), "legacy-dev-token")

	if err := svc.RotateMCPToken(); err != nil {
		t.Fatalf("RotateMCPToken: %v", err)
	}
	if _, err := vault.Get(legacyProdMCPTokenKey); err == nil {
		t.Fatal("legacy prod MCP token key must be deleted after rotation")
	}
	if _, err := vault.Get(svc.credentialKey("mcp")); err == nil {
		t.Fatal("legacy env MCP token key must be deleted after rotation")
	}
	got, err := vault.Get(mcpTokenKey)
	if err != nil || got == "" || got == "legacy-prod-token" || got == "legacy-dev-token" {
		t.Fatalf("unexpected rotated token: %q, err=%v", got, err)
	}
}

func TestKubernetesReadonlyCommandGroup(t *testing.T) {
	// Default policy keeps kubernetes disabled (opt-in like sudo_dmesg).
	if slices.Contains(defaultReadonlyGroups(), "kubernetes") {
		t.Fatal("kubernetes group should be opt-in and disabled by default")
	}
	defaultPolicy := Policy{
		Type:          "ssh",
		Mode:          "readonly",
		EnabledGroups: defaultReadonlyGroups(),
		AllowPipeline: true,
	}
	if d := evaluatePolicyCommand(defaultPolicy, "kubectl get pods -A"); d.Allowed {
		t.Fatal("kubectl should be denied when kubernetes group is not enabled")
	}

	k8sPolicy := Policy{
		Type:          "ssh",
		Mode:          "readonly",
		EnabledGroups: append(defaultReadonlyGroups(), "kubernetes"),
		AllowPipeline: true,
	}

	allowed := []string{
		"kubectl get pods",
		"kubectl get pods -n prod -o wide",
		"kubectl -n prod get deploy,svc --show-labels",
		"kubectl get pod/api-01 -o yaml",
		"kubectl describe pod api-01 -n prod",
		"kubectl describe deploy/api -n prod",
		"kubectl logs api-01 -n prod --tail 100 --previous --timestamps",
		"kubectl logs deploy/api -c app --since 10m",
		"kubectl logs -n prod -l app=api --tail=50",
		"kubectl top pods -A --sort-by=memory",
		"kubectl top nodes",
		"kubectl rollout status deploy/api -n prod --watch=false",
		"kubectl rollout history deployment api -n prod",
		"kubectl cluster-info",
		"kubectl version --client -o json",
		"kubectl api-resources --namespaced=true",
		"kubectl config current-context",
		"kubectl config get-contexts -o name",
		"kubectl get pods -A | grep CrashLoop",
	}
	for _, cmd := range allowed {
		d := evaluatePolicyCommand(k8sPolicy, cmd)
		if !d.Allowed || d.Stages[0].Source.GroupID != "kubernetes" {
			t.Fatalf("expected allowed under kubernetes group: %q (decision=%+v)", cmd, d)
		}
	}

	denied := []string{
		"kubectl get secrets",
		"kubectl get secret/db-pass -o yaml",
		"kubectl get pods,secrets -A",
		"kubectl describe secret db-pass",
		"kubectl get configmap app-cfg -o yaml",
		"kubectl get cm -n prod",
		"kubectl get sa -A",
		"kubectl get pods -w",
		"kubectl get pods --watch",
		"kubectl logs -f api-01",
		"kubectl logs --follow api-01",
		"kubectl exec -it api-01 -- sh",
		"kubectl delete pod api-01",
		"kubectl apply -f deploy.yaml",
		"kubectl patch deploy api -p '{}'",
		"kubectl scale deploy api --replicas=0",
		"kubectl rollout restart deploy/api",
		"kubectl rollout undo deploy/api",
		"kubectl port-forward pod/api-01 8080:80",
		"kubectl proxy",
		"kubectl cp api-01:/etc/passwd /tmp/p",
		"kubectl debug api-01",
		"kubectl drain node-1",
		"kubectl config view",
		"kubectl config view --raw",
		"kubectl config use-context prod",
		"kubectl cluster-info dump",
		"kubectl --kubeconfig /tmp/kube get pods",
		"kubectl --as system:admin get pods",
		"kubectl --token secret-tok get pods",
		"kubectl get pods --kubeconfig=/tmp/kube",
		"kubectl get pods -f pod.yaml",
	}
	for _, cmd := range denied {
		d := evaluatePolicyCommand(k8sPolicy, cmd)
		if d.Allowed {
			t.Fatalf("expected denied under kubernetes group: %q (decision=%+v)", cmd, d)
		}
	}
}
