// Package product defines first-class product resources independently of their
// compatibility projections and deployment controllers.
package product

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/google/uuid"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/envconfig"
	"github.com/suparcloud/suparship/internal/rbac"
)

type Organization struct {
	ID            string        `json:"id"`
	Slug          string        `json:"slug"`
	DisplayName   string        `json:"displayName,omitempty"`
	Configuration Configuration `json:"configuration,omitempty"`
}
type Project struct {
	ID                   string        `json:"id"`
	OrganizationID       string        `json:"organizationId"`
	Slug                 string        `json:"slug"`
	DisplayName          string        `json:"displayName,omitempty"`
	Description          string        `json:"description,omitempty"`
	Configuration        Configuration `json:"configuration,omitempty"`
	PreviewConfiguration Configuration `json:"previewConfiguration,omitempty"`
	PreviewsEnabled      bool          `json:"previewsEnabled"`
	Archived             bool          `json:"archived,omitempty"`
	LegacyScopeID        string        `json:"legacyScopeId,omitempty"`
	LegacyStackID        string        `json:"legacyStackId,omitempty"`
}
type Configuration struct {
	EnvConfig        envconfig.EnvConfig                    `json:"envConfig,omitempty"`
	Values           map[string]any                         `json:"values,omitempty"`
	RawValues        map[string]any                         `json:"rawValues,omitempty"`
	SecretRefs       []domain.AppSecretRef                  `json:"secretRefs,omitempty"`
	ClusterOverrides map[string]domain.ClusterValueOverride `json:"clusterOverrides,omitempty"`
}
type Service struct {
	ID          string      `json:"id"`
	ProjectID   string      `json:"projectId"`
	Slug        string      `json:"slug"`
	DisplayName string      `json:"displayName,omitempty"`
	Spec        ServiceSpec `json:"spec"`
}

// ServiceSpec describes one chart and its configuration. Legacy chart value
// shapes and variable selection are retained until the chart is migrated.
type ServiceSpec struct {
	PreviewStorage              []domain.PreviewMount                 `json:"previewStorage,omitempty"`
	Template                    domain.AppTemplateRef                 `json:"template"`
	Type                        domain.ComponentType                  `json:"type,omitempty"`
	Enabled                     bool                                  `json:"enabled"`
	Stateful                    bool                                  `json:"stateful,omitempty"`
	ExposeMode                  domain.ExposeMode                     `json:"exposeMode,omitempty"`
	Configuration               Configuration                         `json:"configuration,omitempty"`
	InheritProjectVars          *bool                                 `json:"inheritProjectVars,omitempty"`
	EnvVars                     []domain.ComponentEnvVar              `json:"envVars,omitempty"`
	Images                      []domain.ComponentImage               `json:"images,omitempty"`
	PreviewOverrides            map[string]domain.PreviewOverride     `json:"previewOverrides,omitempty"`
	PreviewEnabled              *bool                                 `json:"previewEnabled,omitempty"`
	ReleaseValidationEnabled    *bool                                 `json:"releaseValidationEnabled,omitempty"`
	ReleaseValidationDataPolicy string                                `json:"releaseValidationDataPolicy,omitempty"`
	EnvironmentOverrides        map[string]ServiceEnvironmentOverride `json:"environmentOverrides,omitempty"`
}
type ServiceEnvironmentOverride struct {
	Configuration   Configuration                `json:"configuration,omitempty"`
	TemplateVersion string                       `json:"templateVersion,omitempty"`
	EnvVars         *domain.ComponentEnvOverride `json:"envVars,omitempty"`
}
type Environment struct {
	ID                     string                    `json:"id"`
	ProjectID              string                    `json:"projectId"`
	Slug                   string                    `json:"slug"`
	DisplayName            string                    `json:"displayName,omitempty"`
	Order                  int                       `json:"order,omitempty"`
	Type                   domain.AppEnvironmentType `json:"type,omitempty"`
	BaseEnvironment        string                    `json:"baseEnvironment,omitempty"`
	InheritedConfiguration Configuration             `json:"inheritedConfiguration,omitempty"`
	Configuration          Configuration             `json:"configuration,omitempty"`
	PreviewConfiguration   Configuration             `json:"previewConfiguration,omitempty"`
}
type Team struct {
	ID             string   `json:"id"`
	OrganizationID string   `json:"organizationId"`
	Slug           string   `json:"slug"`
	DisplayName    string   `json:"displayName,omitempty"`
	Members        []string `json:"members,omitempty"`
}
type PrincipalType string

const (
	PrincipalTeam  PrincipalType = "team"
	PrincipalUser  PrincipalType = "user"
	PrincipalGroup PrincipalType = "group"
)

type AccessBinding struct {
	ProjectID     string        `json:"projectId"`
	PrincipalType PrincipalType `json:"principalType"`
	PrincipalID   string        `json:"principalId"`
	Role          rbac.Role     `json:"role"`
}

func (b AccessBinding) ID() string {
	return legacyID("binding", b.ProjectID, string(b.PrincipalType), b.PrincipalID)
}

// EffectiveRole evaluates current membership, so removal of a Team or member
// immediately removes any privileges that depended on it.
func EffectiveRole(project Project, teams []Team, bindings []AccessBinding, user string, groups []string) (rbac.Role, bool) {
	members := map[string]bool{}
	for _, team := range teams {
		if team.OrganizationID != project.OrganizationID {
			continue
		}
		for _, name := range team.Members {
			if name == user {
				members[team.ID] = true
			}
		}
	}
	groupSet := map[string]bool{}
	for _, group := range groups {
		groupSet[group] = true
	}
	var role rbac.Role
	for _, binding := range bindings {
		if binding.ProjectID != project.ID {
			continue
		}
		matched := binding.PrincipalType == PrincipalTeam && members[binding.PrincipalID] ||
			binding.PrincipalType == PrincipalUser && binding.PrincipalID == user ||
			binding.PrincipalType == PrincipalGroup && groupSet[binding.PrincipalID]
		if matched && rbac.RoleLevel(binding.Role) > rbac.RoleLevel(role) {
			role = binding.Role
		}
	}
	return role, role != ""
}

var slugPattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func ValidateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf("invalid slug %q: use 1-63 lowercase DNS-label characters", slug)
	}
	return nil
}
func NewID() string { return uuid.NewString() }
func legacyID(kind string, parts ...string) string {
	raw, _ := json.Marshal(append([]string{kind}, parts...))
	digest := sha256.Sum256(raw)
	return kind + "-" + hex.EncodeToString(digest[:16])
}
func LegacyProjectID(scope, app string) string { return legacyID("project", scope, app) }
func LegacyServiceID(scope, app, component string) string {
	raw, _ := json.Marshal([]string{scope, app, component})
	sum := sha256.Sum256(raw)
	return "svc-" + hex.EncodeToString(sum[:20])
}
