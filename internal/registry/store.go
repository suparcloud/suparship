package registry

import (
	"context"
	"fmt"
	"github.com/suparcloud/suparship/internal/secrets"
	"sync"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	configMapName = "suparship-registry-config"
	configMapKey  = "registry.yaml"
	namespace     = "suparship-system"
)

// Store reads and writes registry configuration from a ConfigMap.
type Store struct {
	client           kubernetes.Interface
	mu               sync.Mutex
	credentialsStore secrets.PlatformCredentialStore
}

// NewStore creates a registry Store.
func NewStore(client kubernetes.Interface, credentialStores ...secrets.PlatformCredentialStore) *Store {
	s := &Store{client: client}
	if len(credentialStores) > 0 {
		s.credentialsStore = credentialStores[0]
	}
	return s
}

// Get returns the current registry configuration.
func (s *Store) Get(ctx context.Context) (*Config, error) {
	entries, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return &Config{}, nil
	}
	return &entries[0], nil
}

// List reads either the ordered list or the legacy singleton without changing it.
func (s *Store) List(ctx context.Context) ([]Config, error) {
	cm, err := s.client.CoreV1().ConfigMaps(namespace).Get(ctx, configMapName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrConfigNotFound
		}
		return nil, fmt.Errorf("get registry configmap: %w", err)
	}

	data, ok := cm.Data[configMapKey]
	if !ok || data == "" {
		return nil, ErrConfigNotFound
	}

	var doc struct {
		Config     `yaml:",inline"`
		Registries []Config `yaml:"registries"`
	}
	if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
		return nil, fmt.Errorf("parse registry config: %w", err)
	}
	if doc.Registries != nil {
		if err := ValidateList(doc.Registries); err != nil {
			return nil, err
		}
		if len(doc.Registries) > 0 && doc.Registries[0].ID == "" {
			doc.Registries[0].ID = "default"
		}
		return doc.Registries, nil
	}
	doc.Config.ID = "default"
	return []Config{doc.Config}, nil
}

// Save persists the registry configuration.
func (s *Store) Save(ctx context.Context, cfg *Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.List(ctx)
	if err != nil && err != ErrConfigNotFound {
		return err
	}
	if len(entries) == 0 {
		entries = []Config{*cfg}
	} else {
		if cfg.ID == "" {
			cfg.ID = entries[0].ID
		}
		// Older clients do not know credentialRef. Preserve the saved backend
		// reference when their first-entry update supplies no alternative source.
		if cfg.CredentialRef == "" && cfg.AuthSecretRef == "" && cfg.ID == entries[0].ID {
			cfg.CredentialRef = entries[0].CredentialRef
		}
		entries[0] = *cfg
	}
	if err := s.saveAll(ctx, entries); err != nil {
		return err
	}
	*cfg = entries[0]
	return nil
}

func (s *Store) SaveAll(ctx context.Context, entries []Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveAll(ctx, entries)
}

func (s *Store) saveAll(ctx context.Context, entries []Config) error {
	if err := ValidateList(entries); err != nil {
		return err
	}
	for i := range entries {
		if entries[i].ID == "" {
			entries[i].ID = "default"
		}
		if err := s.saveCredentials(ctx, &entries[i]); err != nil {
			return err
		}
	}
	// Mirror the first entry for older readers and Helm/bootstrap compatibility.
	doc := struct {
		Config     `yaml:",inline"`
		Registries []Config `yaml:"registries"`
	}{Registries: entries}
	if len(entries) > 0 {
		doc.Config = entries[0]
	}
	data, err := yaml.Marshal(doc)
	if err != nil {
		return fmt.Errorf("marshal registry config: %w", err)
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      configMapName,
			Namespace: namespace,
			Labels: map[string]string{
				"suparship.io/managed-by": "suparship",
				"suparship.io/type":       "registry-config",
			},
		},
		Data: map[string]string{
			configMapKey: string(data),
		},
	}

	existing, err := s.client.CoreV1().ConfigMaps(namespace).Get(ctx, configMapName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			_, createErr := s.client.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
			if createErr != nil {
				return fmt.Errorf("create registry configmap: %w", createErr)
			}
			return nil
		}
		return fmt.Errorf("get existing registry configmap: %w", err)
	}

	existing.Data = cm.Data
	existing.Labels = cm.Labels
	_, err = s.client.CoreV1().ConfigMaps(namespace).Update(ctx, existing, metav1.UpdateOptions{})
	if err != nil {
		return fmt.Errorf("update registry configmap: %w", err)
	}
	return nil
}
