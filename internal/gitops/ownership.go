package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Inventory entries refer to exact Git blobs. A path, label or filename alone
// never establishes ownership, including on the first run after an upgrade.
const inventoryFile = ".suparship-ownership.json"

type inventory map[string]string

func loadInventory(root string) (inventory, error) {
	m := inventory{}
	path := filepath.Join(root, inventoryFile)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid ownership inventory")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &m); err != nil || m == nil {
		return nil, fmt.Errorf("invalid ownership inventory")
	}
	return m, nil
}

func gitBytes(ctx context.Context, repo string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	return cmd.Output()
}

// fileScope recognizes the layouts produced by the publisher. Shared chart
// sources, ApplicationSets and namespace manifests are never app-owned.
func fileScope(root, rel string) (project, app string) {
	parts := strings.Split(rel, "/")
	if len(parts) < 2 {
		return
	}
	if parts[0] == "envs" || parts[0] == "envs-external" {
		i := 2
		if len(parts) > 2 && parts[2] == "_clusters" {
			i = 4
		}
		values := len(parts) == i+4 && parts[i+1] == "services" && parts[i+3] == "values.yaml"
		metadata := len(parts) == i+2 && parts[i+1] == "project.yaml"
		if values || metadata {
			target := parts[i]
			var identity layoutIdentity
			data, err := os.ReadFile(filepath.Join(root, ".suparship", "layouts", target+".json"))
			if err == nil && json.Unmarshal(data, &identity) == nil && identity.Name == target && identity.Target == target {
				return identity.Scope, identity.Name
			}
			if metadata {
				return "", ""
			}
		}
	}
	switch parts[0] {
	case "_infra":
		if len(parts) == 2 && strings.HasSuffix(rel, "-appproject.yaml") {
			return strings.TrimSuffix(parts[1], "-appproject.yaml"), ""
		}
		if !strings.HasSuffix(rel, ".yaml") && !strings.HasSuffix(rel, ".yml") {
			return
		}
		path := filepath.Join(root, rel)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		var doc struct {
			Kind     string
			Metadata struct {
				Name   string
				Labels map[string]string
			}
			Spec struct{ Project string }
		}
		if yaml.Unmarshal(data, &doc) != nil {
			return
		}
		if doc.Kind == "AppProject" {
			return doc.Metadata.Name, ""
		}
		if doc.Kind == "Namespace" {
			return doc.Metadata.Labels[labelProject], ""
		}
		project = doc.Metadata.Labels[labelProject]
		if project == "" {
			project = doc.Spec.Project
		}
		return project, doc.Metadata.Labels[labelApp]
	case ".suparship":
		if len(parts) == 3 && parts[1] == "layouts" {
			var marker layoutIdentity
			data, err := os.ReadFile(filepath.Join(root, rel))
			if err == nil && json.Unmarshal(data, &marker) == nil && marker.Workspace && marker.Name+".json" == parts[2] {
				return marker.Scope, marker.Name
			}
		}
		if len(parts) >= 5 && parts[1] == "releases" {
			return parts[2], parts[3]
		}
	case "previews":
		if len(parts) >= 5 {
			return parts[2], parts[4]
		}
		if len(parts) >= 3 {
			return parts[2], ""
		}
	case "envs", "envs-external", "_app-resources", "_validation-resources", composedAppsDir:
		if parts[1] == "previews" || parts[1] == composedPreviewsSubdir {
			if len(parts) >= 6 {
				return parts[3], parts[5]
			}
		} else if len(parts) >= 3 && parts[2] == "_clusters" {
			if len(parts) >= 6 {
				return parts[4], parts[5]
			}
		} else if len(parts) >= 3 {
			if len(parts) >= 4 {
				return parts[2], parts[3]
			}
			return parts[2], ""
		}
	}
	return
}

func (p *Publisher) updateInventory(ctx context.Context, repo string) error {
	return p.updateMovedInventory(ctx, repo, nil)
}

// moves links old paths to their exact destinations in a reviewed layout transfer.
func (p *Publisher) updateMovedInventory(ctx context.Context, repo string, moves map[string]string) error {
	root := p.outputDir(repo)
	m, err := loadInventory(root)
	if err != nil {
		return err
	}
	raw, err := gitBytes(ctx, repo, "diff", "--cached", "--raw", "--no-abbrev", "--no-renames", "-z")
	if err != nil {
		return err
	}
	fields := bytes.Split(raw, []byte{0})
	changed := false
	connections := map[string]bool{}
	var keys map[string][]string
	original := maps.Clone(m)
	for i := 0; i+1 < len(fields); i += 2 {
		meta := strings.Fields(string(fields[i]))
		if len(meta) != 5 {
			return fmt.Errorf("invalid staged change")
		}
		path := string(fields[i+1])
		rel, ok := strings.CutPrefix(path, p.relativeOutputPath(""))
		if !ok || rel == inventoryFile {
			continue
		}
		old, newID, status := meta[2], meta[3], meta[4]
		if recorded, known := m[rel]; known {
			if recorded != old {
				if !strings.HasSuffix(rel, "/values.yaml") || (status != "M" && moves[path] == "") {
					return fmt.Errorf("externally modified GitOps file %s", rel)
				}
				if keys == nil {
					keys = p.promotionKeys(ctx, repo, original)
				}
				check := newID
				if status == "D" && moves[path] != "" {
					dst, err := gitBytes(ctx, repo, "rev-parse", ":"+moves[path])
					if err == nil && strings.TrimSpace(string(dst)) == old {
						check = old
					}
				}
				valid, same := p.promotedValues(ctx, repo, rel, recorded, old, check, keys["./src/"+path])
				if !valid || meta[0] != ":100644" || (status != "D" && meta[1] != "100644") {
					return fmt.Errorf("externally modified GitOps file %s", rel)
				}
				if same && status == "M" {
					// Preserve Kargo's exact formatting when adding a sibling.
					if err := p.git(ctx, repo, "restore", "--source=HEAD", "--staged", "--worktree", "--", path); err != nil {
						return err
					}
					newID = old
				}
			}
			if status == "D" {
				delete(m, rel)
			} else {
				m[rel] = newID
			}
			changed = true
			continue
		}
		project, app := fileScope(root, rel)
		if status == "D" && project != "" {
			// Publishing can prune stale trees as well as create files. Refuse
			// untracked deletions in app trees, including mixed managed/external directories.
			original, err := gitBytes(ctx, repo, "cat-file", "blob", old)
			if err != nil {
				return err
			}
			header := generatedByHeader(rel, p.cfg.Branding)
			if header == "" || !bytes.HasPrefix(original, []byte(header)) {
				return fmt.Errorf("refusing to remove external file %s", rel)
			}
		}
		if project == "" {
			continue
		}
		if status != "A" {
			// Existing files are never claimed retroactively. Connected projects
			// must not overwrite files that predate the connection.
			if p.cfg.ConnectedProject != nil {
				connected, checked := connections[project]
				if !checked {
					connected, err = p.cfg.ConnectedProject(ctx, project)
					if err != nil {
						return err
					}
					connections[project] = connected
				}
				if connected {
					return fmt.Errorf("refusing to modify external file %s", rel)
				}
			}
			continue
		}
		if (app == "" && rel != "_infra/"+project+"-appproject.yaml") || meta[1] != "100644" {
			continue
		}
		// The two workspace metadata files are generated without a YAML
		// preamble. Track only new files tied to the project marker.
		if strings.HasPrefix(rel, ".suparship/layouts/") || (strings.HasPrefix(rel, "envs/") && strings.HasSuffix(rel, "/project.yaml") && len(strings.Split(rel, "/")) == 4) {
			m[rel] = newID
			changed = true
			continue
		}
		header := generatedByHeader(rel, p.cfg.Branding)
		if header == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return err
		}
		if !bytes.HasPrefix(data, []byte(header)) {
			continue
		}
		m[rel] = newID
		changed = true
	}
	if !changed {
		return nil
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(root, inventoryFile), append(data, '\n'), 0644); err != nil {
		return err
	}
	return p.git(ctx, repo, "add", "--", p.relativeOutputPath(inventoryFile))
}

type DeletionPlan struct {
	Remove     []string `json:"remove"`
	Keep       []string `json:"keep"`
	AppProject string   `json:"appProject,omitempty"`
	Revision   string   `json:"revision"`
}

func (p *Publisher) deletionPlan(ctx context.Context, repo, project, app string) (DeletionPlan, error) {
	plan := DeletionPlan{Remove: []string{}, Keep: []string{}}
	root := p.outputDir(repo)
	m, err := loadInventory(root)
	if err != nil {
		return plan, err
	}
	head, err := gitBytes(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return plan, err
	}
	plan.Revision = strings.TrimSpace(string(head))
	files, err := gitBytes(ctx, repo, "ls-files", "--stage", "-z")
	if err != nil {
		return plan, err
	}
	for _, line := range bytes.Split(files, []byte{0}) {
		meta, path, ok := strings.Cut(string(line), "\t")
		if !ok {
			continue
		}
		rel, ok := strings.CutPrefix(path, p.relativeOutputPath(""))
		if !ok {
			continue
		}
		proj, svc := fileScope(root, rel)
		// Older layouts have no inventory. Treat matches as external
		// dependencies, even if a similarly named app exists in the store.
		if proj == "" && app == "" {
			parts := strings.Split(rel, "/")
			if len(parts) >= 3 && ((!isReservedTopLevelDir(parts[0]) && parts[1] == project) || (parts[0] == "previews" && parts[1] == project)) {
				plan.Keep = append(plan.Keep, rel)
			}
		}
		if proj != project || (app != "" && svc != app) {
			continue
		}
		fields := strings.Fields(meta)
		if fields[0] != "100644" || m[rel] != fields[1] {
			plan.Keep = append(plan.Keep, rel)
		} else if rel == "_infra/"+project+"-appproject.yaml" {
			plan.AppProject = rel
		} else if svc != "" {
			plan.Remove = append(plan.Remove, rel)
		}
	}
	return plan, nil
}

// Remove only verified files. Empty directories disappear from Git naturally.
func (p *Publisher) removeOwned(repo string, paths []string) error {
	for _, rel := range paths {
		if err := os.Remove(p.outputDir(repo, rel)); err != nil {
			return err
		}
	}
	return nil
}

func (p *Publisher) ProjectCleanup(ctx context.Context, project, action, revision string) (DeletionPlan, error) {
	var plan DeletionPlan
	err := p.withClonedRepo(ctx, func(repo string) error {
		var err error
		plan, err = p.deletionPlan(ctx, repo, project, "")
		if err != nil {
			return err
		}
		if action == "preview" {
			return nil
		}
		if revision != "" && plan.Revision != revision {
			return fmt.Errorf("GitOps revision changed; review deletion again")
		}
		paths := plan.Remove
		if action == "infra" {
			if plan.AppProject == "" || len(plan.Keep) > 0 || len(paths) > 0 {
				return nil
			}
			paths = []string{plan.AppProject}
		} else if action != "apps" {
			return fmt.Errorf("invalid project cleanup action")
		}
		if len(paths) == 0 {
			return nil
		}
		if err = p.removeOwned(repo, paths); err != nil {
			return err
		}
		if err = p.commitAndPush(ctx, repo, "Remove managed "+action+" for "+project); err != nil {
			return err
		}
		head, err := gitBytes(ctx, repo, "rev-parse", "HEAD")
		plan.Revision = strings.TrimSpace(string(head))
		return err
	})
	return plan, err
}
