// Package changerequest implements optional, scoped GitOps configuration reviews.
package changerequest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"k8s.io/client-go/rest"
)

type Config struct {
	RequireApproval        bool         `json:"requireApproval,omitempty"`
	StatusPublisher        int64        `json:"statusPublisher,omitempty"`
	UseExistingConnections bool         `json:"useExistingConnections,omitempty"`
	GitHubToken            string       `json:"-"`
	Kubernetes             *rest.Config `json:"-"`

	PrivateKey            string            `json:"-"`
	WebhookSecret         string            `json:"-"`
	ArgoToken             string            `json:"-"`
	Repository            string            `json:"repository"`
	Branch                string            `json:"branch"`
	EligibilityRepository string            `json:"eligibilityRepository"`
	AppID                 int64             `json:"appID"`
	InstallationID        int64             `json:"installationID"`
	PrivateKeyFile        string            `json:"privateKeyFile"`
	WebhookSecretFile     string            `json:"webhookSecretFile"`
	ArgoAPI               *ArgoAPIReference `json:"argoAPI,omitempty"`
	ArgoServer            string            `json:"argoServer"`
	ArgoTokenFile         string            `json:"argoTokenFile"`
	PublicURL             string            `json:"publicURL"`
	Scopes                []Scope           `json:"scopes"`
}

type Scope struct {
	PreviewProject  string `json:"-"` // Server-resolved AppProject for temporary comparisons only.
	Project         string `json:"project"`
	App             string `json:"app"`
	Environment     string `json:"environment"`
	Component       string `json:"component,omitempty"`
	ValuesPath      string `json:"valuesPath"`
	ArgoApplication string `json:"argoApplication"`
	// SourcePosition is 1-based for multi-source Applications; zero is single-source.
	SourcePosition int `json:"sourcePosition,omitempty"`
}

func (s Scope) Key() string    { return Digest([]string{s.Project, s.App, s.Environment})[:32] }
func (s Scope) Marker() string { return ".suparship/change-reviews/" + s.Key() + ".json" }
func (c Config) Scope(project, app, env string) (Scope, bool) {
	for _, s := range c.Scopes {
		if s.Project == project && s.App == app && s.Environment == env {
			return s, true
		}
	}
	return Scope{}, false
}

var repoRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func LoadConfig(filename string) (*Config, error) {
	if filename == "" {
		return nil, nil
	}
	b, e := os.ReadFile(filename)
	if e != nil {
		return nil, e
	}
	var c Config
	if e = json.Unmarshal(b, &c); e != nil {
		return nil, e
	}
	if e = c.Validate(); e != nil {
		return nil, e
	}
	return &c, nil
}
func (c Config) Validate() error {
	if c.ArgoServer != "" && (strings.HasPrefix(c.ArgoServer, "-") || strings.ContainsAny(c.ArgoServer, " \t\r\n")) {
		return fmt.Errorf("invalid ArgoCD server")
	}

	if !repoRE.MatchString(c.Repository) || !repoRE.MatchString(c.EligibilityRepository) || (!c.UseExistingConnections && (c.AppID <= 0 || c.InstallationID <= 0)) || c.Branch == "" || strings.HasPrefix(c.Branch, "-") {
		return fmt.Errorf("change reviews require GitHub repositories, branch and App installation")
	}
	if !c.UseExistingConnections && ((c.PrivateKeyFile == "" && c.PrivateKey == "") || (c.WebhookSecretFile == "" && c.WebhookSecret == "") || (c.ArgoTokenFile == "" && c.ArgoToken == "") || c.ArgoServer == "" || !strings.HasPrefix(c.PublicURL, "https://")) {
		return fmt.Errorf("change reviews require credentials, Argo server and HTTPS publicURL")
	}
	seen := map[string]bool{}
	paths := map[string]bool{}
	for _, s := range c.Scopes {
		if !nameRE.MatchString(s.Project) || !nameRE.MatchString(s.App) || !nameRE.MatchString(s.Environment) || s.Environment == "preview" || !nameRE.MatchString(s.ArgoApplication) || s.SourcePosition < 0 {
			return fmt.Errorf("invalid change-review scope")
		}
		if path.Clean(s.ValuesPath) != s.ValuesPath || strings.HasPrefix(s.ValuesPath, "/") || strings.HasPrefix(s.ValuesPath, "../") || !strings.HasSuffix(s.ValuesPath, "/values.yaml") || strings.Contains(s.ValuesPath, "\\") {
			return fmt.Errorf("invalid values path")
		}
		suffix := "/" + s.Environment + "/" + s.Project + "/" + s.App + "/"
		if s.Component != "" {
			if !nameRE.MatchString(s.Component) {
				return fmt.Errorf("invalid component")
			}
			suffix += "components/" + s.Component + "/"
		}
		suffix += "values.yaml"
		service := s.Component
		if service == "" {
			service = s.App
		}
		nativeSuffix := "/" + s.Environment + "/" + s.App + "/services/" + service + "/values.yaml"
		if (!strings.HasSuffix(s.ValuesPath, suffix) && !strings.HasSuffix(s.ValuesPath, nativeSuffix)) || !(strings.Contains("/"+s.ValuesPath, "/envs/") || strings.Contains("/"+s.ValuesPath, "/envs-external/")) {
			return fmt.Errorf("values path must belong to the configured app/environment; fan-out scopes are not supported")
		}
		if seen[s.Key()] || paths[s.ValuesPath] {
			return fmt.Errorf("duplicate scope or values path")
		}
		seen[s.Key()] = true
		paths[s.ValuesPath] = true
	}
	return nil
}

type Patch map[string]any

// ValidatePatch accepts the same JSON-compatible object as app values.
// Empty objects are valid: replacing overrides with {} removes every override.
func ValidatePatch(p Patch) error {
	if p == nil {
		return fmt.Errorf("values must be an object")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("values must be JSON-compatible")
	}
	if len(b) > 200000 {
		return fmt.Errorf("values exceed review size limit")
	}
	return nil
}
func Digest(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func Clone[T any](v T) T { b, _ := json.Marshal(v); var out T; _ = json.Unmarshal(b, &out); return out }
func Merge(dst map[string]any, p map[string]any) {
	for k, v := range p {
		if m, ok := v.(map[string]any); ok {
			d, ok := dst[k].(map[string]any)
			if !ok {
				d = map[string]any{}
				dst[k] = d
			}
			Merge(d, m)
		} else {
			dst[k] = v
		}
	}
}

// Selected returns only the leaves changed by p, including absent values. It
// detects conflicting edits without overwriting unrelated environment settings.
func Selected(values map[string]any, p Patch) Patch {
	out := Patch{}
	for k, v := range p {
		if m, ok := v.(map[string]any); ok {
			d, _ := values[k].(map[string]any)
			out[k] = Selected(d, Patch(m))
		} else {
			out[k] = values[k]
		}
	}
	return out
}

// UsesComponentValues distinguishes composed overrides from standalone RawValues.
// Composed services, including a remaining single member, use ComponentValues.
func UsesComponentValues(a *domain.App, s Scope) bool {
	return s.Component != "" && (a.Spec.IsComposed() || len(a.Spec.Components) != 1 || a.Spec.Components[0].Name != s.Component)
}

func Values(a *domain.App, s Scope) map[string]any {
	ov := a.Spec.EnvironmentDefaults[s.Environment]
	if UsesComponentValues(a, s) {
		return ov.ComponentValues[s.Component]
	}
	return ov.RawValues
}
func Apply(a *domain.App, s Scope, p Patch) {
	if a.Spec.EnvironmentDefaults == nil {
		a.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{}
	}
	ov := a.Spec.EnvironmentDefaults[s.Environment]
	if UsesComponentValues(a, s) {
		if ov.ComponentValues == nil {
			ov.ComponentValues = map[string]map[string]any{}
		}
		if ov.ComponentValues[s.Component] == nil {
			ov.ComponentValues[s.Component] = map[string]any{}
		}
		Merge(ov.ComponentValues[s.Component], p)
	} else {
		if ov.RawValues == nil {
			ov.RawValues = map[string]any{}
		}
		Merge(ov.RawValues, p)
	}
	a.Spec.EnvironmentDefaults[s.Environment] = ov
}

type Review struct {
	User     string    `json:"user"`
	GitHubID int64     `json:"githubID"`
	Head     string    `json:"head"`
	Verdict  string    `json:"verdict"`
	Origin   string    `json:"origin"`
	At       time.Time `json:"at"`
}
type Identity struct {
	User     string `json:"user"`
	GitHubID int64  `json:"githubID"`
	Login    string `json:"login"`
}
type CheckRun struct {
	ID   int64  `json:"id"`
	Head string `json:"head"`
}

type Request struct {
	ComponentChanges  map[string][]ValueChange `json:"componentChanges,omitempty"`
	PreviewOnly       bool                     `json:"previewOnly,omitempty"`
	AppliedBy         string                   `json:"appliedBy,omitempty"`
	AppliedAt         *time.Time               `json:"appliedAt,omitempty"`
	ClosedBy          string                   `json:"closedBy,omitempty"`
	DiffCommentID     int64                    `json:"diffCommentID,omitempty"`
	DiffCommentDigest string                   `json:"diffCommentDigest,omitempty"`

	ValuesMode  bool                `json:"valuesMode,omitempty"`
	GitChanges  []ValueChange       `json:"gitChanges,omitempty"`
	GitDigest   string              `json:"gitDigest,omitempty"`
	CheckRuns   map[string]CheckRun `json:"checkRuns,omitempty"`
	ID          string              `json:"id"`
	Version     string              `json:"version"`
	Scope       Scope               `json:"scope"`
	Author      Identity            `json:"author"`
	Title       string              `json:"title"`
	Patch       Patch               `json:"patch"`
	Before      Patch               `json:"before"`
	AppDigest   string              `json:"appDigest"`
	Branch      string              `json:"branch"`
	Base        string              `json:"base"`
	Head        string              `json:"head"`
	Tree        string              `json:"tree"`
	PR          int                 `json:"pr"`
	URL         string              `json:"url"`
	State       string              `json:"state"`
	Error       string              `json:"error,omitempty"`
	Ready       bool                `json:"ready"`
	Reviews     []Review            `json:"reviews"`
	Diff        string              `json:"diff,omitempty"`
	DesiredDiff string              `json:"desiredDiff,omitempty"`
	CheckedAt   time.Time           `json:"checkedAt"`
	CreatedAt   time.Time           `json:"createdAt"`
	MergedSHA   string              `json:"mergedSHA,omitempty"`
	Deployment  string              `json:"deployment,omitempty"`
}
type Marker struct {
	ComponentChanges map[string][]ValueChange `json:"componentChanges,omitempty"`
	ValuesMode       bool                     `json:"valuesMode,omitempty"`
	GitChanges       []ValueChange            `json:"gitChanges,omitempty"`
	ID               string                   `json:"id"`
	Scope            Scope                    `json:"scope"`
	Patch            Patch                    `json:"patch"`
	Before           Patch                    `json:"before"`
}

func (r *Request) Marker() Marker {
	return Marker{ComponentChanges: r.ComponentChanges, ID: r.ID, Scope: r.Scope, Patch: r.Patch, Before: r.Before, ValuesMode: r.ValuesMode, GitChanges: r.GitChanges}
}

func Credential(value, filename string) ([]byte, error) {
	if value != "" {
		return []byte(value), nil
	}
	return os.ReadFile(filename)
}
