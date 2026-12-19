package server

import (
	"context"
	"fmt"
	"sort"

	"github.com/suparcloud/suparship/internal/envconfig"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/seal"
	"github.com/suparcloud/suparship/internal/secrets"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	sigyaml "sigs.k8s.io/yaml"
)

// Derive targets from the same snapshot as the values. Never enumerate
// arbitrary namespace Secrets, user sessions, or workload kubeconfigs.
func (h *exportHandler) credentialTargets(v *helmValues) []types.NamespacedName {
	set := map[types.NamespacedName]bool{}
	add := func(name string) {
		if name != "" {
			set[types.NamespacedName{Namespace: secrets.SystemNamespace, Name: name}] = true
		}
	}
	platform := func(ref string) {
		if ref != "" && v.Secrets.Backend == string(secrets.BackendK8s) {
			set[types.NamespacedName{Namespace: secrets.GlobalVaultName(), Name: secrets.ItemName(secrets.GlobalScope(), secrets.TierPlatform, ref)}] = true
		}
	}
	if v.Admin != nil {
		ref := v.Admin.Secret
		set[types.NamespacedName{Namespace: ref.Namespace, Name: ref.Name}] = true
	} else {
		add("suparship-admin-auth")
	}
	add(gitops.ManagedCredentialSecretName)
	add(secrets.VaultTokenSecretName)
	add(secrets.SATokenSecretName)
	add("suparship-change-review-settings")
	if v.ChangeReviews != nil && v.ChangeReviews.ArgoAPI != nil {
		add(v.ChangeReviews.ArgoAPI.ExistingSecret)
	}
	if v.AI != nil {
		platform(v.AI.CredentialRef)
	}
	if i := v.Integrations; i != nil {
		platform(i.Slack.CredentialRef)
		platform(i.GitHub.CredentialRef)
		if !i.CredentialsMigrated {
			add(IntegrationCredentialsSecret)
		}
	}
	if v.Auth != nil && v.Auth.OIDC != nil {
		add(v.Auth.OIDC.ClientSecretRef.Name)
	}
	if v.GitOps != nil {
		add(v.GitOps.ExistingSecret)
	}
	for _, c := range v.Clusters {
		add(secrets.VaultTokenStashName(c.Name))
		add(secrets.ConnectTokenStashName(secrets.ClusterStashKey(c.Name)))
	}
	for _, r := range v.Registries {
		add(r.AuthSecretRef)
		platform(r.CredentialRef)
	}
	if v.Templates != nil {
		for _, t := range v.Templates.External {
			add(t.ExistingSecret)
		}
	}
	var targets []types.NamespacedName
	for key := range set {
		targets = append(targets, key)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].String() < targets[j].String() })
	return targets
}

// Preserve the producer, never a snapshot of its rotating output. Read only
// manifests targeting platform credentials, excluding status and API metadata.
func (h *exportHandler) externalSources(ctx context.Context, ns string, wanted map[types.NamespacedName]bool) (map[string]map[string]any, error) {
	out := map[string]map[string]any{}
	if h.dynClient == nil {
		return out, nil
	}
	for _, version := range []string{"v1", "v1beta1"} {
		gvr := schema.GroupVersionResource{Group: "external-secrets.io", Version: version, Resource: "externalsecrets"}
		list, err := h.dynClient.Resource(gvr).Namespace(ns).List(ctx, metav1.ListOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, item := range list.Items {
			name, _, err := unstructured.NestedString(item.Object, "spec", "target", "name")
			if err != nil {
				return nil, err
			}
			if name == "" {
				name = item.GetName()
			}
			if !wanted[types.NamespacedName{Namespace: ns, Name: name}] {
				continue
			}
			if out[name] != nil {
				return nil, fmt.Errorf("multiple ExternalSecrets target %s/%s", ns, name)
			}
			spec, found, err := unstructured.NestedMap(item.Object, "spec")
			if err != nil || !found {
				return nil, fmt.Errorf("invalid ExternalSecret %s", item.GetName())
			}
			// Inline templates may contain plaintext. Never copy them into Git.
			if _, found, _ := unstructured.NestedFieldNoCopy(spec, "target", "template", "data"); found {
				return nil, fmt.Errorf("ExternalSecret %s contains inline template data", item.GetName())
			}
			out[name] = map[string]any{"apiVersion": gvr.GroupVersion().String(), "kind": "ExternalSecret", "metadata": map[string]any{"name": item.GetName(), "namespace": ns}, "spec": spec}
		}
		break
	}
	return out, nil
}

func (h *exportHandler) collectExtraObjects(ctx context.Context, v *helmValues) error {
	if h.kubeClient == nil {
		return fmt.Errorf("kubernetes client not configured")
	}
	if err := v.exportSecretRefs("suparship-envsecrets-org", v.EnvConfig); err != nil {
		return err
	}
	for _, env := range v.Environments {
		if err := v.exportSecretRefs("suparship-envsecrets-env-"+env.Name, env.EnvConfig); err != nil {
			return err
		}
	}
	targets := h.credentialTargets(v)
	wanted := map[types.NamespacedName]bool{}
	for _, key := range targets {
		wanted[key] = true
	}
	sources := map[string]map[string]map[string]any{}
	var cert []byte
	var err error
	for _, key := range targets {
		ns, name := key.Namespace, key.Name
		if sources[ns] == nil {
			sources[ns], err = h.externalSources(ctx, ns, wanted)
			if err != nil {
				return err
			}
		}
		if obj := sources[ns][name]; obj != nil {
			v.ExtraObjects = append(v.ExtraObjects, obj)
			continue
		}
		sec, err := h.kubeClient.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) && ns != secrets.GlobalVaultName() {
			v.skippedSecrets = append(v.skippedSecrets, name)
			continue
		}
		if err != nil {
			return fmt.Errorf("reading %s: %w", key, err)
		}
		for _, owner := range sec.OwnerReferences {
			if owner.Kind == "ExternalSecret" {
				return fmt.Errorf("unresolved ExternalSecret owner of %s", key)
			}
		}
		if cert == nil {
			if h.fetchCert != nil {
				cert, err = h.fetchCert(ctx, h.kubeClient)
			} else {
				cert, err = seal.FetchCert(ctx, h.kubeClient, seal.FetchOptions{})
			}
			if err != nil {
				return err
			}
		}
		labels := map[string]string{"suparship.io/managed-by": "suparship"}
		if typ := sec.Labels["suparship.io/type"]; typ != "" {
			labels["suparship.io/type"] = typ
		}
		raw, err := seal.BuildSealedSecret(cert, seal.SealedSecretInput{Name: name, Namespace: ns, Scope: seal.ScopeStrict, Data: sec.Data, Type: string(sec.Type), Labels: labels})
		if err != nil {
			return fmt.Errorf("sealing %s: %w", key, err)
		}
		var obj map[string]any
		if err := sigyaml.Unmarshal([]byte(raw), &obj); err != nil {
			return err
		}
		if server := sec.Annotations["suparship.io/argocd-server"]; server != "" {
			if err := unstructured.SetNestedStringMap(obj, map[string]string{"suparship.io/argocd-server": server}, "spec", "template", "metadata", "annotations"); err != nil {
				return err
			}
		}
		v.ExtraObjects = append(v.ExtraObjects, obj)
	}
	return nil
}

// Legacy per-key references use the provider stores documented by envconfig.
// Keep these separate from the app publisher's workload-scoped resources.
func (v *helmValues) exportSecretRefs(name string, cfg envconfig.EnvConfig) error {
	if len(cfg.SecretRefs) == 0 {
		return nil
	}
	if err := envconfig.ValidateEnvConfig(cfg); err != nil {
		return err
	}
	manifest := gitops.ESOExternalSecretConfig{Name: name, Namespace: secrets.SystemNamespace, Branding: v.Branding, RefreshInterval: v.Secrets.ExternalSecrets.EffectiveRefreshInterval(), StoreName: "suparship-" + cfg.SecretRefs[0].Provider}
	for _, ref := range cfg.SecretRefs {
		manifest.Data = append(manifest.Data, gitops.ESODataRef{SecretKey: ref.EnvKey, ItemKey: ref.Name, Property: ref.Key, StoreName: "suparship-" + ref.Provider})
	}
	var obj map[string]any
	if err := sigyaml.Unmarshal([]byte(gitops.BuildExternalSecretYAML(manifest)), &obj); err != nil {
		return err
	}
	v.ExtraObjects = append(v.ExtraObjects, obj)
	return nil
}
