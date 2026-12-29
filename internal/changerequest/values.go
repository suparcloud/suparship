package changerequest

import (
	"sort"

	"github.com/suparcloud/suparship/internal/domain"
)

// Paths are key arrays, not dotted strings. Missing keys and explicit null are
// distinct; arrays and map/scalar transitions are replaced atomically.
type ValueChange struct {
	Path   []string `json:"path"`
	Remove bool     `json:"remove,omitempty"`
	Value  any      `json:"value"`
}

func ValueChanges(before, after map[string]any) []ValueChange {
	var changes []ValueChange
	var walk func(map[string]any, map[string]any, []string)
	walk = func(old, next map[string]any, path []string) {
		keys := map[string]bool{}
		for key := range old {
			keys[key] = true
		}
		for key := range next {
			keys[key] = true
		}
		names := make([]string, 0, len(keys))
		for key := range keys {
			names = append(names, key)
		}
		sort.Strings(names)
		for _, key := range names {
			b, bok := old[key]
			a, aok := next[key]
			if bok == aok && Digest(b) == Digest(a) {
				continue
			}
			p := append(append([]string{}, path...), key)
			bm, bmap := b.(map[string]any)
			am, amap := a.(map[string]any)
			if bok && aok && bmap && amap {
				walk(bm, am, p)
				continue
			}
			changes = append(changes, ValueChange{Path: p, Remove: !aok, Value: Clone(a)})
		}
	}
	walk(before, after, nil)
	return changes
}
func ApplyValueChanges(values map[string]any, changes []ValueChange) {
	for _, change := range changes {
		if len(change.Path) == 0 {
			continue
		}
		parent := values
		for _, key := range change.Path[:len(change.Path)-1] {
			next, ok := parent[key].(map[string]any)
			if !ok {
				if change.Remove {
					parent = nil
					break
				}
				next = map[string]any{}
				parent[key] = next
			}
			parent = next
		}
		if parent == nil {
			continue
		}
		key := change.Path[len(change.Path)-1]
		if change.Remove {
			delete(parent, key)
		} else {
			parent[key] = Clone(change.Value)
		}
	}
}
func valueAt(values map[string]any, path []string) (any, bool) {
	var current any = values
	for _, key := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}
func sameChangedPaths(a, b map[string]any, changes []ValueChange) bool {
	for _, c := range changes {
		av, aok := valueAt(a, c.Path)
		bv, bok := valueAt(b, c.Path)
		if aok != bok || Digest(av) != Digest(bv) {
			return false
		}
	}
	return true
}
func ValuesObject(values map[string]any) map[string]any {
	if values == nil {
		return map[string]any{}
	}
	return Clone(values)
}
func SetValues(a *domain.App, s Scope, values map[string]any) {
	if a.Spec.EnvironmentDefaults == nil {
		a.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{}
	}
	ov := a.Spec.EnvironmentDefaults[s.Environment]
	if !UsesComponentValues(a, s) {
		ov.RawValues = ValuesObject(values)
	} else {
		if ov.ComponentValues == nil {
			ov.ComponentValues = map[string]map[string]any{}
		}
		ov.ComponentValues[s.Component] = ValuesObject(values)
	}
	a.Spec.EnvironmentDefaults[s.Environment] = ov
}
