package registry

import (
	"context"
	"fmt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
)

func ValidateList(entries []Config) error {
	if len(entries) > 100 {
		return fmt.Errorf("registry: at most 100 registries are supported")
	}
	ids, hosts := map[string]bool{}, map[string]bool{}
	for i, c := range entries {
		if c.ID == "" && i != 0 {
			return fmt.Errorf("registry: id is required")
		}
		id := c.ID
		if id == "" {
			id = "default"
		}
		if ids[id] {
			return fmt.Errorf("registry: duplicate id %q", id)
		}
		ids[id] = true
		if c.URL != "" {
			host := strings.ToLower(c.URL)
			if hosts[host] {
				return fmt.Errorf("registry: duplicate host %q", c.URL)
			}
			hosts[host] = true
		}
		if err := c.Validate(); err != nil {
			return fmt.Errorf("registry %d: %w", i+1, err)
		}
		if (c.Mode() == "accessKey" || c.Mode() == "iamRole") && (c.Credentials["awsAccessKeyID"] != "" || c.Credentials["awsSecretAccessKey"] != "" || c.Credentials["awsSessionToken"] != "") && (c.Credentials["awsAccessKeyID"] == "" || c.Credentials["awsSecretAccessKey"] == "") {
			return fmt.Errorf("registry: provide both AWS access key ID and secret access key")
		}
		for key := range c.Credentials {
			switch key {
			case "password", "awsAccessKeyID", "awsSecretAccessKey", "awsSessionToken", "clientSecret":
			default:
				return fmt.Errorf("registry: unsupported credential key %q", key)
			}
		}
	}
	return nil
}

// saveCredentials writes to the selected platform backend. Existing Kubernetes
// references migrate on save when a backend is wired; their source Secrets are
// retained so a failed ConfigMap write cannot lose the previous credentials.
func (s *Store) saveCredentials(ctx context.Context, c *Config) error {
	data := map[string][]byte{}
	for key, value := range c.Credentials {
		if value != "" {
			data[key] = []byte(value)
		}
	}
	c.Credentials = nil
	if len(data) == 0 {
		if c.CredentialRef != "" || c.AuthSecretRef == "" || s.credentialsStore == nil {
			return nil
		}
		var err error
		data, err = s.credentialData(ctx, c)
		if err != nil {
			return fmt.Errorf("read legacy registry credentials for migration: %w", err)
		}
	}
	if s.credentialsStore == nil {
		return fmt.Errorf("registry: platform secrets backend is not configured")
	}
	ref := "registry-" + c.ID
	if err := s.credentialsStore.SavePlatformCredentials(ctx, ref, data); err != nil {
		return fmt.Errorf("save registry credentials to platform backend: %w", err)
	}
	c.CredentialRef = ref
	c.AuthSecretRef = ""
	return nil
}

// credentialData is the only source-credential read path. A configured backend
// reference never falls back to Kubernetes on a missing item or backend error.
func (s *Store) credentialData(ctx context.Context, c *Config) (map[string][]byte, error) {
	if c.CredentialRef != "" {
		if s.credentialsStore == nil {
			return nil, fmt.Errorf("registry: platform secrets backend is not configured")
		}
		return s.credentialsStore.LoadPlatformCredentials(ctx, c.CredentialRef)
	}
	if c.AuthSecretRef == "" {
		return nil, fmt.Errorf("registry: credentials are not configured")
	}
	sec, err := s.client.CoreV1().Secrets(namespace).Get(ctx, c.AuthSecretRef, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return sec.Data, nil
}

// CheckCredentials reports availability without exposing secret values to HTTP handlers.
func (s *Store) CheckCredentials(ctx context.Context, c *Config) error {
	data, err := s.credentialData(ctx, c)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("registry: credential item is empty")
	}
	return nil
}
