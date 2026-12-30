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
