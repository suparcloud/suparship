// Package registry provides the container registry configuration model and
// persistence for suparship and credentials for Kargo image discovery.
package registry

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

var (
	ErrConfigNotFound = errors.New("registry: configuration not found")
	ErrMissingURL     = errors.New("registry: url is required when enabled")
)

// Config is the container registry configuration persisted in the
// suparship-registry-config ConfigMap.
type Config struct {
	CredentialRef string `json:"credentialRef,omitempty" yaml:"credentialRef,omitempty"`
	ID            string `json:"id,omitempty" yaml:"id,omitempty"`
	Name          string `json:"name,omitempty" yaml:"name,omitempty"`
	Provider      string `json:"provider,omitempty" yaml:"provider,omitempty"`
	AuthMode      string `json:"authMode,omitempty" yaml:"authMode,omitempty"`
	AWSRegion     string `json:"awsRegion,omitempty" yaml:"awsRegion,omitempty"`
	RoleARN       string `json:"roleArn,omitempty" yaml:"roleArn,omitempty"`
	ExternalID    string `json:"externalId,omitempty" yaml:"externalId,omitempty"`
	ClientID      string `json:"clientId,omitempty" yaml:"clientId,omitempty"`
	// Credentials is write-only and is never stored in the ConfigMap.
	Credentials map[string]string `json:"credentials,omitempty" yaml:"-"`

	// Enabled controls whether registry integration is active.
	Enabled bool `json:"enabled" yaml:"enabled"`
	// URL is the registry endpoint (e.g. "ghcr.io", "registry.example.com").
	URL string `json:"url" yaml:"url"`
	// Username is the non-secret registry username.
	Username string `json:"username,omitempty" yaml:"username,omitempty"`
	// AuthSecretRef is the name of an existing K8s Secret containing
	// the registry password or .dockerconfigjson.
	AuthSecretRef string `json:"authSecretRef,omitempty" yaml:"authSecretRef,omitempty"`
	// CredentialExpiresAt is an ISO 8601 timestamp for credential health warnings.
	CredentialExpiresAt string `json:"credentialExpiresAt,omitempty" yaml:"credentialExpiresAt,omitempty"`
	// Environments lists which environments need imagePullSecrets
	// from this registry. Empty means all environments.
	Environments []string `json:"environments,omitempty" yaml:"environments,omitempty"`
	// Insecure disables TLS verification for registry operations (e.g.
	// Kargo Warehouse image subscriptions). Required when using an
	// HTTP-only registry such as a local dev registry.
	Insecure bool `json:"insecure,omitempty" yaml:"insecure,omitempty"`
}

// Validate returns an error if the config is incomplete or the registry URL
// is malformed. The URL is a registry host (e.g. "ghcr.io",
// "registry.example.com:5000"), NOT a scheme'd URL — a pasted "https://..."
// or stray whitespace breaks Kargo Warehouse image subscriptions and
// imagePullSecret generation, so reject it at the door.
func (c *Config) Validate() error {
	if c.ID != "" && !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`).MatchString(c.ID) {
		return fmt.Errorf("registry: invalid id")
	}
	if c.AuthSecretRef != "" && (len(c.AuthSecretRef) > 253 || !regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`).MatchString(c.AuthSecretRef)) {
		return fmt.Errorf("registry: invalid secret reference")
	}
	id := c.ID
	if id == "" {
		id = "default"
	}
	if c.CredentialRef != "" && c.CredentialRef != "registry-"+id {
		return fmt.Errorf("registry: credential reference must belong to this registry")
	}
	if c.CredentialRef != "" && c.AuthSecretRef != "" {
		return fmt.Errorf("registry: choose a platform credential reference or a legacy Secret reference")
	}
	if !c.Enabled {
		return nil
	}
	if c.URL == "" {
		return ErrMissingURL
	}
	if strings.TrimSpace(c.URL) != c.URL {
		return fmt.Errorf("registry: url %q has leading or trailing whitespace", c.URL)
	}
	if strings.Contains(c.URL, "://") {
		return fmt.Errorf("registry: url must be a host without a scheme (e.g. \"ghcr.io\", not %q)", c.URL)
	}
	if strings.ContainsAny(c.URL, " \t\r\n/?#@") {
		return fmt.Errorf("registry: url %q must not contain spaces", c.URL)
	}

	mode := c.Mode()
	switch c.Provider {
	case "", "generic":
		if mode != "basic" {
			return fmt.Errorf("registry: generic registries require basic authentication")
		}
	case "ecr":
		if !regexp.MustCompile(`^[0-9]{12}\.dkr\.ecr\.[a-z0-9-]+\.amazonaws\.com(\.cn)?$`).MatchString(c.URL) {
			return fmt.Errorf("registry: ECR requires a private ECR registry hostname")
		}
		if mode != "accessKey" && mode != "iamRole" && mode != "workloadIdentity" && mode != "suparshipWorkloadIdentity" && mode != "basic" {
			return fmt.Errorf("registry: unsupported ECR authentication mode")
		}
		if mode == "accessKey" || mode == "iamRole" || mode == "suparshipWorkloadIdentity" {
			if c.AWSRegion == "" {
				return fmt.Errorf("registry: AWS region is required")
			}
		}
		if mode == "iamRole" && !strings.Contains(c.RoleARN, ":role/") {
			return fmt.Errorf("registry: IAM role ARN is required")
		}
	case "acr":
		if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.azurecr\.io$`).MatchString(c.URL) {
			return fmt.Errorf("registry: ACR requires an azurecr.io hostname")
		}
		if mode != "servicePrincipal" && mode != "managedIdentity" && mode != "workloadIdentity" && mode != "suparshipWorkloadIdentity" && mode != "basic" {
			return fmt.Errorf("registry: unsupported ACR authentication mode")
		}
		if mode == "servicePrincipal" && c.ClientID == "" {
			return fmt.Errorf("registry: client ID is required")
		}
	default:
		return fmt.Errorf("registry: unsupported provider")
	}
	if c.Provider == "ecr" || c.Provider == "acr" {
		if c.Insecure {
			return fmt.Errorf("registry: cloud registries require TLS verification")
		}
	}
	host := c.URL
	if strings.Contains(host, ":") {
		var err error
		host, _, err = net.SplitHostPort(host)
		if err != nil {
			return fmt.Errorf("registry: invalid host or port")
		}
	}
	if host == "" {
		return ErrMissingURL
	}
	return nil
}

func (c Config) Mode() string {
	if c.AuthMode == "" {
		return "basic"
	}
	return c.AuthMode
}

// AppliesToEnv returns true if the given environment should receive
// imagePullSecrets from this registry. Returns true for all envs when
// Environments is empty (wildcard).
func (c *Config) AppliesToEnv(envName string) bool {
	if !c.Enabled {
		return false
	}
	if len(c.Environments) == 0 {
		return true
	}
	for _, e := range c.Environments {
		if e == envName {
			return true
		}
	}
	return false
}
