package server

import (
	"context"
	"fmt"

	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const IntegrationCredentialsSecret = "suparship-org-integrations"
const integrationNamespace = "suparship-system"

// LoadIntegrationCredentials resolves immutable references through the selected
// backend. A referenced credential never falls back to a legacy Kubernetes Secret.
func LoadIntegrationCredentials(ctx context.Context, client kubernetes.Interface, store secrets.PlatformCredentialStore, cfg rbac.OrgIntegrations) (map[string][]byte, error) {
	data := map[string][]byte{}
	for _, key := range []string{"slackBotToken", "githubToken"} {
		token, err := loadIntegrationCredential(ctx, client, store, cfg, key)
		if err != nil {
			return nil, err
		}
		if len(token) > 0 {
			data[key] = token
		}
	}
	return data, nil
}

// Resolve each provider independently so unavailable unused credentials cannot
// prevent another provider from delivering its notification.
func loadIntegrationCredential(ctx context.Context, client kubernetes.Interface, store secrets.PlatformCredentialStore, cfg rbac.OrgIntegrations, key string) ([]byte, error) {
	var ref string
	switch key {
	case "slackBotToken":
		ref = cfg.Slack.CredentialRef
	case "githubToken":
		ref = cfg.GitHub.CredentialRef
	default:
		return nil, fmt.Errorf("unknown integration credential")
	}
	if ref != "" {
		if store == nil {
			return nil, fmt.Errorf("integration credential backend unavailable")
		}
		item, err := store.LoadPlatformCredentials(ctx, ref)
		if err != nil || len(item["token"]) == 0 {
			return nil, fmt.Errorf("integration credential backend unavailable")
		}
		return item["token"], nil
	}
	if cfg.CredentialsMigrated {
		return nil, nil
	}
	legacy, err := loadLegacyIntegrationSecret(ctx, client)
	if err != nil {
		return nil, fmt.Errorf("legacy integration credentials unavailable")
	}
	if legacy == nil {
		return nil, nil
	}
	return legacy.Data[key], nil
}

func loadLegacyIntegrationSecret(ctx context.Context, client kubernetes.Interface) (*corev1.Secret, error) {
	if client == nil {
		return nil, nil
	}
	secret, err := client.CoreV1().Secrets(integrationNamespace).Get(ctx, IntegrationCredentialsSecret, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return secret, err
}

func deleteLegacyIntegrationSecret(ctx context.Context, client kubernetes.Interface, secret *corev1.Secret) error {
	if client == nil || secret == nil {
		return nil
	}
	for key := range secret.Data {
		if key != "slackBotToken" && key != "githubToken" {
			return fmt.Errorf("legacy integration secret contains unrelated fields")
		}
	}
	uid, version := secret.UID, secret.ResourceVersion
	err := client.CoreV1().Secrets(integrationNamespace).Delete(ctx, IntegrationCredentialsSecret, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// Copy the value fields we mutate so failed persistence cannot change a
// pointer-backed store (used by local development and some OrgStore adapters).
type integrationOrgStore struct{ rbac.OrgStore }

func (s integrationOrgStore) GetOrg(ctx context.Context) (*rbac.Org, error) {
	org, err := s.OrgStore.GetOrg(ctx)
	if err != nil {
		return nil, err
	}
	copy := *org
	return &copy, nil
}
