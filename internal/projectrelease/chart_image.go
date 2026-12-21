package projectrelease

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// VerifyChartImage proves both the bootstrap image pin and the effect of
// changing its digest. Only the bound container image fields may differ.
// Chart render output is private and may contain secrets.
func VerifyChartImage(ctx context.Context, chart, release, namespace string, raw []byte, b Binding, artifact Artifact) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	probe := artifact
	probe.Digest = "sha256:" + strings.Repeat("a", 64)
	if probe.Digest == artifact.Digest {
		probe.Digest = "sha256:" + strings.Repeat("b", 64)
	}
	modified, err := patch(raw, b, artifact, probe)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "suparship-image-proof-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	render := func(values []byte, a Artifact) ([]any, int, error) {
		file := filepath.Join(dir, "values.yaml")
		if err := os.WriteFile(file, values, 0600); err != nil {
			return nil, 0, err
		}
		cmd := exec.CommandContext(ctx, "helm", "template", release, chart, "--namespace", namespace, "--values", file)
		cmd.Dir = dir
		output, err := cmd.Output()
		if err != nil {
			return nil, 0, errors.New("Helm image verification render failed")
		}
		images := []string{a.Image + ":" + a.Tag + "@" + a.Digest}
		if !b.TagDigest {
			images = append(images, a.Image+"@"+a.Digest)
		}
		return normalizeChartImages(output, images)
	}
	before, count, err := render(raw, artifact)
	if err != nil {
		return err
	}
	after, nextCount, err := render(modified, probe)
	if err != nil {
		return err
	}
	if count == 0 || count != nextCount || !reflect.DeepEqual(before, after) {
		return errors.New("Helm render does not consume the exact digest pin or changes other resource fields")
	}
	return nil
}

func normalizeChartImages(raw []byte, images []string) ([]any, int, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var docs []any
	count := 0
	var visit func(any)
	visit = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for key, child := range v {
				if key == "containers" || key == "initContainers" || key == "ephemeralContainers" {
					if list, ok := child.([]any); ok {
						for _, container := range list {
							if fields, ok := container.(map[string]any); ok {
								for _, image := range images {
									if fields["image"] == image {
										fields["image"] = nil
										count++
										break
									}
								}
							}
						}
					}
				}
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		}
	}
	for {
		var doc any
		if err := decoder.Decode(&doc); err == io.EOF {
			break
		} else if err != nil {
			return nil, 0, errors.New("invalid Helm rendered manifests")
		}
		if doc == nil {
			continue
		}
		b, err := json.Marshal(doc)
		if err != nil {
			return nil, 0, errors.New("invalid rendered object")
		}
		if err = json.Unmarshal(b, &doc); err != nil {
			return nil, 0, err
		}
		visit(doc)
		docs = append(docs, doc)
	}
	return docs, count, nil
}
