package product

import (
	"slices"
	"strings"
	"testing"
)

func TestReleaseComposition(t *testing.T) {
	pin := "sha256:" + strings.Repeat("a", 64)
	svc := func(id, v string) ServiceRelease {
		r, e := NewServiceRelease("project", id, "registry/"+id+"@"+pin, "web@"+pin, "sha256:"+strings.Repeat(v, 64))
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	project := func(items ...ServiceRelease) ProjectRelease {
		r, e := NewProjectRelease("project", items)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	a, b := svc("api", "1"), svc("web", "1")
	base := project(a, b)
	next := project(svc("api", "2"), svc("web", "2"))
	if base.ID != project(b, a).ID {
		t.Fatal("order changed identity")
	}
	one, err := PlanRelease(&base, next, []string{"api"})
	if err != nil || one.Result.ID != project(svc("api", "2"), b).ID || one.Result.ID == next.ID || !slices.Equal(one.Changed, []string{"api"}) {
		t.Fatal(one, err)
	}
	first, err := PlanRelease(nil, next, []string{"api"})
	if err != nil || len(first.Result.Members) != 1 {
		t.Fatal(first, err)
	}
	full, err := PlanRelease(&base, next, nil)
	if err != nil || full.Result.ID != next.ID || !slices.Equal(full.Changed, []string{"api", "web"}) {
		t.Fatal(full, err)
	}
	if _, err := PlanRelease(&base, project(a), nil); err == nil {
		t.Fatal("silent removal")
	}
	for _, sel := range [][]string{{"missing"}, {"api", "api"}} {
		if _, err := PlanRelease(&base, next, sel); err == nil {
			t.Fatal(sel)
		}
	}
	one.Result.Members["web"] = next.Members["web"]
	if one.Result.Validate() == nil || base.Validate() != nil {
		t.Fatal("mutable composition")
	}
	a.Chart = "mutable"
	if a.Validate() == nil {
		t.Fatal("mutable release")
	}
}
