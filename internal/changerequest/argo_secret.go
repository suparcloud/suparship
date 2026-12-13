package changerequest

import (
	"context"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type ArgoAPIReference struct {
	Server         string `json:"server"`
	ExistingSecret string `json:"existingSecret"`
	TokenKey       string `json:"tokenKey"`
}

// Resolve on every service lookup to follow rotation. Only a cluster operator
// can authorize sending this credential to the selected TLS endpoint.
func (m *Manager) resolveArgo(ctx context.Context, c *Config) error {
	ref := c.ArgoAPI
	if ref == nil {
		return nil
	}
	if len(validation.IsDNS1123Subdomain(ref.ExistingSecret)) != 0 || len(validation.IsConfigMapKey(ref.TokenKey)) != 0 || len(validation.IsDNS1123Subdomain(ref.Server)) != 0 {
		return fmt.Errorf("enter an ArgoCD hostname without scheme or path, a Secret name and a valid token key")
	}
	secret, err := m.Store.Client.CoreV1().Secrets(namespace).Get(ctx, ref.ExistingSecret, metav1.GetOptions{})
	if err != nil || secret.Annotations["suparship.io/argocd-server"] != ref.Server {
		return fmt.Errorf("check that the Secret in %s is readable and annotated with suparship.io/argocd-server=%s", namespace, ref.Server)
	}
	token := strings.TrimSpace(string(secret.Data[ref.TokenKey]))
	if token == "" {
		return fmt.Errorf("ArgoCD Secret token key is missing or empty")
	}
	c.ArgoServer, c.ArgoToken, c.ArgoTokenFile = ref.Server, token, ""
	return nil
}

func (m *Manager) ExportArgoAPI(ctx context.Context) (*ArgoAPIReference, error) {
	c, _, err := m.readStored(ctx)
	if err != nil || c == nil || !c.UseExistingConnections {
		return nil, err
	}
	return c.ArgoAPI, nil
}
