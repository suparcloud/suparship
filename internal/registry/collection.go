package registry

import (
	"context"
	"fmt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// saveCredentials creates a dedicated Secret rather than modifying a user-owned
// reference. Empty credential submissions preserve the existing reference.
func (s *Store) saveCredentials(ctx context.Context, c *Config) error {
	data := map[string][]byte{}
	for key, value := range c.Credentials {
		if value != "" {
			data[key] = []byte(value)
		}
	}
	c.Credentials = nil
	if len(data) == 0 {
		return nil
	}
	if c.Mode() == "accessKey" && (len(data["awsAccessKeyID"]) == 0 || len(data["awsSecretAccessKey"]) == 0) {
		return fmt.Errorf("registry: provide both AWS access key ID and secret access key")
	}
	name := "suparship-registry-auth-" + c.ID
	sec, err := s.client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		sec = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{"suparship.io/registry-id": c.ID}}, Data: data}
		_, err = s.client.CoreV1().Secrets(namespace).Create(ctx, sec, metav1.CreateOptions{})
	} else if err == nil {
		if sec.Labels["suparship.io/registry-id"] != c.ID {
			return fmt.Errorf("registry: credential secret name is already in use")
		}
		sec.Data = data
		_, err = s.client.CoreV1().Secrets(namespace).Update(ctx, sec, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("save registry credentials: %w", err)
	}
	c.AuthSecretRef = name
	return nil
}
