package replay

import (
	"encoding/json"
	"strings"
	"testing"
)

func compareOne(t *testing.T, old, new, fixture string) FixtureResult {
	t.Helper()
	data := `{"old":{"openapi":"3.1.0","paths":` + old + `},"new":{"openapi":"3.1.0","paths":` + new + `},"fixtures":[` + fixture + `]}`
	report, err := Compare([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 1 || len(report.Consumers) != 1 {
		t.Fatal("missing fixture/counter")
	}
	return report.Results[0]
}

func TestClassification(t *testing.T) {
	const base = `{"/x":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"type":"integer"}}}}}}}}`
	const broken = `{"/x":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"type":"string"}}}}}}}}`
	const unsupported = `{"/x":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"pattern":"x"}}}}}}}}`
	const fixture = `{"consumer":"c","name":"n","method":"GET","path":"/x","response":{"status":200,"body":1}}`
	for _, c := range []struct{ old, new, want string }{
		{base, broken, regression}, {base, base, unchanged}, {broken, base, resolved}, {broken, broken, existing}, {base, unsupported, indeterminate},
		{base, `{}`, regression}, {base, `{"/x":{"post":{}}}`, regression},
	} {
		got := compareOne(t, c.old, c.new, fixture)
		if got.Classification != c.want {
			t.Fatalf("want %s got %+v", c.want, got)
		}
	}
}

func TestStatusMediaPriorityAndBodyPresence(t *testing.T) {
	const old = `{"/x":{"post":{"requestBody":{"required":false,"content":{"application/json":{"schema":{"type":"null"}}}},"responses":{"200":{"description":"exact","content":{"application/json":{"schema":{"type":"integer"}}}},"2XX":{"description":"range","content":{"application/*":{"schema":{"type":"string"}}}},"default":{"description":"default","content":{"*/*":{"schema":{"type":"null"}}}}}}}}`
	new := strings.Replace(old, `"required":false`, `"required":true`, 1)
	for _, case_ := range []struct{ tail, classification string }{
		{`"request":{}`, regression},
		{`"request":{"body":null}`, unchanged},
		{`"response":{"status":200,"body":"range"}`, existing},
		{`"response":{"status":201,"body":"range"}`, unchanged},
		{`"response":{"status":404,"body":null}`, unchanged},
		{`"response":{"status":200}`, unchanged},
		{`"request":{},"response":{"status":200,"body":1}`, regression},
	} {
		fixture := `{"consumer":"c","name":"n","method":"POST","path":"/x",` + case_.tail + "}"
		got := compareOne(t, old, new, fixture)
		if got.Classification != case_.classification {
			t.Fatalf("%s: %+v", case_.tail, got)
		}
	}
}

func TestResponseStatusOnlyAndUnsupportedRefs(t *testing.T) {
	const old = `{"/x":{"get":{"responses":{"200":{"description":"ok"},"204":{"description":"ok"}}}}}`
	const candidate = `{"/x":{"get":{"responses":{"200":{"$ref":"#/components/responses/OK"}}}}}`
	f := `{"consumer":"c","name":"n","method":"GET","path":"/x","response":{"status":200}}`
	if got := compareOne(t, old, candidate, f); got.Classification != indeterminate {
		t.Fatalf("%+v", got)
	}
	f = `{"consumer":"c","name":"n","method":"GET","path":"/x","response":{"status":204}}`
	if got := compareOne(t, old, candidate, f); got.Classification != regression {
		t.Fatalf("%+v", got)
	}
}

func TestInvalidFixtureAndContract(t *testing.T) {
	base := `{"openapi":"3.1.0","paths":{}}`
	fixture := `{"consumer":"c","name":"n","method":"GET","path":"/x","response":{"status":200}}`
	for _, input := range []string{
		`{"old":` + base + `,"new":` + base + `,"fixtures":[]}`,
		`{"old":` + base + `,"new":` + base + `,"fixtures":[` + fixture + "," + fixture + `]}`,
		`{"old":` + base + `,"new":` + base + `,"fixtures":[` + strings.Replace(fixture, `"response":{"status":200}`, `"response":{"status":99}`, 1) + `]}`,
		`{"old":` + base + `,"new":` + base + `,"fixtures":[` + strings.Replace(fixture, "/x", "/x?q=1", 1) + `]}`,
		`{"old":{"openapi":"3.0.0","paths":{}},"new":` + base + `,"fixtures":[` + fixture + `]}`,
		`{"old":{"openapi":"3.1.0","jsonSchemaDialect":"https://example.invalid","paths":{}},"new":` + base + `,"fixtures":[` + fixture + `]}`,
	} {
		if _, err := Compare([]byte(input)); err == nil {
			t.Fatalf("accepted invalid input %s", input)
		}
	}
}

func TestReportNeverEchoesBodyValues(t *testing.T) {
	old := `{"/x":{"get":{"responses":{"200":{"content":{"application/json":{"schema":{"type":"integer"}}}}}}}}`
	result := compareOne(t, old, old, `{"consumer":"c","name":"n","method":"GET","path":"/x","response":{"status":200,"body":"redacted-example-value"}}`)
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "redacted-example-value") {
		t.Fatal("payload value leaked")
	}
}

func TestMediaCaseInsensitivityAndAmbiguity(t *testing.T) {
	old := `{"/x":{"get":{"responses":{"200":{"content":{"Application/JSON":{"schema":{"type":"integer"}}}}}}}}`
	candidate := strings.Replace(old, `"Application/JSON":{"schema":{"type":"integer"}}`, `"Application/JSON":{"schema":{"type":"integer"}},"application/json":{"schema":{"type":"string"}}`, 1)
	f := `{"consumer":"c","name":"n","method":"GET","path":"/x","response":{"status":200,"body":1}}`
	got := compareOne(t, old, candidate, f)
	if got.Before.Status != pass || got.After.Status != unknown || got.Classification != indeterminate {
		t.Fatalf("%+v", got)
	}
}

func TestArraySchemaRegression(t *testing.T) {
	old := `{"/x":{"get":{"responses":{"200":{"content":{"application/json":{"schema":{"type":"array","prefixItems":[{"type":"integer"}]}}}}}}}}`
	new := strings.Replace(old, `"prefixItems":[{"type":"integer"}]`, `"prefixItems":[{"type":"integer"}],"contains":{"type":"string"}`, 1)
	fixture := `{"consumer":"c","name":"n","method":"GET","path":"/x","response":{"status":200,"body":[1,2]}}`
	got := compareOne(t, old, new, fixture)
	if got.Classification != regression || got.Before.Status != pass {
		t.Fatalf("expected array regression: %+v", got)
	}
	fixture = strings.Replace(fixture, "[1,2]", `[1,"ready"]`, 1)
	if got = compareOne(t, old, new, fixture); got.Classification != unchanged {
		t.Fatalf("expected unchanged: %+v", got)
	}
}

func TestDependencyRegressionClassification(t *testing.T) {
	const old = `{"/x":{"post":{"requestBody":{"content":{"application/json":{"schema":{"type":"object"}}}},"responses":{"200":{"content":{"application/json":{"schema":{"type":"object"}}}}}}}}`
	new := strings.Replace(old, `"type":"object"`, `"type":"object","dependentRequired":{"card":["billing"]}`, 1)
	new = strings.Replace(new, `"schema":{"type":"object"}`, `"schema":{"type":"object","dependentSchemas":{"shipped":{"required":["tracking"]}}}`, 1)
	for _, c := range []struct{ tail, want string }{
		{`"request":{"body":{"card":null}}`, regression},
		{`"response":{"status":200,"body":{"shipped":false}}`, regression},
		{`"request":{"body":{"card":null,"billing":null}},"response":{"status":200,"body":{"shipped":false,"tracking":"demo"}}`, unchanged},
		{`"request":{"body":{}},"response":{"status":200,"body":{}}`, unchanged},
	} {
		fixture := `{"consumer":"mobile","name":"example","method":"POST","path":"/x",` + c.tail + "}"
		got := compareOne(t, old, new, fixture)
		if got.Classification != c.want {
			t.Fatalf("expected %s got %+v", c.want, got)
		}
	}
	unsupported := strings.Replace(old, `"type":"object"`, `"type":"object","dependentSchemas":{"inactive":{"pattern":"x"}}`, 1)
	if got := compareOne(t, old, unsupported, `{"consumer":"c","name":"n","method":"POST","path":"/x","request":{"body":{}}}`); got.Classification != indeterminate {
		t.Fatalf("unsupported dependency: %+v", got)
	}
}
