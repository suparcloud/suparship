package gitops

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// Read permissions from the previously inventoried Stage, never from the
// proposed edit. A Kargo step delegates only its exact values path and keys.
func (p *Publisher) promotionKeys(ctx context.Context, repo string, m inventory) map[string][]string {
	keys := map[string][]string{}
	for rel, id := range m {
		if !strings.HasPrefix(rel, "_infra/kargo/") || !strings.HasSuffix(rel, "-stage.yaml") {
			continue
		}
		head, err := gitBytes(ctx, repo, "rev-parse", "HEAD:"+p.relativeOutputPath(rel))
		if err != nil || strings.TrimSpace(string(head)) != id {
			continue
		}
		data, err := gitBytes(ctx, repo, "cat-file", "blob", id)
		var stage KargoStage
		if err != nil || yaml.Unmarshal(data, &stage) != nil || stage.Kind != "Stage" || stage.Spec.PromotionTemplate == nil {
			continue
		}
		for _, step := range stage.Spec.PromotionTemplate.Spec.Steps {
			if step.Uses != "yaml-update" {
				continue
			}
			path, _ := step.Config["path"].(string)
			updates, _ := step.Config["updates"].([]any)
			for _, item := range updates {
				update, _ := item.(map[string]any)
				key, _ := update["key"].(string)
				expr, _ := update["value"].(string)
				if key != "" && strings.HasPrefix(expr, "${{ quote(imageFrom(") && strings.HasSuffix(expr, ").Tag) }}") {
					keys[path] = append(keys[path], key)
				}
			}
		}
	}
	return keys
}

func valuesDocument(data []byte) map[string]any {
	var doc map[string]any
	d := yaml.NewDecoder(bytes.NewReader(data))
	if d.Decode(&doc) != nil || d.Decode(new(any)) != io.EOF {
		return nil
	}
	return doc
}

// Allow only nonempty string tag changes. Deletions, missing history, a
// removed ownership header and edits to any other field remain conflicts.
func (p *Publisher) promotedValues(ctx context.Context, repo, rel, recorded, old, next string, keys []string) (ok, unchanged bool) {
	if len(keys) == 0 || filepath.Base(rel) != "values.yaml" {
		return false, false
	}
	before, err := gitBytes(ctx, repo, "cat-file", "blob", recorded)
	if err != nil {
		// A cold publisher cache has only the branch tip. Fetch bounded history
		// without altering HEAD or the staged publish.
		if _, err = gitBytes(ctx, repo, "fetch", "--no-write-fetch-head", "--deepen=64", "origin", p.cfg.Branch); err != nil {
			return false, false
		}
		before, err = gitBytes(ctx, repo, "cat-file", "blob", recorded)
		if err != nil {
			return false, false
		}
	}
	current, err := gitBytes(ctx, repo, "cat-file", "blob", old)
	if err != nil || !bytes.HasPrefix(current, []byte(generatedByHeader(rel, p.cfg.Branding))) {
		return false, false
	}
	rendered, err := gitBytes(ctx, repo, "cat-file", "blob", next)
	if err != nil {
		return false, false
	}
	a, b, c := valuesDocument(before), valuesDocument(current), valuesDocument(rendered)
	if a == nil || b == nil || c == nil {
		return false, false
	}
	changed := false
	for _, key := range keys {
		tag := stringAtPath(b, key)
		if tag == "" || tag == stringAtPath(a, key) {
			continue
		}
		if stringAtPath(c, key) != tag {
			return false, false
		}
		setStringAtPath(a, key, tag)
		changed = true
	}
	return changed && reflect.DeepEqual(a, b), reflect.DeepEqual(b, c)
}
