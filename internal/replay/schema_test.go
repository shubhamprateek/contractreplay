package replay

import (
	"strings"
	"testing"
)

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	v, err := decodeJSON([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestStrictJSON(t *testing.T) {
	for _, input := range []string{
		`{"foo":1,"foo":2}`, `{"x":{"a":1,"\u0061":2}}`, `{} []`,
		`1e9999999`, `1e-9999999`, `{"x":}`, `[1,]`,
		strings.Repeat("[", 60) + "0" + strings.Repeat("]", 60),
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := decodeJSON([]byte(input)); err == nil {
				t.Fatal("accepted ambiguous/invalid input")
			}
		})
	}
	if _, err := decodeJSON([]byte{0xff}); err == nil {
		t.Fatal("accepted invalid UTF-8")
	}
	if _, err := decodeJSON([]byte(`{"x":null,"y":[1,1.0,1e10]}`)); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaConstraints(t *testing.T) {
	cases := []struct{ name, schema, data, path string }{
		{"required", `{"type":"object","required":["id"]}`, `{}`, "$/id"},
		{"nested", `{"properties":{"items":{"items":{"required":["sku"]}}}}`, `{"items":[{}]}`, "$/items/0/sku"},
		{"no extras", `{"properties":{"a":true},"additionalProperties":false}`, `{"a":1,"b":2}`, "$/b"},
		{"extra schema", `{"additionalProperties":{"type":"integer"}}`, `{"x":"str"}`, "$/x"},
		{"nonobject", `{"required":["id"]}`, `null`, ""},
		{"nullable union", `{"type":["string","null"]}`, `null`, ""},
		{"integer decimal", `{"type":"integer"}`, `1.0`, ""},
		{"fractional integer", `{"type":"integer"}`, `1.5`, "$"},
		{"large decimal exact", `{"const":9007199254740993}`, `9007199254740992`, "$"},
		{"numeric equivalent", `{"enum":[{"id":1.00}]}`, `{"id":1e0}`, ""},
		{"multipleOf", `{"multipleOf":0.1}`, `0.3`, ""},
		{"multipleOf mismatch", `{"multipleOf":0.1}`, `0.31`, "$"},
		{"exclusive", `{"exclusiveMinimum":1}`, `1.0`, "$"},
		{"threshold", `{"minimum":1.1,"maximum":1.3}`, `1.3`, ""},
		{"unicode length", `{"minLength":1,"maxLength":1}`, `"😀"`, ""},
		{"array bound", `{"minItems":2}`, `[1]`, "$"},
		{"object bound", `{"maxProperties":0}`, `{"a":1}`, "$"},
		{"allOf", `{"allOf":[{"type":"number"},{"minimum":2}]}`, `1`, "$"},
		{"anyOf", `{"anyOf":[{"type":"string"},{"type":"null"}]}`, `null`, ""},
		{"oneOf", `{"oneOf":[{"type":"number"},{"type":"integer"}]}`, `1`, "$"},
		{"not", `{"not":{"type":"null"}}`, `null`, "$"},
		{"bool schema", `false`, `{} `, "$"},
		{"format annotation", `{"type":"string","format":"email"}`, `"not-an-email"`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := compileSchema(mustJSON(t, c.schema), nil)
			if err != nil {
				t.Fatal(err)
			}
			issue, err := s.validate(mustJSON(t, c.data))
			if err != nil {
				t.Fatal(err)
			}
			if c.path == "" {
				if issue != nil {
					t.Fatalf("unexpected mismatch: %+v", issue)
				}
			} else if issue == nil || issue.path != c.path {
				t.Fatalf("wanted failure at %s, got %+v", c.path, issue)
			}
		})
	}
}

func TestReferencesAndUnsupportedSchema(t *testing.T) {
	defs := mustJSON(t, `{"A":{"type":"object","required":["id"]},"B":{"$ref":"#/components/schemas/B"}}`).(object)
	s, err := compileSchema(mustJSON(t, `{"$ref":"#/components/schemas/A","additionalProperties":false,"properties":{"id":{"type":"integer"}}}`), defs)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{`{}`, `{"id":"bad"}`} {
		if issue, err := s.validate(mustJSON(t, input)); err != nil || issue == nil {
			t.Fatalf("expected mismatch: %+v %v", issue, err)
		}
	}
	if issue, err := s.validate(mustJSON(t, `{"id":1}`)); issue != nil || err != nil {
		t.Fatalf("%+v %v", issue, err)
	}
	for _, input := range []string{
		`{"$ref":"https://example.invalid/schema"}`, `{"$ref":"#/components/schemas/B"}`,
		`{"$ref":"#/components/schemas/Missing"}`, `{"$id":"other"}`, `{"pattern":"x"}`,
		`{"type":"nonsense"}`, `{"required":"x"}`, `{"multipleOf":0}`, `{"minItems":-1}`,
		`{"properties":{"maybe":{"pattern":"x"}}}`, `{"anyOf":[{},{"pattern":"x"}]}`, `{"nullable":true}`, `{"readOnly":true}`,
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := compileSchema(mustJSON(t, input), defs); err == nil {
				t.Fatal("expected explicit unsupported result")
			}
		})
	}
}

func TestValidationBudget(t *testing.T) {
	defs := object{"A": mustJSON(t, `{"allOf":[true,true,true,true,true,true,true,true]}`)}
	// Reused acyclic reference graph expands to more than the allowed work.
	for _, name := range []string{"B", "C", "D", "E", "F"} {
		prev := string(name[0] - 1)
		refs := []any{}
		for i := 0; i < 8; i++ {
			refs = append(refs, object{"$ref": "#/components/schemas/" + prev})
		}
		defs[name] = object{"allOf": refs}
	}
	s, err := compileSchema(object{"$ref": "#/components/schemas/F"}, defs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.validate(nil); err == nil {
		t.Fatal("expected bounded validation")
	}
}

func FuzzCompare(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"old":{"openapi":"3.1.0","paths":{}},"new":{"openapi":"3.1.0","paths":{}},"fixtures":[{"consumer":"x","name":"y","method":"GET","path":"/x","response":{"status":200}}]}`))
	f.Fuzz(func(t *testing.T, data []byte) { _, _ = Compare(data) })
}

func TestArrayTupleAndContains(t *testing.T) {
	cases := []struct{ name, schema, data, path string }{
		{"exact tuple", `{"prefixItems":[{"type":"string"},{"type":"integer"}],"items":false}`, `["id",1]`, ""},
		{"short tuple", `{"prefixItems":[false,false],"items":false}`, `[]`, ""},
		{"short tuple minItems", `{"prefixItems":[true,true],"minItems":2}`, `[1]`, "$"},
		{"wrong position", `{"prefixItems":[{"type":"string"},{"type":"integer"}]}`, `["id",false]`, "$/1"},
		{"tail forbidden", `{"prefixItems":[true],"items":false}`, `[1,2]`, "$/1"},
		{"tail typed", `{"prefixItems":[{"type":"string"}],"items":{"type":"integer"}}`, `["id",1,2.0]`, ""},
		{"tail wrong number", `{"prefixItems":[{"type":"string"}],"items":{"type":"integer"}}`, `["id",1,2.5]`, "$/2"},
		{"tail unconstrained", `{"prefixItems":[true]}`, `[1,{},false]`, ""},
		{"items still applies without prefix", `{"items":{"type":"integer"}}`, `["id"]`, "$/0"},
		{"contains default", `{"contains":{"type":"integer"}}`, `[true,2]`, ""},
		{"contains absent match", `{"contains":{"type":"integer"}}`, `[true,"x"]`, "$"},
		{"contains empty", `{"contains":true}`, `[]`, "$"},
		{"contains zero default", `{"contains":false,"minContains":0}`, `[]`, ""},
		{"contains zero bounds pass", `{"contains":{"type":"integer"},"minContains":0,"maxContains":0}`, `[true]`, ""},
		{"contains zero bounds fail", `{"contains":{"type":"integer"},"minContains":0,"maxContains":0}`, `[true,2]`, "$"},
		{"contains count exact", `{"contains":{"const":1},"minContains":2,"maxContains":2}`, `[1,1.0,1.01]`, ""},
		{"contains too few", `{"contains":{"type":"integer"},"minContains":2}`, `[2,"x"]`, "$"},
		{"contains too many", `{"contains":{"type":"integer"},"maxContains":1}`, `[2,"x",3]`, "$"},
		{"max zero default minimum", `{"contains":false,"maxContains":0}`, `[]`, "$"},
		{"inconsistent bounds", `{"contains":true,"minContains":2,"maxContains":1}`, `[0]`, "$"},
		{"bounds without contains ignored", `{"minContains":2,"maxContains":0}`, `[0]`, ""},
		{"nonarray ignored", `{"prefixItems":[false],"contains":false,"minContains":2}`, `{}`, ""},
		{"allOf scope", `{"allOf":[{"prefixItems":[true]},{"items":false}]}`, `[1]`, "$/0"},
		{"contains independent of prefix", `{"prefixItems":[{"type":"integer"}],"items":false,"contains":{"type":"integer"}}`, `[1]`, ""},
		{"contains nested match", `{"contains":{"required":["id"],"properties":{"id":{"type":"integer"}},"type":"object"}}`, `[{"other":1},{"id":2}]`, ""},
		{"contains nested mismatch", `{"contains":{"required":["id"],"properties":{"id":{"type":"integer"}},"type":"object"}}`, `[{"other":1},{"id":"bad"}]`, "$"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := compileSchema(mustJSON(t, c.schema), nil)
			if err != nil {
				t.Fatal(err)
			}
			issue, err := s.validate(mustJSON(t, c.data))
			if err != nil {
				t.Fatal(err)
			}
			if c.path == "" && issue != nil || c.path != "" && (issue == nil || issue.path != c.path) {
				t.Fatalf("wanted mismatch at %q, got %+v", c.path, issue)
			}
		})
	}
}

func TestArraySchemaBoundsAndReferences(t *testing.T) {
	defs := mustJSON(t, `{"Entry":{"type":"integer"}}`).(object)
	for _, raw := range []string{
		`{"prefixItems":[]}`, `{"prefixItems":true}`, `{"prefixItems":[1]}`,
		`{"prefixItems":[{"pattern":"a"}]}`, `{"contains":{"$ref":"https://example.invalid/schema"}}`,
		`{"minContains":-1}`, `{"maxContains":1.5}`, `{"contains":null}`,
		`{"contains":true,"unevaluatedItems":false}`,
		`{"prefixItems":[` + strings.Repeat("true,", 32) + `true]}`,
	} {
		if _, err := compileSchema(mustJSON(t, raw), defs); err == nil {
			t.Fatalf("unexpectedly supported %s", raw)
		}
	}
	s, err := compileSchema(mustJSON(t, `{"prefixItems":[{"$ref":"#/components/schemas/Entry"}],"contains":{"$ref":"#/components/schemas/Entry"},"maxContains":1}`), defs)
	if err != nil {
		t.Fatal(err)
	}
	if issue, err := s.validate(mustJSON(t, `[1,"x"]`)); err != nil || issue != nil {
		t.Fatalf("reference mismatch %+v %v", issue, err)
	}
	// Exhaustion while evaluating contains must never count as a match,
	// including under not or anyOf.
	for _, raw := range []string{
		`{"contains":false}`, `{"not":{"contains":false}}`,
		`{"anyOf":[{"contains":false},true]}`,
		`{"contains":true,"maxContains":100000}`,
	} {
		s, err := compileSchema(mustJSON(t, raw), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.validate(make([]any, maxValidationSteps)); err == nil {
			t.Fatalf("budget exhaustion treated as conclusion for %s", raw)
		}
	}
}
