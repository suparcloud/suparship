package servicemigration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/suparcloud/suparship/internal/projectrelease"
	"gopkg.in/yaml.v3"
)

// HelmProof identifies a locally downloaded, operator-reviewed immutable Helm
// chart archive and the release identity used in the deployed Application.
type HelmProof struct {
	ChartArchive  string `json:"chartArchive"`
	ArchiveDigest string `json:"archiveDigest"`
	Release       string `json:"release"`
	Namespace     string `json:"namespace"`
}

// proveTagDigest renders the actual values and a digest-pinned variation.
// It also probes a second digest on already pinned input to ensure the chart
// consumes the tag field. All differences must be confined to the matching
// container image fields. Render output is kept private.
func proveTagDigest(ctx context.Context, raw []byte, b projectrelease.Binding, a projectrelease.Artifact, proof HelmProof) (bool, error) {
	if err := (projectrelease.Snapshot{Project: "proof", Services: map[string]projectrelease.Artifact{"service": a}}).Validate(); err != nil {
		return false, err
	}
	if strings.HasPrefix(proof.Release, "-") || proof.Release == "" || strings.HasPrefix(proof.Namespace, "-") || proof.Namespace == "" {
		return false, fmt.Errorf("invalid Helm release or namespace")
	}
	archive, err := os.ReadFile(proof.ChartArchive)
	if err != nil {
		return false, fmt.Errorf("reading Helm chart archive")
	}
	sum := sha256.Sum256(archive)
	if proof.ArchiveDigest != "sha256:"+hex.EncodeToString(sum[:]) {
		return false, fmt.Errorf("Helm chart archive digest mismatch")
	}
	dir, err := os.MkdirTemp("", "suparship-helm-proof-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	chart := filepath.Join(dir, "chart.tgz")
	if err := os.WriteFile(chart, archive, 0600); err != nil {
		return false, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return false, fmt.Errorf("invalid values")
	}
	node := doc.Content[0]
	for _, key := range b.Tag {
		var child *yaml.Node
		if node.Kind != yaml.MappingNode {
			return false, fmt.Errorf("invalid tag path")
		}
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				child = node.Content[i+1]
			}
		}
		if child == nil {
			return false, fmt.Errorf("missing tag path")
		}
		node = child
	}
	pinned := node.Value == a.Tag+"@"+a.Digest
	desired := a.Tag + "@" + a.Digest
	if pinned {
		probe := "sha256:" + strings.Repeat("a", 64)
		if a.Digest == probe {
			probe = "sha256:" + strings.Repeat("b", 64)
		}
		desired = a.Tag + "@" + probe
	}
	oldImage := a.Image + ":" + node.Value
	newImage := a.Image + ":" + desired
	node.Value = desired
	modified, err := yaml.Marshal(&doc)
	if err != nil {
		return false, err
	}
	render := func(values []byte, image string) ([]any, int, error) {
		file := filepath.Join(dir, "values.yaml")
		if err := os.WriteFile(file, values, 0600); err != nil {
			return nil, 0, err
		}
		cmd := exec.CommandContext(ctx, "helm", "template", proof.Release, chart, "--namespace", proof.Namespace, "--values", file)
		cmd.Dir = dir
		output, err := cmd.Output()
		if err != nil {
			return nil, 0, fmt.Errorf("Helm template failed")
		}
		return normalizeManifest(output, image)
	}
	before, nBefore, err := render(raw, oldImage)
	if err != nil {
		return false, err
	}
	after, nAfter, err := render(modified, newImage)
	if err != nil {
		return false, err
	}
	if nBefore == 0 || nBefore != nAfter || !reflect.DeepEqual(before, after) {
		return false, fmt.Errorf("Helm render does not preserve all non-image fields or consume the exact digest pin")
	}
	return pinned, nil
}

func normalizeManifest(raw []byte, image string) ([]any, int, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var docs []any
	count := 0
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if key == "containers" || key == "initContainers" || key == "ephemeralContainers" {
					if list, ok := child.([]any); ok {
						for _, container := range list {
							if fields, ok := container.(map[string]any); ok && fields["image"] == image {
								fields["image"] = nil
								count++
							}
						}
					}
				}
				visit(child)
			}
		case []any:
			for _, child := range value {
				visit(child)
			}
		}
	}
	for {
		var doc any
		err := decoder.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, fmt.Errorf("invalid Helm rendered manifests")
		}
		if doc == nil {
			continue
		}
		// Reject YAML keys that cannot be represented as Kubernetes JSON.
		b, err := json.Marshal(doc)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid rendered object")
		}
		if err = json.Unmarshal(b, &doc); err != nil {
			return nil, 0, err
		}
		visit(doc)
		docs = append(docs, doc)
	}
	return docs, count, nil
}
