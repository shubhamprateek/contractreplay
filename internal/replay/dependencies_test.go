package replay

import (
	"fmt"
	"testing"
)

func TestObjectDependencies(t *testing.T) {
	cases := []struct{ name, schema, data, path string }{
		{"absent trigger", `{"dependentRequired":{"card":["billing"]}}`, `{}`, ""},
		{"null triggers", `{"dependentRequired":{"card":["billing"]}}`, `{"card":null}`, "$/billing"},
		{"false triggers", `{"dependentRequired":{"card":["billing"]}}`, `{"card":false}`, "$/billing"},
		{"null dependency present", `{"dependentRequired":{"card":["billing"]}}`, `{"card":true,"billing":null}`, ""},
		{"not symmetric", `{"dependentRequired":{"card":["billing"]}}`, `{"billing":true}`, ""},
		{"empty dependency list", `{"dependentRequired":{"a":[]}}`, `{"a":1}`, ""},
		{"empty keyword maps", `{"dependentRequired":{},"dependentSchemas":{}}`, `{"a":1}`, ""},
		{"nonobject ignored", `{"dependentRequired":{"card":["billing"]},"dependentSchemas":{"card":false}}`, `[1]`, ""},
		{"ordered triggers", `{"dependentRequired":{"z":["last"],"a":["first"]}}`, `{"z":1,"a":2}`, "$/first"},
		{"escaped nested path", `{"properties":{"a/b":{"dependentRequired":{"x":["~key"]}}}}`, `{"a/b":{"x":null}}`, "$/a~1b/~0key"},
		{"whole object", `{"dependentSchemas":{"card":{"properties":{"billing":{"type":"string"}},"required":["billing"]}}}`, `{"card":1,"billing":2}`, "$/billing"},
		{"whole object passes", `{"dependentSchemas":{"card":{"properties":{"billing":{"type":"string"}},"required":["billing"]}}}`, `{"card":1,"billing":"ok"}`, ""},
		{"boolean dependency", `{"dependentSchemas":{"flag":false}}`, `{"flag":false}`, "$"},
		{"inactive boolean dependency", `{"dependentSchemas":{"flag":false}}`, `{}`, ""},
		{"composed requirements", `{"allOf":[{"dependentRequired":{"a":["b"]}},{"dependentSchemas":{"b":{"required":["c"]}}}]}`, `{"a":1,"b":2}`, "$/c"},
		{"additional properties independent", `{"dependentSchemas":{"a":{"properties":{"a":true,"b":true}}},"properties":{"a":true},"additionalProperties":false}`, `{"a":1,"b":2}`, "$/b"},
		{"alternative", `{"anyOf":[{"dependentRequired":{"a":["b"]}},{"required":["c"]}]}`, `{"a":1,"c":true}`, ""},
		{"not composition", `{"not":{"dependentRequired":{"a":["b"]}}}`, `{"a":1,"b":2}`, "$"},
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
				t.Fatalf("wanted %s got %+v", c.path, issue)
			}
		})
	}
	defs := object{"Required": mustJSON(t, `{"required":["billing"]}`)}
	s, err := compileSchema(mustJSON(t, `{"dependentSchemas":{"card":{"$ref":"#/components/schemas/Required"}}}`), defs)
	if err != nil {
		t.Fatal(err)
	}
	if issue, err := s.validate(mustJSON(t, `{"card":true}`)); err != nil || issue == nil || issue.path != "$/billing" {
		t.Fatalf("local reference: %+v %v", issue, err)
	}
}

func TestDependencyCompilationAndValidationLimits(t *testing.T) {
	for _, bad := range []string{
		`{"dependentRequired":[]}`, `{"dependentRequired":{"a":"b"}}`,
		`{"dependentRequired":{"a":["b","b"]}}`, `{"dependentRequired":{"a":[1]}}`,
		`{"dependentSchemas":[]}`, `{"dependentSchemas":{"a":1}}`,
		`{"dependentSchemas":{"a":{"pattern":"x"}}}`,
		`{"dependentSchemas":{"a":{"$ref":"https://example.invalid/schema"}}}`,
		`{"dependencies":{"a":["b"]}}`,
	} {
		if _, err := compileSchema(mustJSON(t, bad), nil); err == nil {
			t.Fatalf("accepted unsupported schema %s", bad)
		}
	}
	entries := object{}
	for i := 0; i < maxDependencyTriggers+1; i++ {
		entries[fmt.Sprint(i)] = []any{}
	}
	if _, err := compileSchema(object{"dependentRequired": entries}, nil); err == nil {
		t.Fatal("accepted too many required triggers")
	}
	for key := range entries {
		entries[key] = true
	}
	if _, err := compileSchema(object{"dependentSchemas": entries}, nil); err == nil {
		t.Fatal("accepted too many schema triggers")
	}
	defs := object{"Loop": mustJSON(t, `{"dependentSchemas":{"a":{"$ref":"#/components/schemas/Loop"}}}`)}
	if _, err := compileSchema(object{"$ref": "#/components/schemas/Loop"}, defs); err == nil {
		t.Fatal("accepted recursive dependency")
	}
	// Two identical assertion trees require more than the 10,000-step
	// budget even though every property is present.
	deps := object{}
	instance := object{}
	required := make([]any, 256)
	for i := range required {
		name := fmt.Sprintf("p%d", i)
		required[i] = name
		instance[name] = nil
	}
	for i := 0; i < maxDependencyTriggers; i++ {
		name := fmt.Sprintf("trigger%d", i)
		deps[name] = required
		instance[name] = false
	}
	raw := object{"allOf": []any{object{"dependentRequired": deps}, object{"dependentRequired": deps}}}
	s, err := compileSchema(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if issue, err := s.validate(instance); err == nil || issue != nil {
		t.Fatalf("expected unknown on exhaustion: %+v %v", issue, err)
	}
}
