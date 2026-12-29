package projectrelease

import (
	"bytes"
	"errors"
	"path"
	"slices"
)

// PendingChart is a valid Helm chart with no templates, hooks, dependencies
// or CRDs. Values alone cannot make it render a production resource.
const PendingChart = "apiVersion: v2\nname: suparship-pending\nversion: 0.0.0\n"

func (b Binding) ChartPath() string { return path.Join(path.Dir(b.Path), "release-chart") }

// Activation is destination state, separate from the portable artifact ID.
// Read it at the reviewed base, never from candidate-controlled values.
func (r repo) activations(base string, d Destination, selected []string, change *Change) ([]Binding, error) {
	var pending []Binding
	for id, bindings := range d.Bindings {
		if len(selected) > 0 && !slices.Contains(selected, id) {
			continue
		}
		for _, b := range bindings {
			if b.ActivationChart == "" {
				continue
			}
			if !validPath(b.ActivationChart) || !validPath(b.Path) || slices.Contains(d.Retained, id) {
				return nil, errors.New("invalid initial deployment binding")
			}
			data, err := r.read(base, b.ChartPath()+"/Chart.yaml")
			if err != nil {
				return nil, err
			}
			if string(data) != PendingChart {
				continue
			}
			entries, err := r.git(nil, "ls-tree", "--name-only", base+":"+b.ChartPath())
			if err != nil || entries != "Chart.yaml" {
				return nil, errors.New("pending production chart is not empty")
			}
			source, err := r.read(base, b.ActivationChart+"/Chart.yaml")
			if err != nil || bytes.Equal(data, source) {
				return nil, errors.New("activation requires an existing workload chart")
			}
			pending = append(pending, b)
			if !slices.Contains(change.Changed, id) {
				change.Changed = append(change.Changed, id)
			}
		}
	}
	slices.Sort(change.Changed)
	return pending, nil
}

// Replace the inert chart with the exact chart tree at the approved commit.
// The index is private until the normal checked single-commit push.
func (r repo) activate(base string, b Binding) error {
	if _, err := r.git([]byte("0 0000000000000000000000000000000000000000\t"+b.ChartPath()+"/Chart.yaml\n"), "update-index", "--index-info"); err != nil {
		return err
	}
	_, err := r.git(nil, "read-tree", "-i", "--prefix="+b.ChartPath()+"/", base+":"+b.ActivationChart)
	return err
}
