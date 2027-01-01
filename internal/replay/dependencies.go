package replay

import "fmt"

const maxDependencyTriggers = 32

// Dependencies are compiled in sorted trigger order for stable diagnostics.
type requiredDependency struct {
	trigger  string
	required []string
}
type schemaDependency struct {
	trigger string
	schema  *schema
}

func dependencyObject(raw any) (object, error) {
	entries, ok := raw.(object)
	if !ok || len(entries) > maxDependencyTriggers {
		return nil, fmt.Errorf("expected an object with at most %d triggers", maxDependencyTriggers)
	}
	return entries, nil
}

func compileRequiredDependencies(raw any) ([]requiredDependency, error) {
	entries, err := dependencyObject(raw)
	if err != nil {
		return nil, err
	}
	out := make([]requiredDependency, 0, len(entries))
	for _, name := range sortedKeys(entries) {
		required, err := stringSet(entries[name], false)
		if err != nil {
			return nil, fmt.Errorf("trigger %q: %w", name, err)
		}
		out = append(out, requiredDependency{name, required})
	}
	return out, nil
}

func (c *compiler) compileSchemaDependencies(raw any, depth int) ([]schemaDependency, error) {
	entries, err := dependencyObject(raw)
	if err != nil {
		return nil, err
	}
	out := make([]schemaDependency, 0, len(entries))
	for _, name := range sortedKeys(entries) {
		child, err := c.compile(entries[name], depth)
		if err != nil {
			return nil, fmt.Errorf("trigger %q: %w", name, err)
		}
		out = append(out, schemaDependency{name, child})
	}
	return out, nil
}

// Presence, including a null or false value, activates a dependency.
// dependentSchemas validates the entire object at the same instance path.
func (v *validator) checkObjectDependencies(s *schema, obj object, path string) *violation {
	for _, dep := range s.dependentRequired {
		if !v.spend() {
			return nil
		}
		if _, exists := obj[dep.trigger]; !exists {
			continue
		}
		for _, name := range dep.required {
			if !v.spend() {
				return nil
			}
			if _, exists := obj[name]; !exists {
				return &violation{jsonPointer(path, name), fmt.Sprintf("property required when %q is present", dep.trigger)}
			}
		}
	}
	for _, dep := range s.dependentSchemas {
		if !v.spend() {
			return nil
		}
		if _, exists := obj[dep.trigger]; !exists {
			continue
		}
		if issue := v.check(dep.schema, obj, path); issue != nil || v.exhausted {
			return issue
		}
	}
	return nil
}
