package gitops

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// ProjectExists checks the refreshed working tree without publishing anything.
func (p *Publisher) ProjectExists(ctx context.Context, name string) (bool, error) {
	var found bool
	err := p.withClonedRepo(ctx, func(repo string) error {
		var err error
		found, err = projectExistsInTree(p.outputDir(repo), name)
		return err
	})
	return found, err
}

func projectExistsInTree(root, name string) (bool, error) {
	paths := []string{filepath.Join(root, "_infra", name+"-appproject.yaml"), filepath.Join(root, "_infra", name+"-appproject.yml"), filepath.Join(root, "previews", name)}
	for _, base := range []string{"envs", "envs-external", composedAppsDir, "_app-resources", "_validation-resources", "previews", "_app-resources/previews", composedAppsDir + "/" + composedPreviewsSubdir, ""} {
		dir := filepath.Join(root, base)
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		for _, e := range entries {
			if !e.IsDir() || (base == "" && (isReservedTopLevelDir(e.Name()) || e.Name() == ".git")) {
				continue
			}
			paths = append(paths, filepath.Join(dir, e.Name(), name))
			if base != "" {
				clusters := filepath.Join(dir, e.Name(), "_clusters")
				targets, err := os.ReadDir(clusters)
				if err != nil && !os.IsNotExist(err) {
					return false, err
				}
				for _, target := range targets {
					if target.IsDir() {
						paths = append(paths, filepath.Join(clusters, target.Name(), name))
					}
				}
			}
		}
	}
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
	}
	// External AppProjects can use arbitrary filenames or multiple YAML documents.
	infra := filepath.Join(root, "_infra")
	if _, err := os.Stat(infra); os.IsNotExist(err) {
		return false, nil
	}
	found := false
	err := filepath.WalkDir(infra, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch filepath.Ext(path) {
		case ".yaml", ".yml", ".json":
		default:
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		decoder := yaml.NewDecoder(f)
		for {
			var doc struct {
				Kind     string
				Spec     struct{ Project string }
				Metadata struct {
					Name   string
					Labels map[string]string
				}
			}
			err := decoder.Decode(&doc)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if (doc.Kind == "Application" && doc.Spec.Project == name) || (doc.Kind == "AppProject" && doc.Metadata.Name == name) || doc.Metadata.Labels[labelProject] == name {
				found = true
				return filepath.SkipAll
			}
		}
	})
	return found, err
}
