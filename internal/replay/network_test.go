package replay

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestExternalReferenceNeverFetched(t *testing.T) {
	var visits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { visits.Add(1); _, _ = w.Write([]byte("{}")) }))
	defer server.Close()
	schema := object{"$ref": server.URL + "/private"}
	contract := object{"openapi": "3.1.0", "paths": object{"/x": object{"get": object{"responses": object{"200": object{"content": object{"application/json": object{"schema": schema}}}}}}}}
	fixture := object{"consumer": "c", "name": "n", "method": "GET", "path": "/x", "response": object{"status": 200, "body": "demo"}}
	input, err := json.Marshal(object{"old": contract, "new": contract, "fixtures": []any{fixture}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := Compare(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 1 || report.Results[0].Classification != indeterminate || visits.Load() != 0 {
		t.Fatalf("unexpected report or network access: %+v, visits=%d", report, visits.Load())
	}
}

func TestExternalObjectReferencesNeverFetched(t *testing.T) {
	var visits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visits.Add(1)
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()

	for _, kind := range []referenceKind{pathItemKind, requestBodyKind, responseKind} {
		t.Run(string(kind), func(t *testing.T) {
			old, candidate := bundledContract("integer", false), bundledContract("integer", false)
			components := candidate["components"].(object)
			bucket := components[string(kind)].(object)
			name := map[referenceKind]string{
				pathItemKind: "Order", requestBodyKind: "Body", responseKind: "Created",
			}[kind]
			bucket[name] = object{"$ref": server.URL + "/synthetic"}
			f := orderFixture()
			f["request"] = object{"body": "demo"}
			f["response"] = object{"status": 201, "body": 42}
			got := compareContracts(t, old, candidate, f)
			if got.Classification != indeterminate || visits.Load() != 0 {
				t.Fatalf("unexpected result or network access: %+v visits=%d", got, visits.Load())
			}
		})
	}
}
