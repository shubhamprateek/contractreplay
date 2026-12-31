package replay

import (
	"fmt"
	"strings"
)

const maxObjectReferenceHops = 24

// OpenAPI Reference Objects are not JSON Schema $refs. In particular, a
// Reference Object cannot add validation constraints alongside its reference.
type referenceKind string

const (
	pathItemKind    referenceKind = "pathItems"
	requestBodyKind referenceKind = "requestBodies"
	responseKind    referenceKind = "responses"
)

// resolveObject follows only direct, same-document component references of
// the expected kind. It does not interpret arbitrary JSON Pointers, fetch
// resources, or merge objects. All errors describe an unsupported observation.
func (c contract) resolveObject(raw any, kind referenceKind) (object, error) {
	prefix := "#/components/" + string(kind) + "/"
	var seen map[string]bool
	for hops := 0; ; hops++ {
		o, ok := raw.(object)
		if !ok {
			return nil, fmt.Errorf("%s entry is not an object", kind)
		}
		value, hasRef := o["$ref"]
		if !hasRef {
			return o, nil
		}
		if hops >= maxObjectReferenceHops {
			return nil, fmt.Errorf("%s reference exceeds hop limit", kind)
		}
		for _, key := range sortedKeys(o) {
			if key == "$ref" {
				continue
			}
			// OpenAPI 3.1 Reference Objects may override descriptive
			// annotations, which do not affect fixture validation.
			// A Path Item's $ref has different sibling semantics;
			// refuse all siblings rather than guessing how to combine.
			if kind != pathItemKind && (key == "summary" || key == "description") {
				if _, ok := o[key].(string); ok {
					continue
				}
			}
			return nil, fmt.Errorf("unsupported %s reference sibling %q", kind, key)
		}
		ref, ok := value.(string)
		if !ok || !strings.HasPrefix(ref, prefix) {
			return nil, fmt.Errorf("only local %s component references are supported", kind)
		}
		name := strings.TrimPrefix(ref, prefix)
		if name == "" || !componentName(name) || len(name) > maxKeyLength {
			return nil, fmt.Errorf("invalid %s component reference", kind)
		}
		if seen == nil {
			seen = make(map[string]bool)
		}
		if seen[name] {
			return nil, fmt.Errorf("cyclic %s component reference", kind)
		}
		seen[name] = true
		components, ok := c.components[string(kind)].(object)
		if !ok {
			return nil, fmt.Errorf("components.%s is missing or not an object", kind)
		}
		raw, ok = components[name]
		if !ok {
			return nil, fmt.Errorf("missing %s component", kind)
		}
	}
}
