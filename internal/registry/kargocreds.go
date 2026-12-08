package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/suparcloud/suparship/internal/k8s"
)

const (
	// KargoCredSecretName is the Secret, created in each Kargo Project namespace,
	// that gives Kargo's Warehouse credentials to list/inspect image tags. It is
	// distinct from any workload imagePullSecret — Kargo discovers it by the
	// kargo.akuity.io/cred-type label and matches it to a subscription by repoURL.
	KargoCredSecretName = "suparship-registry"
	kargoCredTypeLabel  = "kargo.akuity.io/cred-type"
	kargoCredTypeImage  = "image"
)

// EnsureKargoCred provisions (or refreshes) the Kargo image-credential Secret in
// the given Kargo Project namespace from the org registry config, so Warehouses
// in that namespace can authenticate to the registry to discover image tags.
//
// Unconfigured registries are a no-op; disabled registries have their managed
// credentials removed. The namespace is
// created if missing — Kargo adopts a pre-existing namespace whose name matches
// the Project. Idempotent: safe to call on every publish / registry-config save.
func (s *Store) EnsureKargoCred(ctx context.Context, projectNamespace string) error {

	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.List(ctx)
	if err == ErrConfigNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	desired := map[string]bool{}
	var errs []error
	for i := range entries {
		cfg := &entries[i]
		if !cfg.Enabled || cfg.URL == "" || cfg.Mode() == "workloadIdentity" {
			continue
		}
		name := KargoCredSecretName
		if cfg.ID != "" && cfg.ID != "default" {
			name += "-" + cfg.ID
		}
		// Keep the previous credential if a cloud request transiently fails.
		desired[name] = true
		data, err := s.kargoCredentialData(ctx, cfg)
		if err != nil {
			previous, readErr := s.client.CoreV1().Secrets(projectNamespace).Get(ctx, name, metav1.GetOptions{})
			if readErr == nil && string(previous.Data["repoURL"]) != "^"+regexp.QuoteMeta(cfg.URL)+"(/.*)?$" {
				delete(desired, name)
			}
			errs = append(errs, fmt.Errorf("registry %s: %w", cfg.URL, err))
			continue
		}
		if err := k8s.EnsureKargoProjectNamespace(ctx, s.client, projectNamespace); err != nil {
			return err
		}
		data["repoURL"] = []byte("^" + regexp.QuoteMeta(cfg.URL) + "(/.*)?$")
		data["repoURLIsRegex"] = []byte("true")
		if err := s.upsertNamedKargoCredSecret(ctx, projectNamespace, name, data); err != nil {
			errs = append(errs, err)
		}
	}
	// Remove only our managed image credentials. This also permits switching to
	// ambient identity: stale Secrets would otherwise override Kargo's identity.
	existing, err := s.client.CoreV1().Secrets(projectNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/managed-by=suparship,kargo.akuity.io/cred-type=image"})
	if err != nil && !apierrors.IsNotFound(err) {
		errs = append(errs, err)
	}
	if existing != nil {
		for _, sec := range existing.Items {
			if (sec.Name == KargoCredSecretName || sec.Labels["suparship.io/registry-credential"] == "true") && !desired[sec.Name] {
				if err := s.client.CoreV1().Secrets(projectNamespace).Delete(ctx, sec.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Store) kargoCredentialData(ctx context.Context, cfg *Config) (map[string][]byte, error) {
	if cfg.Mode() == "accessKey" {
		sec, err := s.client.CoreV1().Secrets(namespace).Get(ctx, cfg.AuthSecretRef, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("read AWS credential secret: %w", err)
		}
		if len(sec.Data["awsAccessKeyID"]) == 0 || len(sec.Data["awsSecretAccessKey"]) == 0 {
			return nil, fmt.Errorf("AWS credential secret requires awsAccessKeyID and awsSecretAccessKey")
		}
		if len(sec.Data["awsSessionToken"]) > 0 {
			return s.cloudCredentialData(ctx, cfg)
		}
		return map[string][]byte{"awsRegion": []byte(cfg.AWSRegion), "awsAccessKeyID": sec.Data["awsAccessKeyID"], "awsSecretAccessKey": sec.Data["awsSecretAccessKey"]}, nil
	}
	if cfg.Mode() == "iamRole" || cfg.Mode() == "managedIdentity" || cfg.Mode() == "suparshipWorkloadIdentity" {
		return s.cloudCredentialData(ctx, cfg)
	}
	if cfg.Mode() == "servicePrincipal" {
		sec, err := s.client.CoreV1().Secrets(namespace).Get(ctx, cfg.AuthSecretRef, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		if len(sec.Data["clientSecret"]) == 0 {
			return nil, fmt.Errorf("ACR secret requires clientSecret")
		}
		return map[string][]byte{"username": []byte(cfg.ClientID), "password": sec.Data["clientSecret"]}, nil
	}
	username, password, err := s.credentials(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if password == "" {
		return nil, fmt.Errorf("registry auth secret %q has no usable password", cfg.AuthSecretRef)
	}
	return map[string][]byte{"username": []byte(username), "password": []byte(password)}, nil
}

func (s *Store) upsertKargoCredSecret(ctx context.Context, ns string, data map[string][]byte) error {
	return s.upsertNamedKargoCredSecret(ctx, ns, KargoCredSecretName, data)
}

func (s *Store) upsertNamedKargoCredSecret(ctx context.Context, ns, name string, data map[string][]byte) error {
	labels := map[string]string{
		"suparship.io/registry-credential": "true",
		kargoCredTypeLabel:                 kargoCredTypeImage,
		"app.kubernetes.io/managed-by":     "suparship",
	}
	existing, err := s.client.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, createErr := s.client.CoreV1().Secrets(ns).Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: labels},
			Type:       corev1.SecretTypeOpaque,
			Data:       data,
		}, metav1.CreateOptions{})
		if createErr != nil {
			return fmt.Errorf("create kargo cred secret %s/%s: %w", ns, name, createErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get kargo cred secret %s/%s: %w", ns, name, err)
	}
	if existing.Labels["app.kubernetes.io/managed-by"] != "suparship" || existing.Labels[kargoCredTypeLabel] != kargoCredTypeImage {
		return fmt.Errorf("refusing to overwrite unrelated secret %s/%s", ns, name)
	}
	for k, v := range labels {
		existing.Labels[k] = v
	}
	existing.Data = data
	existing.Type = corev1.SecretTypeOpaque
	if _, err := s.client.CoreV1().Secrets(ns).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update kargo cred secret %s/%s: %w", ns, name, err)
	}
	return nil
}

// credentials resolves a username/password for the registry from the configured
// AuthSecretRef (in the suparship-system namespace). It supports a plain
// "password" key (username taken from the config, then the secret) and a
// kubernetes.io/dockerconfigjson secret.
func (s *Store) credentials(ctx context.Context, cfg *Config) (username, password string, err error) {
	if cfg.AuthSecretRef == "" {
		return cfg.Username, "", nil
	}
	sec, err := s.client.CoreV1().Secrets(namespace).Get(ctx, cfg.AuthSecretRef, metav1.GetOptions{})
	if err != nil {
		return "", "", fmt.Errorf("get registry auth secret %q: %w", cfg.AuthSecretRef, err)
	}
	if pw, ok := sec.Data["password"]; ok && len(pw) > 0 {
		u := cfg.Username
		if u == "" {
			u = string(sec.Data["username"])
		}
		return u, string(pw), nil
	}
	if dcj, ok := sec.Data[corev1.DockerConfigJsonKey]; ok && len(dcj) > 0 {
		return credentialsFromDockerConfig(dcj, cfg.URL, cfg.Username)
	}
	return "", "", fmt.Errorf("registry auth secret %q has neither a password nor a %s key", cfg.AuthSecretRef, corev1.DockerConfigJsonKey)
}

// credentialsFromDockerConfig extracts username/password for registryURL from a
// dockerconfigjson blob, falling back to the sole auth entry when the URL isn't
// an exact key, and decoding the base64 "auth" field when explicit fields are
// absent.
func credentialsFromDockerConfig(raw []byte, registryURL, fallbackUser string) (string, string, error) {
	var dc struct {
		Auths map[string]struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Auth     string `json:"auth"`
		} `json:"auths"`
	}
	if err := json.Unmarshal(raw, &dc); err != nil {
		return "", "", fmt.Errorf("parse dockerconfigjson: %w", err)
	}
	entry, ok := dc.Auths[registryURL]
	if !ok && len(dc.Auths) == 1 {
		for _, e := range dc.Auths {
			entry, ok = e, true
		}
	}
	if !ok {
		return "", "", fmt.Errorf("dockerconfigjson has no auth entry for %q", registryURL)
	}
	u, p := entry.Username, entry.Password
	if (u == "" || p == "") && entry.Auth != "" {
		decoded, err := base64.StdEncoding.DecodeString(entry.Auth)
		if err != nil {
			return "", "", fmt.Errorf("decode auth for %q: %w", registryURL, err)
		}
		if i := strings.IndexByte(string(decoded), ':'); i >= 0 {
			u, p = string(decoded[:i]), string(decoded[i+1:])
		}
	}
	if u == "" {
		u = fallbackUser
	}
	return u, p, nil
}
