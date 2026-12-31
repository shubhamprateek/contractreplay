package replay

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func compareContracts(t *testing.T, old, candidate, fixture object) FixtureResult {
	t.Helper()
	data, err := json.Marshal(object{"old": old, "new": candidate, "fixtures": []object{fixture}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := Compare(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 1 {
		t.Fatalf("expected one fixture result, got %+v", report)
	}
	return report.Results[0]
}

func localRef(kind referenceKind, name string) object {
	return object{"$ref": "#/components/" + string(kind) + "/" + name}
}

// A representative bundled contract: path, request, response and schema
// resolve independently, through aliases, without an external document.
func bundledContract(schemaType string, required bool) object {
	return object{
		"openapi": "3.1.0",
		"paths":   object{"/orders": localRef(pathItemKind, "PathAlias")},
		"components": object{
			"pathItems": object{
				"PathAlias": localRef(pathItemKind, "Order"),
				"Order": object{"post": object{
					"requestBody": object{"$ref": "#/components/requestBodies/BodyAlias", "description": "synthetic request"},
					"responses": object{
						"201":     localRef(responseKind, "ResponseAlias"),
						"2XX":     localRef(responseKind, "Range"),
						"default": localRef(responseKind, "Default"),
					},
				}},
			},
			"requestBodies": object{
				"BodyAlias": localRef(requestBodyKind, "Body"),
				"Body": object{
					"required": required,
					"content":  object{"application/json": object{"schema": object{"type": "string"}}},
				},
			},
			"responses": object{
				"ResponseAlias": object{"$ref": "#/components/responses/Created", "summary": "synthetic response"},
				"Created": object{
					"description": "created",
					"content": object{"application/json": object{
						"schema": object{"$ref": "#/components/schemas/Identifier"},
					}},
				},
				"Range": object{
					"description": "success",
					"content":     object{"application/*": object{"schema": object{"type": "string"}}},
				},
				"Default": object{"description": "fallback"},
			},
			"schemas": object{"Identifier": object{"type": schemaType}},
		},
	}
}

func orderFixture() object {
	return object{"consumer": "mobile", "name": "order", "method": "POST", "path": "/orders"}
}

func TestBundledContractRegression(t *testing.T) {
	old, candidate := bundledContract("integer", false), bundledContract("string", true)
	tests := []struct {
		name                          string
		evidence                      object
		before, after, classification string
	}{
		{"changed referenced response schema", object{"response": object{"status": 201, "body": 42}}, pass, fail, regression},
		{"changed referenced requirement", object{"request": object{}}, pass, fail, regression},
		{"explicit body unchanged", object{"request": object{"body": "demo"}}, pass, pass, unchanged},
		{"both evidence", object{"request": object{"body": "demo"}, "response": object{"status": 201, "body": 42}}, pass, fail, regression},
		{"exact status precedes range", object{"response": object{"status": 201, "body": "demo"}}, fail, pass, resolved},
		{"range resolves", object{"response": object{"status": 202, "body": "demo"}}, pass, pass, unchanged},
		{"default resolves for status evidence", object{"response": object{"status": 503}}, pass, pass, unchanged},
		{"status only ignores body constraint", object{"response": object{"status": 201}}, pass, pass, unchanged},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := orderFixture()
			for key, v := range tc.evidence {
				f[key] = v
			}
			got := compareContracts(t, old, candidate, f)
			if got.Before.Status != tc.before || got.After.Status != tc.after || got.Classification != tc.classification {
				t.Fatalf("unexpected fixture result: %+v", got)
			}
		})
	}
}

func TestObjectReferenceBoundaries(t *testing.T) {
	for _, kind := range []referenceKind{pathItemKind, requestBodyKind, responseKind} {
		t.Run(string(kind), func(t *testing.T) {
			for _, tc := range []struct {
				name      string
				raw       any
				bucket    any
				errorText string
			}{
				{"valid inline", object{"description": "demo"}, nil, ""},
				{"valid local", localRef(kind, "A-1._"), object{"A-1._": object{"description": "demo"}}, ""},
				{"external URI", object{"$ref": "https://example.invalid/private"}, nil, "only local"},
				{"wrong category", object{"$ref": "#/components/schemas/A"}, nil, "only local"},
				{"arbitrary pointer", object{"$ref": "#/paths/~1orders"}, nil, "only local"},
				{"malformed", object{"$ref": 1}, nil, "only local"},
				{"encoded pointer", localRef(kind, "A%2FB"), nil, "invalid"},
				{"empty component name", localRef(kind, ""), nil, "invalid"},
				{"missing bucket", localRef(kind, "A"), nil, "missing or not an object"},
				{"invalid bucket", localRef(kind, "A"), true, "missing or not an object"},
				{"missing target", localRef(kind, "A"), object{}, "missing"},
				{"non-object target", localRef(kind, "A"), object{"A": nil}, "not an object"},
				{"self cycle", localRef(kind, "A"), object{"A": localRef(kind, "A")}, "cyclic"},
				{"indirect cycle", localRef(kind, "A"), object{"A": localRef(kind, "B"), "B": localRef(kind, "A")}, "cyclic"},
				{"constraint sibling", object{"$ref": "#/components/" + string(kind) + "/A", "content": object{}}, object{"A": object{}}, "unsupported"},
				{"non-string annotation sibling", object{"$ref": "#/components/" + string(kind) + "/A", "description": 1}, object{"A": object{}}, "unsupported"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					c := contract{components: object{string(kind): tc.bucket}}
					got, err := c.resolveObject(tc.raw, kind)
					if tc.errorText == "" {
						if err != nil || got == nil {
							t.Fatalf("expected resolved object, got %v %v", got, err)
						}
					} else if err == nil || !strings.Contains(err.Error(), tc.errorText) {
						t.Fatalf("expected %q error, got %v", tc.errorText, err)
					}
				})
			}
			t.Run("hop budget", func(t *testing.T) {
				bucket := object{}
				for i := 1; i < maxObjectReferenceHops; i++ {
					bucket[fmt.Sprint(i)] = localRef(kind, fmt.Sprint(i+1))
				}
				bucket[fmt.Sprint(maxObjectReferenceHops)] = object{}
				c := contract{components: object{string(kind): bucket}}
				if _, err := c.resolveObject(localRef(kind, "1"), kind); err != nil {
					t.Fatal(err)
				}
				bucket[fmt.Sprint(maxObjectReferenceHops)] = localRef(kind, "extra")
				bucket["extra"] = object{}
				if _, err := c.resolveObject(localRef(kind, "1"), kind); err == nil || !strings.Contains(err.Error(), "hop limit") {
					t.Fatalf("expected hop limit, got %v", err)
				}
			})
		})
	}
}

func TestReferenceUnknownsStayRelevant(t *testing.T) {
	old := bundledContract("integer", false)
	broken := bundledContract("integer", false)
	components := broken["components"].(object)
	paths := components["pathItems"].(object)
	op := paths["Order"].(object)["post"].(object)
	responses := op["responses"].(object)
	responses["201"] = localRef(responseKind, "Missing")
	op["requestBody"] = localRef(requestBodyKind, "Missing")
	f := orderFixture()
	f["response"] = object{"status": 201}
	if got := compareContracts(t, old, broken, f); got.Classification != indeterminate || got.After.Checks[0].Side != "response" {
		t.Fatalf("selected exact response may not fall through: %+v", got)
	}
	f["response"] = object{"status": 202, "body": "demo"}
	if got := compareContracts(t, old, broken, f); got.Classification != unchanged {
		t.Fatalf("unselected response and request must not poison result: %+v", got)
	}
	f["request"] = object{}
	if got := compareContracts(t, old, broken, f); got.Classification != indeterminate {
		t.Fatalf("missing referenced request cannot pass: %+v", got)
	}
	// A path with competing siblings cannot blindly select either definition.
	broken["paths"].(object)["/orders"] = object{
		"$ref": "#/components/pathItems/Order",
		"post": object{"responses": object{"202": object{}}},
	}
	delete(f, "request")
	if got := compareContracts(t, old, broken, f); got.Classification != indeterminate || got.After.Checks[0].Side != "operation" {
		t.Fatalf("ambiguous path reference: %+v", got)
	}
	broken["paths"].(object)["/orders"] = localRef(pathItemKind, "Order")
	op["$ref"] = "#/components/pathItems/Other"
	if got := compareContracts(t, old, broken, f); got.Classification != indeterminate {
		t.Fatalf("operation reference unsupported: %+v", got)
	}
}
