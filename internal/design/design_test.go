package design_test

import (
	"strings"
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/design"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/surfaces"
	"github.com/Arturblum/agent-diplomat/internal/testkit"
)

const adr0003 = `---
id: ADR-0003
title: Money is stored as decimal
status: accepted
topics: [persistence/money]
governs: [symbol:Money*]
---
# ADR-0003: Money is stored as decimal
We store and pass money as decimal.
`

var seed = map[string]string{
	"docs/decisions/0003-money-as-decimal.md": adr0003,
	"docs/specs/payments.md":                  "# Payments spec\nAll monetary amounts are exchanged as integer minor units (ISO 4217 exponent).\n",
	"src/Payments/IPaymentGateway.cs":         "namespace Payments;\npublic interface IPaymentGateway\n{\n    Task Charge(string orderId, decimal amount);\n    Task Refund(string orderId);\n}\n",
	"src/Orders/OrderService.cs":              "using Payments;\nnamespace Orders;\npublic class OrderService\n{\n    private readonly IPaymentGateway _gateway;\n    public OrderService(IPaymentGateway gateway) { _gateway = gateway; }\n    public async Task Cancel(string orderId)\n    {\n        await _gateway.Refund(orderId);\n        // SELECT * FROM orders WHERE id = @id\n    }\n}\n",
	"src/Orders/OrderReport.cs":               "namespace Orders;\npublic class OrderReport\n{\n    public string Render(string orderId)\n    {\n        return \"report \" + orderId;\n    }\n}\n",
	"config/.env":                             "PLACEHOLDER_NOT_A_SECRET=1\n",
}

// The demo scenario at the level of working sets: Dana makes a breaking change, an additive
// schema change and an internal edit. Arthur uses her interface and edits the same report file.
func TestForecastBreakingVersusInternal(t *testing.T) {
	w := testkit.New(t, seed)
	a, b := w.A, w.B
	testkit.Git(t, b.Dir, "checkout", "-b", "feat/refund")
	testkit.Write(t, b.Dir, "src/Payments/IPaymentGateway.cs", strings.Replace(seed["src/Payments/IPaymentGateway.cs"], "Task Refund(string orderId);", "Task Refund(string orderId, long amountMinor);", 1))
	testkit.Write(t, b.Dir, "src/Orders/OrderReport.cs", strings.Replace(seed["src/Orders/OrderReport.cs"], `"report " + orderId`, `$"Report for {orderId}"`, 1))
	testkit.Write(t, b.Dir, "db/migrations/0005_add_currency.sql", "ALTER TABLE orders ADD COLUMN currency TEXT;\n")
	testkit.Write(t, b.Dir, "config/.env", "PLACEHOLDER_NOT_A_SECRET=2\nNEW_VAR=1\n") // denied path: must never be read

	testkit.Git(t, a.Dir, "checkout", "-b", "feat/orders")
	testkit.Write(t, a.Dir, "src/Orders/OrderService.cs", strings.Replace(seed["src/Orders/OrderService.cs"], "await _gateway.Refund(orderId);", "await _gateway.Refund(orderId);\n        Log(orderId);", 1))
	testkit.Write(t, a.Dir, "src/Orders/OrderReport.cs", strings.Replace(seed["src/Orders/OrderReport.cs"], `return "report " + orderId;`, `return "Report: " + orderId;`, 1))

	share := a.Repo.Settings().Share
	wsB, err := surfaces.Compute(b.Git, share)
	if err != nil {
		t.Fatal(err)
	}
	wsA, err := surfaces.Compute(a.Git, share)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range wsB.Surfaces {
		if strings.Contains(s.Key, ".env") || s.Key == "NEW_VAR" || s.Key == "env:NEW_VAR" {
			t.Fatalf("a denied path leaked into surfaces: %+v", s)
		}
	}
	if _, ok := wsB.Contents["config/.env"]; ok {
		t.Fatal("a denied file was read")
	}

	peers := []design.Peer{{Device: b.ID.Card.DeviceID, Name: "dana", Branch: "feat/refund", State: "active", Surfaces: wsB.Surfaces}}
	cs := design.Forecast(design.Mine{Surfaces: wsA.Surfaces, Contents: wsA.Contents}, peers, nil)

	var interrupts, briefs, suppressed []design.Conflict
	for _, c := range cs {
		switch c.Level {
		case design.Interrupt:
			interrupts = append(interrupts, c)
		case design.Brief:
			briefs = append(briefs, c)
		default:
			suppressed = append(suppressed, c)
		}
	}
	// the breaking change to something Arthur calls must interrupt, with evidence
	if len(interrupts) != 1 || interrupts[0].Class != design.ClassBreakingDep ||
		interrupts[0].Surface.Key != "IPaymentGateway.Refund" || len(interrupts[0].Uses) == 0 || interrupts[0].Uses[0].File != "src/Orders/OrderService.cs" {
		t.Fatalf("want exactly one breaking-dependency interrupt on IPaymentGateway.Refund, got %+v", interrupts)
	}
	// the additive schema change Arthur's code reads belongs in the brief
	foundTable := false
	for _, c := range briefs {
		if c.Surface != nil && c.Surface.Key == "table:orders" {
			foundTable = true
		}
		if c.Surface != nil && c.Surface.Key == "src/Orders/OrderReport.cs" {
			t.Fatalf("an internal-only overlap reached the brief: %+v", c)
		}
	}
	if !foundTable {
		t.Fatalf("the additive schema change should be in the brief: %+v", briefs)
	}
	// both edited OrderReport.cs, but only internally: suppressed
	foundSuppressed := false
	for _, c := range suppressed {
		if c.Surface != nil && c.Surface.Key == "src/Orders/OrderReport.cs" {
			foundSuppressed = true
		}
	}
	if !foundSuppressed {
		t.Fatal("expected the same-file internal edit to be counted as suppressed")
	}
}

func item(topic, choice, status string, rel ...message.Relation) message.DesignItem {
	return message.DesignItem{Topic: topic, Choice: choice, Status: status, RelatesTo: rel}
}

func TestADRParsingAndIndex(t *testing.T) {
	w := testkit.New(t, seed)
	adrs := design.LoadADRs(w.A.Git, "HEAD")
	if len(adrs) != 1 || adrs[0].ID != "ADR-0003" || adrs[0].Status != "accepted" || adrs[0].Topics[0] != "persistence/money" {
		t.Fatalf("%+v", adrs)
	}
	if _, ok := design.ParseADR("docs/decisions/0009-x.md", "# no front matter\n"); !ok {
		t.Fatal("filename-derived id expected")
	}
	if _, ok := design.ParseADR("notes.md", "---\nid: not valid!!\n---\n"); ok {
		t.Fatal("an id with spaces must be rejected")
	}
	// a treaty that supersedes ADR-0003 retires it
	testkit.Write(t, w.A.Dir, "docs/decisions/0004-money-as-minor-units.md", "---\nid: ADR-0004\nstatus: accepted\ntopics: [persistence/money]\nsupersedes: [ADR-0003]\n---\n# ADR-0004\n")
	testkit.Git(t, w.A.Dir, "add", "-A")
	testkit.Git(t, w.A.Dir, "commit", "-m", "treaty")
	byID := map[string]design.ADR{}
	for _, a := range design.LoadADRs(w.A.Git, "HEAD") {
		byID[a.ID] = a
	}
	if byID["ADR-0003"].Status != "superseded" || byID["ADR-0004"].Status != "accepted" {
		t.Fatalf("supersession not applied: %+v", byID)
	}
}

func TestDesignConflicts(t *testing.T) {
	adrs := []design.ADR{{ID: "ADR-0003", Status: "accepted", Topics: []string{"persistence/money"}}}
	me := design.Mine{Items: []message.DesignItem{item("persistence/money", "Store money as decimal", "adopting", message.Relation{ADR: "ADR-0003", Relation: "follows"})}}
	dana := design.Peer{Device: "dana", Name: "dana", State: "active", Items: []message.DesignItem{
		item("persistence/money", "integer minor units", "adopting", message.Relation{ADR: "ADR-0003", Relation: "contradicts"})}}

	cs := design.Forecast(me, []design.Peer{dana}, adrs)
	classes := map[string]string{}
	for _, c := range cs {
		classes[c.Class] = c.Level
	}
	if classes[design.ClassDesignVsDesign] != design.Interrupt {
		t.Fatalf("design-vs-design must interrupt: %+v", cs)
	}
	if classes[design.ClassDesignVsADR] != design.Interrupt {
		t.Fatalf("a peer contradicting an ADR on my topic must interrupt: %+v", cs)
	}
	if cs[0].Level != design.Interrupt || cs[0].Class != design.ClassDesignVsDesign {
		t.Fatalf("design-vs-design must rank first: %+v", cs[0])
	}
	for _, c := range cs {
		if strings.Contains(c.Summary, "minor units") {
			t.Fatalf("summary must not embed peer prose: %q", c.Summary)
		}
	}

	// same topic, same choice (different wording/case) is agreement, not conflict
	agree := design.Peer{Device: "dana", Name: "dana", State: "active", Items: []message.DesignItem{
		item("persistence/money", "store money as DECIMAL!", "adopting", message.Relation{ADR: "ADR-0003", Relation: "follows"})}}
	if cs := design.Forecast(me, []design.Peer{agree}, adrs); len(design.Filter(cs, design.Interrupt)) != 0 {
		t.Fatalf("agreement must not interrupt: %+v", cs)
	}
	// a different topic never conflicts
	other := design.Peer{Device: "dana", Name: "dana", State: "active", Items: []message.DesignItem{item("resilience/retries", "Polly", "adopting")}}
	if cs := design.Forecast(me, []design.Peer{other}, adrs); len(cs) != 0 {
		t.Fatalf("unrelated topics must produce nothing: %+v", cs)
	}
	// a stale peer never interrupts; a merged one is ignored
	stale := dana
	stale.Stale = true
	if cs := design.Forecast(me, []design.Peer{stale}, adrs); len(design.Filter(cs, design.Interrupt)) != 0 {
		t.Fatal("a stale peer interrupted")
	}
	merged := dana
	merged.State = "merged"
	if cs := design.Forecast(me, []design.Peer{merged}, adrs); len(cs) != 0 {
		t.Fatal("a merged branch should drop out of forecasts")
	}
	// my own item contradicting an accepted ADR interrupts me
	mine2 := design.Mine{Items: []message.DesignItem{item("persistence/money", "minor units", "adopting", message.Relation{ADR: "ADR-0003", Relation: "contradicts"})}}
	if cs := design.Forecast(mine2, nil, adrs); len(cs) != 1 || cs[0].Level != design.Interrupt || cs[0].Class != design.ClassDesignVsADR {
		t.Fatalf("%+v", cs)
	}
	// an item on an ADR's topic that declares no relation is flagged; a superseded ADR governs nothing
	mine3 := design.Mine{Items: []message.DesignItem{item("persistence/money", "x", "adopting")}}
	if cs := design.Forecast(mine3, nil, adrs); len(cs) != 1 {
		t.Fatalf("undeclared relation should be flagged: %+v", cs)
	}
	adrs[0].Status = "superseded"
	if cs := design.Forecast(mine3, nil, adrs); len(cs) != 0 {
		t.Fatalf("a superseded ADR must not govern: %+v", cs)
	}
}

// ARCHITECTURE §7.4 row 3: drift is brief, or interrupt when the change is breaking.
func TestBreakingDriftInterrupts(t *testing.T) {
	adrs := []design.ADR{{ID: "ADR-0003", Status: "accepted", Topics: []string{"persistence/money"}, Governs: []string{"symbol:Money*"}}}
	level := func(sig string) string {
		me := design.Mine{Surfaces: []message.Surface{{Kind: "symbol", Key: "MoneyFormat", Change: "modify", Sig: sig}}}
		for _, c := range design.Forecast(me, nil, adrs) {
			if c.Class == design.ClassDrift {
				return c.Level
			}
		}
		return ""
	}
	if got := level("breaking"); got != design.Interrupt {
		t.Fatalf("breaking drift: %q", got)
	}
	if got := level("additive"); got != design.Brief {
		t.Fatalf("additive drift: %q", got)
	}
}

// ARCHITECTURE §7.2: a new dependency with no design item prompts "record or announce?".
func TestUnrecordedDecisionPrompt(t *testing.T) {
	dep := message.Surface{Kind: "dependency", Key: "nuget:Polly", Change: "add", Sig: "additive"}
	unrecorded := func(me design.Mine) bool {
		for _, c := range design.Forecast(me, nil, nil) {
			if c.Class == design.ClassUnrecorded {
				return true
			}
		}
		return false
	}
	if !unrecorded(design.Mine{Surfaces: []message.Surface{dep}}) {
		t.Fatal("a new dependency with no design item must prompt")
	}
	covered := design.Mine{Surfaces: []message.Surface{dep}, Items: []message.DesignItem{{Topic: "resilience/retries", Choice: "Polly", Governs: []string{"dependency:nuget:Polly"}}}}
	if unrecorded(covered) {
		t.Fatal("a dependency governed by a design item must not prompt")
	}
	if unrecorded(design.Mine{Surfaces: []message.Surface{{Kind: "symbol", Key: "Foo", Change: "add", Sig: "additive"}}}) {
		t.Fatal("an ordinary symbol is not a design decision")
	}
}
