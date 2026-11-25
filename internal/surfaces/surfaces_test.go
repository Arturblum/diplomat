package surfaces

import (
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/message"
)

func find(ss []message.Surface, kind, key string) *message.Surface {
	for i := range ss {
		if ss[i].Kind == kind && ss[i].Key == key {
			return &ss[i]
		}
	}
	return nil
}

func diff(path string, removed, added []string, status string) FileDiff {
	return FileDiff{Path: path, Status: status, Removed: removed, Added: added}
}

func TestSignificance(t *testing.T) {
	cases := []struct {
		name       string
		files      []FileDiff
		kind, key  string
		wantSig    string // "" means the surface must not exist (suppressed or undetected)
		wantFileIn bool   // a file surface (always internal) should exist
	}{
		{"go: exported func removed is breaking",
			[]FileDiff{diff("pay/gw.go", []string{"func (g *Gateway) Refund(id string) error {"}, nil, "modify")},
			"symbol", "Gateway.Refund", "breaking", true},
		{"go: exported signature change is breaking",
			[]FileDiff{diff("pay/gw.go", []string{"func Charge(id string) error {"}, []string{"func Charge(id string, cents int64) error {"}, "modify")},
			"symbol", "Charge", "breaking", true},
		{"go: new exported func is additive",
			[]FileDiff{diff("pay/gw.go", nil, []string{"func Void(id string) error {"}, "modify")},
			"symbol", "Void", "additive", true},
		{"go: unexported func change is internal (no symbol surface)",
			[]FileDiff{diff("pay/gw.go", []string{"func helper(id string) error {"}, []string{"func helper(id string, x int) error {"}, "modify")},
			"symbol", "helper", "", true},
		{"go: body-only change has no symbol surface",
			[]FileDiff{diff("pay/gw.go", []string{"\treturn nil"}, []string{"\treturn errors.New(\"x\")"}, "modify")},
			"symbol", "Charge", "", true},
		{"formatting and comments only: nothing at all",
			[]FileDiff{diff("pay/gw.go", []string{"x := 1", "// old comment"}, []string{"    x := 1", "// new comment"}, "modify")},
			"file", "pay/gw.go", "", false},
		{"a function moved to another file is not breaking",
			[]FileDiff{diff("a.go", []string{"func Charge(id string) error {"}, nil, "modify"), diff("b.go", nil, []string{"func Charge(id string) error {"}, "modify")},
			"symbol", "Charge", "", true},
		{"c#: interface method signature change is breaking",
			[]FileDiff{diff("src/IPaymentGateway.cs", []string{"    Task Refund(string orderId);"}, []string{"    Task Refund(string orderId, long minor);"}, "modify")},
			"symbol", "IPaymentGateway.Refund", "breaking", true},
		{"c#: private method is not a surface",
			[]FileDiff{diff("src/Svc.cs", nil, []string{"    private void Log(string m)"}, "modify")},
			"symbol", "Svc.Log", "", true},
		{"c#: public method added is additive",
			[]FileDiff{diff("src/Svc.cs", nil, []string{"    public async Task<int> Count(string id)"}, "modify")},
			"symbol", "Svc.Count", "additive", true},
		{"ts: exported function removed is breaking",
			[]FileDiff{diff("src/api.ts", []string{"export async function getOrder(id: string) {"}, nil, "modify")},
			"symbol", "getOrder", "breaking", true},
		{"python: public def removed is breaking",
			[]FileDiff{diff("pkg/orders.py", []string{"def total(order):"}, nil, "modify")},
			"symbol", "total", "breaking", true},
		{"route added is additive",
			[]FileDiff{diff("src/OrdersController.cs", nil, []string{`    [HttpPost("orders/{id}/refund")]`}, "modify")},
			"route", "POST /orders/{id}/refund", "additive", true},
		{"route removed is breaking",
			[]FileDiff{diff("main.go", []string{`	mux.HandleFunc("GET /v1/orders", list)`}, nil, "modify")},
			"route", "GET /v1/orders", "breaking", true},
		{"sql: drop table is breaking",
			[]FileDiff{diff("db/migrations/0007.sql", nil, []string{"DROP TABLE legacy_orders;"}, "add")},
			"schema", "table:legacy_orders", "breaking", true},
		{"sql: alter table add column is additive",
			[]FileDiff{diff("db/migrations/0008.sql", nil, []string{"ALTER TABLE orders ADD COLUMN currency TEXT;"}, "add")},
			"schema", "table:orders", "additive", true},
		{"sql: a new migration file is announced",
			[]FileDiff{diff("db/migrations/0008.sql", nil, []string{"SELECT 1;"}, "add")},
			"schema", "migration:db/migrations/0008.sql", "additive", true},
		{"config: key removed is breaking",
			[]FileDiff{diff("appsettings.json", []string{`  "Payments": "x",`, `  "RetryCount": 3,`}, []string{`  "Payments": "x",`}, "modify")},
			"config", "RetryCount", "breaking", true},
		{"config: key added is additive",
			[]FileDiff{diff("appsettings.json", nil, []string{`  "Currency": "EUR",`}, "modify")},
			"config", "Currency", "additive", true},
		{"config: only a value changed stays additive",
			[]FileDiff{diff("appsettings.json", []string{`  "RetryCount": 3,`}, []string{`  "RetryCount": 5,`}, "modify")},
			"config", "RetryCount", "additive", true},
		{"env example: new variable is additive",
			[]FileDiff{diff(".env.example", nil, []string{"STRIPE_MODE=test"}, "modify")},
			"config", "env:STRIPE_MODE", "additive", true},
		{"dependency: major bump is breaking",
			[]FileDiff{diff("Api.csproj", []string{`<PackageReference Include="Polly" Version="7.2.4" />`}, []string{`<PackageReference Include="Polly" Version="8.4.0" />`}, "modify")},
			"dependency", "nuget:Polly", "breaking", true},
		{"dependency: minor bump is additive",
			[]FileDiff{diff("go.mod", []string{"\tgolang.org/x/net v0.20.0"}, []string{"\tgolang.org/x/net v0.21.0"}, "modify")},
			"dependency", "go:golang.org/x/net", "additive", true},
		{"dependency: removed is breaking",
			[]FileDiff{diff("package.json", []string{`    "zod": "^3.22.0",`}, nil, "modify")},
			"dependency", "npm:zod", "breaking", true},
		{"infra: CI change is announced",
			[]FileDiff{diff(".gitlab-ci.yml", nil, []string{"deploy:"}, "modify")},
			"infra", "ci:.gitlab-ci.yml", "additive", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ss := Detect(c.files, nil)
			got := find(ss, c.kind, c.key)
			switch {
			case c.wantSig == "" && got != nil && got.Sig != "internal":
				t.Fatalf("expected no non-internal surface, got %+v", *got)
			case c.wantSig != "" && (got == nil || got.Sig != c.wantSig):
				t.Fatalf("want %s %s=%s, got %+v (all: %+v)", c.kind, c.key, c.wantSig, got, ss)
			}
			if c.wantFileIn && find(ss, "file", c.files[0].Path) == nil {
				t.Fatal("file surface missing")
			}
			for _, s := range ss {
				if err := message.ValidSurface(s); err != nil {
					t.Fatalf("detector produced a surface that fails the wire grammar: %+v: %v", s, err)
				}
			}
		})
	}
}

func TestParseDiff(t *testing.T) {
	out := "diff --git a/x.go b/x.go\nindex 1..2 100644\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-func A() {}\n+func B() {}\n" +
		"diff --git a/new.txt b/new.txt\nnew file mode 100644\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1 @@\n+hi\n" +
		"diff --git a/gone.txt b/gone.txt\ndeleted file mode 100644\n--- a/gone.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-bye\n" +
		"diff --git a/img.png b/img.png\nBinary files a/img.png and b/img.png differ\n"
	fs := ParseDiff(out)
	if len(fs) != 3 || fs[0].Path != "x.go" || fs[1].Status != "add" || fs[2].Status != "remove" || fs[2].Path != "gone.txt" {
		t.Fatalf("%+v", fs)
	}
}

func TestFindUses(t *testing.T) {
	contents := map[string]string{
		"src/OrderService.cs": "public class OrderService {\n  private readonly IPaymentGateway _g;\n  void Cancel() { _g.Refund(id); }\n}",
		"src/Other.cs":        "class Other { void Refund() {} }", // same method name, unrelated type
		"src/sql.cs":          "var q = \"SELECT * FROM orders\";",
	}
	u := FindUses(contents, message.Surface{Kind: "symbol", Key: "IPaymentGateway.Refund", Change: "modify"})
	if len(u) != 1 || u[0].File != "src/OrderService.cs" || u[0].Line != 3 {
		t.Fatalf("uses: %+v", u)
	}
	if u := FindUses(contents, message.Surface{Kind: "schema", Key: "table:orders", Change: "modify"}); len(u) != 1 || u[0].File != "src/sql.cs" {
		t.Fatalf("table uses: %+v", u)
	}
	if u := FindUses(contents, message.Surface{Kind: "symbol", Key: "Go", Change: "modify"}); u != nil {
		t.Fatal("very short unqualified names must not be searched")
	}
}
