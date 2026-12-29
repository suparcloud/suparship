package projectrelease

import (
	"slices"
	"strings"
	"testing"
)

func example(v string) Snapshot {
	a := Artifact{Image: "example/api", Digest: "sha256:" + strings.Repeat(v, 64), Chart: "chart-v1", Config: "config-v1", Tag: "v" + v}
	return Snapshot{"voiceai", map[string]Artifact{"api": a, "worker": a}}
}
func TestComposition(t *testing.T) {
	a, b := example("1"), example("2")
	c, err := Plan(a, b, []string{"api"}, nil)
	if err != nil || c.Release.Services["worker"] != a.Services["worker"] || c.Release.Services["api"] != b.Services["api"] || !slices.Equal(c.Changed, []string{"api"}) {
		t.Fatal(c, err)
	}
	full, err := Plan(c.Release, b, nil, nil)
	if err != nil || full.ID != b.ID() || !slices.Equal(full.Changed, []string{"worker"}) {
		t.Fatal(full, err)
	}
	back, err := Plan(full.Release, a, nil, nil)
	if err != nil || back.ID != a.ID() {
		t.Fatal(back, err)
	}
	for _, ids := range [][]string{{"api"}, {"unknown"}, {"api", "api"}} {
		if _, err := Plan(a, b, ids, [][]string{{"api", "worker"}}); err == nil {
			t.Fatal(ids)
		}
	}
	for _, field := range []string{"digest", "chart", "config", "image", "tag", "service"} {
		b := example("2")
		x := b.Services["api"]
		switch field {
		case "digest":
			x.Digest = "latest"
		case "chart":
			x.Chart = "other"
		case "config":
			x.Config = "other"
		case "image":
			x.Image = "other"
		case "tag":
			x.Tag = ":bad"
		case "service":
			delete(b.Services, "worker")
		}
		b.Services["api"] = x
		if _, err := Plan(a, b, nil, nil); err == nil {
			t.Fatal(field)
		}
	}
}

func TestRetainedDependencies(t *testing.T) {
	d := Destination{Retained: []string{"worker"}}
	if _, err := d.Plan(example("1"), example("2"), nil); err == nil {
		t.Fatal("retained dependency changed")
	}
	if _, err := d.Plan(example("1"), example("2"), []string{"api"}); err != nil {
		t.Fatal(err)
	}
}
