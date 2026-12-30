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
