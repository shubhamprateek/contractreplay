package replay

import (
	"fmt"
	"math/big"
	"strings"
	"unicode/utf8"
)

const maxSchemaNodes = 512
const maxSchemaDepth = 24
const maxValidationSteps = 10000

// The compiler implements a deliberately bounded subset of the OpenAPI 3.1
// Schema Object. Unsupported constraints never disappear into a green result.
type schema struct {
	deny                                                                   bool
	types                                                                  []string
	properties                                                             map[string]*schema
	required                                                               []string
	dependentRequired                                                      []requiredDependency
	dependentSchemas                                                       []schemaDependency
	additional                                                             *schema
	items                                                                  *schema
	prefixItems                                                            []*schema
	contains                                                               *schema
	minContains, maxContains                                               *int
	ref                                                                    *schema
	enum                                                                   []any
	constant                                                               any
	hasConst                                                               bool
	allOf                                                                  []*schema
	anyOf                                                                  []*schema
	oneOf                                                                  []*schema
	not                                                                    *schema
	minimum, maximum, exclusiveMinimum, exclusiveMaximum, multipleOf       *big.Rat
	minLength, maxLength, minItems, maxItems, minProperties, maxProperties *int
}

type compiler struct {
	definitions object
	active      map[string]bool
	cache       map[string]*schema
	left        int
}

func compileSchema(raw any, definitions object) (*schema, error) {
	c := compiler{definitions: definitions, active: map[string]bool{}, cache: map[string]*schema{}, left: maxSchemaNodes}
	return c.compile(raw, 0)
}

var annotations = map[string]bool{
	"title": true, "description": true, "default": true, "examples": true, "example": true,
	"deprecated": true, "format": true, "$comment": true, "externalDocs": true,
}
var validTypes = map[string]bool{
	"object": true, "array": true, "string": true, "number": true, "integer": true, "boolean": true, "null": true,
}

func (c *compiler) compile(raw any, depth int) (*schema, error) {
	c.left--
	if c.left < 0 || depth > maxSchemaDepth {
		return nil, fmt.Errorf("schema exceeds complexity limit")
	}
	if b, ok := raw.(bool); ok {
		return &schema{deny: !b}, nil
	}
	o, ok := raw.(object)
	if !ok {
		return nil, fmt.Errorf("schema must be an object or boolean")
	}
	s := &schema{}
	for _, key := range sortedKeys(o) {
		v := o[key]
		var err error
		switch key {
		case "$ref":
			s.ref, err = c.reference(v, depth+1)
		case "type":
			s.types, err = stringSet(v, true)
			if err == nil {
				for _, t := range s.types {
					if !validTypes[t] {
						err = fmt.Errorf("unknown type %q", t)
						break
					}
				}
			}
			if len(s.types) == 0 && err == nil {
				err = fmt.Errorf("type must not be empty")
			}
		case "properties":
			props, ok := v.(object)
			if !ok {
				err = fmt.Errorf("properties must be an object")
				break
			}
			s.properties = make(map[string]*schema, len(props))
			for _, name := range sortedKeys(props) {
				s.properties[name], err = c.compile(props[name], depth+1)
				if err != nil {
					err = fmt.Errorf("property %q: %w", name, err)
					break
				}
			}
		case "required":
			s.required, err = stringSet(v, false)
		case "dependentRequired":
			s.dependentRequired, err = compileRequiredDependencies(v)
		case "dependentSchemas":
			s.dependentSchemas, err = c.compileSchemaDependencies(v, depth+1)
		case "additionalProperties":
			s.additional, err = c.compile(v, depth+1)
		case "items":
			s.items, err = c.compile(v, depth+1)
		case "prefixItems":
			s.prefixItems, err = c.compileList(v, depth+1)
		case "contains":
			s.contains, err = c.compile(v, depth+1)
		case "minContains":
			s.minContains, err = lengthKeyword(v)
		case "maxContains":
			s.maxContains, err = lengthKeyword(v)
		case "enum":
			s.enum, ok = v.([]any)
			if !ok || len(s.enum) == 0 || len(s.enum) > 128 {
				err = fmt.Errorf("enum must have 1–128 values")
			}
		case "const":
			s.constant = v
			s.hasConst = true
		case "allOf":
			s.allOf, err = c.compileList(v, depth+1)
		case "anyOf":
			s.anyOf, err = c.compileList(v, depth+1)
		case "oneOf":
			s.oneOf, err = c.compileList(v, depth+1)
		case "not":
			s.not, err = c.compile(v, depth+1)
		case "minimum":
			s.minimum, err = numberKeyword(v)
		case "maximum":
			s.maximum, err = numberKeyword(v)
		case "exclusiveMinimum":
			s.exclusiveMinimum, err = numberKeyword(v)
		case "exclusiveMaximum":
			s.exclusiveMaximum, err = numberKeyword(v)
		case "multipleOf":
			s.multipleOf, err = numberKeyword(v)
			if err == nil && s.multipleOf.Sign() <= 0 {
				err = fmt.Errorf("multipleOf must be positive")
			}
		case "minLength":
			s.minLength, err = lengthKeyword(v)
		case "maxLength":
			s.maxLength, err = lengthKeyword(v)
		case "minItems":
			s.minItems, err = lengthKeyword(v)
		case "maxItems":
			s.maxItems, err = lengthKeyword(v)
		case "minProperties":
			s.minProperties, err = lengthKeyword(v)
		case "maxProperties":
			s.maxProperties, err = lengthKeyword(v)
		default:
			if !annotations[key] && !strings.HasPrefix(key, "x-") {
				err = fmt.Errorf("unsupported schema keyword %q", key)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	return s, nil
}

func (c *compiler) compileList(raw any, depth int) ([]*schema, error) {
	entries, ok := raw.([]any)
	if !ok || len(entries) == 0 || len(entries) > 32 {
		return nil, fmt.Errorf("expected 1–32 subschemas")
	}
	out := make([]*schema, 0, len(entries))
	for i, entry := range entries {
		s, err := c.compile(entry, depth)
		if err != nil {
			return nil, fmt.Errorf("subschema %d: %w", i, err)
		}
		out = append(out, s)
	}
	return out, nil
}

func (c *compiler) reference(raw any, depth int) (*schema, error) {
	ref, ok := raw.(string)
	const prefix = "#/components/schemas/"
	if !ok || !strings.HasPrefix(ref, prefix) {
		return nil, fmt.Errorf("only local component schema references are supported")
	}
	name := strings.TrimPrefix(ref, prefix)
	// OpenAPI component names permit ASCII letters, digits, period, hyphen and
	// underscore. This subset intentionally excludes non-component pointers,
	// encoded fragments, external references, anchors and recursive schemas.
	if name == "" || !componentName(name) {
		return nil, fmt.Errorf("invalid component schema reference")
	}
	if c.active[name] {
		return nil, fmt.Errorf("recursive component schema reference %q", name)
	}
	if cached, ok := c.cache[name]; ok {
		return cached, nil
	}
	target, ok := c.definitions[name]
	if !ok {
		return nil, fmt.Errorf("missing component schema %q", name)
	}
	c.active[name] = true
	defer delete(c.active, name)
	s, err := c.compile(target, depth)
	if err == nil {
		c.cache[name] = s
	}
	return s, err
}

func componentName(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func stringSet(raw any, single bool) ([]string, error) {
	if s, ok := raw.(string); single && ok {
		return []string{s}, nil
	}
	values, ok := raw.([]any)
	if !ok || len(values) > 256 {
		return nil, fmt.Errorf("expected bounded string array")
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, item := range values {
		s, ok := item.(string)
		if !ok || seen[s] || len(s) > maxKeyLength {
			return nil, fmt.Errorf("expected distinct bounded strings")
		}
		seen[s] = true
		out = append(out, s)
	}
	return out, nil
}

func numberKeyword(v any) (*big.Rat, error) {
	n, ok := exactNumber(v)
	if !ok {
		return nil, fmt.Errorf("expected decimal number")
	}
	return n, nil
}

func lengthKeyword(v any) (*int, error) {
	n, ok := exactNumber(v)
	if !ok || n.Sign() < 0 || !n.IsInt() || n.Cmp(big.NewRat(1<<30, 1)) > 0 {
		return nil, fmt.Errorf("expected nonnegative bounded integer")
	}
	i := int(n.Num().Int64())
	return &i, nil
}

type violation struct{ path, reason string }
type validator struct {
	left      int
	exhausted bool
}

func (v *validator) spend() bool {
	v.left--
	if v.left < 0 {
		v.exhausted = true
		return false
	}
	return true
}

// validate returns the first deterministic mismatch. An exhausted step budget
// takes precedence over any mismatch, so resource limits cannot produce a pass.
func (s *schema) validate(raw any) (*violation, error) {
	v := &validator{left: maxValidationSteps}
	issue := v.check(s, raw, "$")
	if v.exhausted {
		return nil, fmt.Errorf("validation exceeds complexity limit")
	}
	return issue, nil
}

func (v *validator) check(s *schema, raw any, path string) *violation {
	if !v.spend() {
		return nil
	}
	fail := func(reason string) *violation { return &violation{path, reason} }
	if s.deny {
		return fail("schema forbids this value")
	}
	if s.ref != nil {
		if issue := v.check(s.ref, raw, path); issue != nil {
			return issue
		}
	}
	if len(s.types) > 0 {
		matched := false
		for _, kind := range s.types {
			if isType(raw, kind) {
				matched = true
				break
			}
		}
		if !matched {
			return fail("expected type " + strings.Join(s.types, " or "))
		}
	}
	if s.hasConst && !v.equal(s.constant, raw) {
		return fail("value differs from const")
	}
	if s.enum != nil {
		matched := false
		for _, candidate := range s.enum {
			if v.equal(candidate, raw) {
				matched = true
				break
			}
			if v.exhausted {
				return nil
			}
		}
		if !matched {
			return fail("value is not in enum")
		}
	}
	for _, child := range s.allOf {
		if issue := v.check(child, raw, path); issue != nil {
			return issue
		}
		if v.exhausted {
			return nil
		}
	}
	for _, group := range []struct {
		children []*schema
		one      bool
	}{{s.anyOf, false}, {s.oneOf, true}} {
		if len(group.children) == 0 {
			continue
		}
		matches := 0
		for _, child := range group.children {
			if v.check(child, raw, path) == nil {
				matches++
			}
			if v.exhausted {
				return nil
			}
			if !group.one && matches > 0 {
				break
			}
		}
		if matches == 0 {
			return fail("no alternative schema matches")
		}
		if group.one && matches != 1 {
			return fail("oneOf requires exactly one matching schema")
		}
	}
	if s.not != nil && v.check(s.not, raw, path) == nil {
		return fail("value matches forbidden not schema")
	}
	if v.exhausted {
		return nil
	}
	switch obj := raw.(type) {
	case object:
		if why := lengthMismatch(len(obj), s.minProperties, s.maxProperties, "object properties"); why != "" {
			return fail(why)
		}
		for _, key := range s.required {
			if !v.spend() {
				return nil
			}
			if _, exists := obj[key]; !exists {
				return &violation{jsonPointer(path, key), "required property is missing"}
			}
		}
		if issue := v.checkObjectDependencies(s, obj, path); issue != nil || v.exhausted {
			return issue
		}
		if len(s.properties) == 0 && s.additional == nil {
			return nil
		}
		for _, key := range sortedKeys(obj) {
			if !v.spend() {
				return nil
			}
			child := s.properties[key]
			if child == nil {
				child = s.additional
			}
			if child != nil {
				if issue := v.check(child, obj[key], jsonPointer(path, key)); issue != nil {
					return issue
				}
				if v.exhausted {
					return nil
				}
			}
		}
	case []any:
		if why := lengthMismatch(len(obj), s.minItems, s.maxItems, "array items"); why != "" {
			return fail(why)
		}
		return v.checkArray(s, obj, path)
	case string:
		if why := lengthMismatch(utf8.RuneCountInString(obj), s.minLength, s.maxLength, "string length"); why != "" {
			return fail(why)
		}
	default:
		if n, ok := exactNumber(raw); ok {
			if s.minimum != nil && n.Cmp(s.minimum) < 0 {
				return fail("number is below minimum")
			}
			if s.maximum != nil && n.Cmp(s.maximum) > 0 {
				return fail("number exceeds maximum")
			}
			if s.exclusiveMinimum != nil && n.Cmp(s.exclusiveMinimum) <= 0 {
				return fail("number does not exceed exclusiveMinimum")
			}
			if s.exclusiveMaximum != nil && n.Cmp(s.exclusiveMaximum) >= 0 {
				return fail("number is not below exclusiveMaximum")
			}
			if s.multipleOf != nil && !new(big.Rat).Quo(n, s.multipleOf).IsInt() {
				return fail("number is not a multipleOf")
			}
		}
	}
	return nil
}

// checkArray applies the tuple schemas to existing positions, then applies
// items only to the remaining positions in this same schema object. A short
// tuple is valid unless a separate minItems constraint rejects it.
func (v *validator) checkArray(s *schema, items []any, path string) *violation {
	for i, item := range items {
		child := s.items
		if i < len(s.prefixItems) {
			child = s.prefixItems[i]
		}
		if child == nil {
			break // no more tuple schemas and no tail constraint
		}
		if issue := v.check(child, item, fmt.Sprintf("%s/%d", path, i)); issue != nil {
			return issue
		}
		if v.exhausted {
			return nil
		}
	}
	// minContains and maxContains only constrain an adjacent contains.
	if s.contains == nil {
		return nil
	}
	minimum := 1
	if s.minContains != nil {
		minimum = *s.minContains
	}
	// No annotations are consumed by this supported subset. A matching
	// lower bound is conclusive when there is no upper bound.
	if minimum == 0 && s.maxContains == nil {
		return nil
	}
	matches := 0
	for i, item := range items {
		issue := v.check(s.contains, item, fmt.Sprintf("%s/%d", path, i))
		if v.exhausted {
			return nil // exhausted work is unknown, not a matching item
		}
		if issue == nil {
			matches++
			if s.maxContains == nil && matches >= minimum {
				return nil
			}
		}
		if s.maxContains != nil && matches > *s.maxContains {
			return &violation{path, fmt.Sprintf("contains matches more than %d array items", *s.maxContains)}
		}
	}
	if matches < minimum {
		return &violation{path, fmt.Sprintf("contains matches fewer than %d array items", minimum)}
	}
	return nil
}

func lengthMismatch(n int, min, max *int, what string) string {
	if min != nil && n < *min {
		return fmt.Sprintf("%s is below %d", what, *min)
	}
	if max != nil && n > *max {
		return fmt.Sprintf("%s exceeds %d", what, *max)
	}
	return ""
}

func isType(raw any, kind string) bool {
	switch kind {
	case "null":
		return raw == nil
	case "boolean":
		_, ok := raw.(bool)
		return ok
	case "string":
		_, ok := raw.(string)
		return ok
	case "object":
		_, ok := raw.(object)
		return ok
	case "array":
		_, ok := raw.([]any)
		return ok
	case "number", "integer":
		n, ok := exactNumber(raw)
		return ok && (kind == "number" || n.IsInt())
	}
	return false
}

func (v *validator) equal(a, b any) bool {
	if !v.spend() {
		return false
	}
	if x, ok := exactNumber(a); ok {
		y, ok := exactNumber(b)
		return ok && x.Cmp(y) == 0
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case object:
		y, ok := b.(object)
		if !ok || len(x) != len(y) {
			return false
		}
		for _, key := range sortedKeys(x) {
			other, ok := y[key]
			if !ok || !v.equal(x[key], other) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i, item := range x {
			if !v.equal(item, y[i]) {
				return false
			}
		}
		return true
	}
	return false
}
