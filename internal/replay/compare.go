package replay

import (
	"errors"
	"fmt"
	"mime"
	"regexp"
	"strconv"
	"strings"
)

const maxFixtures = 100
const (
	pass    = "pass"
	fail    = "fail"
	unknown = "unsupported"
)

type fixture struct {
	consumer, name, path, method string
	request                      *payload
	response                     *payload
	statusCode                   string
}

type payload struct {
	hasBody bool
	body    any
}

type contract struct {
	paths, definitions object
}

type Check struct {
	Side   string `json:"side"`
	Status string `json:"status"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

type Observation struct {
	Status string  `json:"status"`
	Checks []Check `json:"checks"`
}

type FixtureResult struct {
	Consumer       string      `json:"consumer"`
	Name           string      `json:"name"`
	Method         string      `json:"method"`
	Path           string      `json:"path"`
	Classification string      `json:"classification"`
	Before         Observation `json:"before"`
	After          Observation `json:"after"`
}

type ConsumerResult struct {
	Consumer      string `json:"consumer"`
	Fixtures      int    `json:"fixtures"`
	Regression    int    `json:"regressions"`
	Indeterminate int    `json:"indeterminate"`
}

type Report struct {
	Results   []FixtureResult  `json:"results"`
	Consumers []ConsumerResult `json:"consumers"`
	Counts    map[string]int   `json:"counts"`
}

const (
	regression    = "regression"
	unchanged     = "unchanged-pass"
	resolved      = "fixed"
	existing      = "existing-failure"
	indeterminate = "indeterminate"
)

var versionPattern = regexp.MustCompile(`^3\.1\.[0-9]+$`)
var methods = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true, "HEAD": true, "OPTIONS": true, "TRACE": true}

// Compare parses a single UTF-8 JSON envelope containing old and new contracts
// and recorded fixtures. It never contacts the referenced APIs or writes data.
func Compare(data []byte) (Report, error) {
	raw, err := decodeJSON(data)
	if err != nil {
		return Report{}, err
	}
	o, ok := raw.(object)
	if !ok {
		return Report{}, errors.New("input must be an object")
	}
	if err := fields(o, "old", "new", "fixtures"); err != nil {
		return Report{}, err
	}
	old, err := parseContract(o["old"])
	if err != nil {
		return Report{}, fmt.Errorf("old contract: %w", err)
	}
	candidate, err := parseContract(o["new"])
	if err != nil {
		return Report{}, fmt.Errorf("new contract: %w", err)
	}
	items, ok := o["fixtures"].([]any)
	if !ok || len(items) == 0 || len(items) > maxFixtures {
		return Report{}, fmt.Errorf("fixtures must contain 1–%d entries", maxFixtures)
	}
	report := Report{Results: make([]FixtureResult, 0, len(items)), Counts: map[string]int{
		regression: 0, unchanged: 0, resolved: 0, existing: 0, indeterminate: 0,
	}}
	consumerStats := make(map[string]ConsumerResult)
	seen := make(map[[2]string]bool, len(items))
	for i, item := range items {
		f, err := parseFixture(item)
		if err != nil {
			return Report{}, fmt.Errorf("fixture %d: %w", i+1, err)
		}
		id := [2]string{f.consumer, f.name}
		if seen[id] {
			return Report{}, fmt.Errorf("fixture %d: consumer and fixture name must be unique", i+1)
		}
		seen[id] = true
		before, after := old.observe(f), candidate.observe(f)
		kind := classify(before.Status, after.Status)
		report.Results = append(report.Results, FixtureResult{Consumer: f.consumer, Name: f.name, Method: f.method, Path: f.path, Classification: kind, Before: before, After: after})
		report.Counts[kind]++
		stat := consumerStats[f.consumer]
		stat.Consumer = f.consumer
		stat.Fixtures++
		if kind == regression {
			stat.Regression++
		}
		if kind == indeterminate {
			stat.Indeterminate++
		}
		consumerStats[f.consumer] = stat
	}
	names := make(object, len(consumerStats))
	for name := range consumerStats {
		names[name] = nil
	}
	for _, name := range sortedKeys(names) {
		report.Consumers = append(report.Consumers, consumerStats[name])
	}
	return report, nil
}

func parseContract(raw any) (contract, error) {
	root, ok := raw.(object)
	if !ok {
		return contract{}, errors.New("expected OpenAPI JSON object")
	}
	version, ok := root["openapi"].(string)
	if !ok || !versionPattern.MatchString(version) {
		return contract{}, errors.New("only OpenAPI 3.1 JSON contracts are supported")
	}
	paths, ok := root["paths"].(object)
	if !ok {
		return contract{}, errors.New("paths must be an object")
	}
	if dialect, exists := root["jsonSchemaDialect"]; exists {
		d, ok := dialect.(string)
		if !ok || (d != "https://spec.openapis.org/oas/3.1/dialect/base" && d != "https://json-schema.org/draft/2020-12/schema") {
			return contract{}, errors.New("unsupported JSON Schema dialect")
		}
	}
	c := contract{paths: paths, definitions: object{}}
	if raw, exists := root["components"]; exists {
		components, ok := raw.(object)
		if !ok {
			return contract{}, errors.New("components must be an object")
		}
		if raw, exists := components["schemas"]; exists {
			c.definitions, ok = raw.(object)
			if !ok {
				return contract{}, errors.New("components.schemas must be an object")
			}
		}
	}
	return c, nil
}

func parseFixture(raw any) (fixture, error) {
	o, ok := raw.(object)
	if !ok {
		return fixture{}, errors.New("expected object")
	}
	if err := fields(o, "consumer", "name", "method", "path", "request", "response"); err != nil {
		return fixture{}, err
	}
	var f fixture
	for _, entry := range []struct {
		key   string
		dest  *string
		limit int
	}{
		{"consumer", &f.consumer, 80}, {"name", &f.name, 120}, {"method", &f.method, 10}, {"path", &f.path, 256},
	} {
		s, ok := o[entry.key].(string)
		if !ok || s == "" || strings.TrimSpace(s) != s || len(s) > entry.limit {
			return fixture{}, fmt.Errorf("%s must be a nonempty bounded string without surrounding whitespace", entry.key)
		}
		*entry.dest = s
	}
	if !methods[f.method] {
		return fixture{}, errors.New("method must be an uppercase HTTP operation (GET, POST, PUT, DELETE, PATCH, HEAD, OPTIONS or TRACE)")
	}
	if !strings.HasPrefix(f.path, "/") || strings.ContainsAny(f.path, "?#\r\n") {
		return fixture{}, errors.New("path must be the exact OpenAPI path template without query or fragment")
	}
	if raw, exists := o["request"]; exists {
		p, ok := raw.(object)
		if !ok {
			return fixture{}, errors.New("request must be an object")
		}
		if err := fields(p, "body"); err != nil {
			return fixture{}, fmt.Errorf("request: %w", err)
		}
		body, exists := p["body"]
		f.request = &payload{body: body, hasBody: exists}
	}
	if raw, exists := o["response"]; exists {
		p, ok := raw.(object)
		if !ok {
			return fixture{}, errors.New("response must be an object")
		}
		if err := fields(p, "status", "body"); err != nil {
			return fixture{}, fmt.Errorf("response: %w", err)
		}
		code, ok := exactNumber(p["status"])
		if !ok || !code.IsInt() || !code.Num().IsInt64() || code.Num().Int64() < 100 || code.Num().Int64() > 599 {
			return fixture{}, errors.New("response.status must be an integer between 100 and 599")
		}
		f.statusCode = strconv.FormatInt(code.Num().Int64(), 10)
		body, exists := p["body"]
		f.response = &payload{body: body, hasBody: exists}
	}
	if f.request == nil && f.response == nil {
		return fixture{}, errors.New("provide a request, response or both")
	}
	return f, nil
}

func fields(o object, allowed ...string) error {
	for _, key := range sortedKeys(o) {
		matched := false
		for _, name := range allowed {
			if key == name {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("unexpected field %q", key)
		}
	}
	return nil
}

func (c contract) observe(f fixture) Observation {
	raw, exists := c.paths[f.path]
	if !exists {
		return observation(check("operation", fail, "", "operation path is not declared"))
	}
	path, ok := raw.(object)
	if !ok {
		return observation(check("operation", unknown, "", "path item is not an object"))
	}
	if _, ref := path["$ref"]; ref {
		return observation(check("operation", unknown, "", "path item references are not supported"))
	}
	raw, exists = path[strings.ToLower(f.method)]
	if !exists {
		return observation(check("operation", fail, "", "HTTP method is not declared for this path"))
	}
	op, ok := raw.(object)
	if !ok {
		return observation(check("operation", unknown, "", "operation is not an object"))
	}
	checks := make([]Check, 0, 2)
	if f.request != nil {
		checks = append(checks, c.request(op, *f.request))
	}
	if f.response != nil {
		checks = append(checks, c.response(op, f.statusCode, *f.response))
	}
	return observation(checks...)
}

func (c contract) request(op object, p payload) Check {
	const side = "request"
	raw, exists := op["requestBody"]
	if !exists {
		if p.hasBody {
			return check(side, fail, "$", "operation does not declare a request body")
		}
		return check(side, pass, "", "request does not contain a body")
	}
	request, ok := raw.(object)
	if !ok {
		return check(side, unknown, "", "requestBody is not an object")
	}
	if _, ref := request["$ref"]; ref {
		return check(side, unknown, "", "requestBody references are not supported")
	}
	required := false
	if raw, exists := request["required"]; exists {
		var ok bool
		required, ok = raw.(bool)
		if !ok {
			return check(side, unknown, "", "requestBody.required is not a boolean")
		}
	}
	if !p.hasBody {
		if required {
			return check(side, fail, "$", "required request body is missing")
		}
		return check(side, pass, "", "optional request body is absent")
	}
	return c.body(side, request, p.body)
}

func (c contract) response(op object, code string, p payload) Check {
	const side = "response"
	responses, ok := op["responses"].(object)
	if !ok {
		return check(side, unknown, "", "responses is missing or not an object")
	}
	// OpenAPI gives an explicit status priority over a range, then default.
	var raw any
	var exists bool
	for _, key := range []string{code, code[:1] + "XX", "default"} {
		if raw, exists = responses[key]; exists {
			break
		}
	}
	if !exists {
		return check(side, fail, "", "response status "+code+" is not declared")
	}
	response, ok := raw.(object)
	if !ok {
		return check(side, unknown, "", "response is not an object")
	}
	if _, ref := response["$ref"]; ref {
		return check(side, unknown, "", "response references are not supported")
	}
	if !p.hasBody {
		return check(side, pass, "", "response status is declared; no body example supplied")
	}
	return c.body(side, response, p.body)
}

func (c contract) body(side string, owner object, data any) Check {
	raw, exists := owner["content"]
	if !exists {
		return check(side, fail, "$", "no JSON body content is declared")
	}
	content, ok := raw.(object)
	if !ok {
		return check(side, unknown, "", "content is not an object")
	}
	// Fixtures are application/json only. The most specific media range wins.
	raw, exists, err := jsonMedia(content)
	if err != nil {
		return check(side, unknown, "", err.Error())
	}
	if !exists {
		return check(side, fail, "$", "application/json is not accepted by the declared content")
	}
	media, ok := raw.(object)
	if !ok {
		return check(side, unknown, "", "media type is not an object")
	}
	raw, exists = media["schema"]
	if !exists {
		return check(side, unknown, "", "JSON media type has no schema to evaluate")
	}
	schema, err := compileSchema(raw, c.definitions)
	if err != nil {
		return check(side, unknown, "", err.Error())
	}
	issue, err := schema.validate(data)
	if err != nil {
		return check(side, unknown, "", err.Error())
	}
	if issue != nil {
		return check(side, fail, issue.path, issue.reason)
	}
	return check(side, pass, "", "supplied JSON body matches supported schema constraints")
}

// jsonMedia applies the case-insensitive media type rules. Fixtures have no
// content-type parameters, so parameterized declarations are not evaluated.
func jsonMedia(content object) (any, bool, error) {
	matches := make(map[string]any, 3)
	for _, key := range sortedKeys(content) {
		kind, params, err := mime.ParseMediaType(key)
		if err != nil {
			return nil, false, fmt.Errorf("invalid content media type declaration")
		}
		if len(params) != 0 {
			continue
		}
		switch kind {
		case "application/json", "application/*", "*/*":
			if _, exists := matches[kind]; exists {
				return nil, false, fmt.Errorf("ambiguous equivalent media type declarations")
			}
			matches[kind] = content[key]
		}
	}
	for _, kind := range []string{"application/json", "application/*", "*/*"} {
		if value, ok := matches[kind]; ok {
			return value, true, nil
		}
	}
	return nil, false, nil
}

func check(side, status, path, reason string) Check {
	// Report paths/messages can refer to uploaded schema keys but never echo
	// payload values. Keep each diagnostic bounded for browser rendering.
	return Check{Side: side, Status: status, Path: bounded(path, 1024), Reason: bounded(reason, 1024)}
}

func bounded(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

func observation(checks ...Check) Observation {
	result := Observation{Status: pass, Checks: checks}
	for _, check := range checks {
		if check.Status == fail {
			result.Status = fail
			break
		}
		if check.Status == unknown {
			result.Status = unknown
		}
	}
	return result
}

func classify(before, after string) string {
	if before == unknown || after == unknown {
		return indeterminate
	}
	if before == pass && after == fail {
		return regression
	}
	if before == fail && after == pass {
		return resolved
	}
	if before == fail {
		return existing
	}
	return unchanged
}
