package gitops

import (
	"context"
	"path/filepath"

	core "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// Shared bindings live outside the lease and all preview ApplicationSet generators.
func (p *Publisher) PublishSharedBinding(ctx context.Context, server string, pv *core.PersistentVolume, pvc *core.PersistentVolumeClaim) error {
	return p.withClonedRepo(ctx, func(dir string) error {
		if err := p.writeSharedBinding(dir, server, pv, pvc); err != nil {
			return err
		}
		return p.commitAndPush(ctx, dir, "Provision shared preview storage "+pv.Name)
	})
}

func (p *Publisher) writeSharedBinding(dir, server string, pv *core.PersistentVolume, pvc *core.PersistentVolumeClaim) error {
	type obj = map[string]any
	name := pv.Name
	dest := obj{"server": server, "namespace": pvc.Namespace}
	repo := p.argoCDRepoURL()
	path := filepath.Join("_preview-infrastructure", name)
	resource := func(kind, wave string, spec obj) obj {
		return obj{"apiVersion": "argoproj.io/v1alpha1", "kind": kind, "metadata": obj{"name": name, "namespace": ArgoCDNamespace, "annotations": obj{"argocd.argoproj.io/sync-wave": wave}}, "spec": spec}
	}
	project := resource("AppProject", "-1", obj{"sourceRepos": []string{repo}, "destinations": []obj{dest},
		"clusterResourceWhitelist":   []obj{{"group": "", "kind": "Namespace"}, {"group": "", "kind": "PersistentVolume"}},
		"namespaceResourceWhitelist": []obj{{"group": "", "kind": "PersistentVolumeClaim"}}})
	app := resource("Application", "0", obj{"project": name, "destination": dest,
		"source":     obj{"repoURL": repo, "targetRevision": p.cfg.Branch, "path": filepath.ToSlash(filepath.Join(normalizeSubPath(p.cfg.SubPath), path))},
		"syncPolicy": obj{"automated": obj{"prune": false, "selfHeal": true}, "syncOptions": []string{"CreateNamespace=true", "FailOnSharedResource=true"}}})
	for file, data := range map[string]any{"_infra/" + name + "-project.yaml": project, "_infra/" + name + "-app.yaml": app, path + "/pv.yaml": pv, path + "/pvc.yaml": pvc} {
		b, err := yaml.Marshal(data)
		if err != nil {
			return err
		}
		if err = p.writeFile(p.outputDir(dir, file), b); err != nil {
			return err
		}
	}
	return nil
}
