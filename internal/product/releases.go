package product

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ServiceRelease pins the portable inputs to one workload. Secret values,
// destination overrides and live deployment status never enter release IDs.
type ServiceRelease struct {
	ID                  string `json:"id"`
	ProjectID           string `json:"projectID"`
	ServiceID           string `json:"serviceID"`
	Image               string `json:"image"`
	Chart               string `json:"chart"`
	ConfigurationDigest string `json:"configurationDigest"`
}

// ProjectRelease is a complete composition. Members refer to immutable
// ServiceRelease IDs. A destination can have no release before its first deploy.
type ProjectRelease struct {
	ID        string            `json:"id"`
	ProjectID string            `json:"projectID"`
	Members   map[string]string `json:"members"`
}

var releaseDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var pinnedArtifact = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]*@sha256:[a-f0-9]{64}$`)

func releaseHash(kind string, v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	} // only fixed string and string-map fields
	return fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("suparship/v2/"+kind+"\x00"), data...)))
}

func NewServiceRelease(project, service, image, chart, config string) (ServiceRelease, error) {
	r := ServiceRelease{ProjectID: project, ServiceID: service, Image: image, Chart: chart, ConfigurationDigest: config}
	if strings.TrimSpace(project) == "" || strings.TrimSpace(service) == "" || !pinnedArtifact.MatchString(image) || !pinnedArtifact.MatchString(chart) || !releaseDigest.MatchString(config) {
		return ServiceRelease{}, errors.New("service release requires an identity, pinned image, pinned chart and configuration digest")
	}
	r.ID = releaseHash("service", r)
	return r, nil
}

func (r ServiceRelease) Validate() error {
	want, err := NewServiceRelease(r.ProjectID, r.ServiceID, r.Image, r.Chart, r.ConfigurationDigest)
	if err != nil {
		return err
	}
	if r != want {
		return errors.New("service release content changed")
	}
	return nil
}

func NewProjectRelease(project string, services []ServiceRelease) (ProjectRelease, error) {
	r := ProjectRelease{ProjectID: project, Members: map[string]string{}}
	for _, s := range services {
		if err := s.Validate(); err != nil {
			return ProjectRelease{}, err
		}
		if s.ProjectID != project || r.Members[s.ServiceID] != "" {
			return ProjectRelease{}, errors.New("foreign or duplicate service release")
		}
		r.Members[s.ServiceID] = s.ID
	}
	if len(r.Members) == 0 {
		return ProjectRelease{}, errors.New("a release requires at least one service")
	}
	r.ID = releaseHash("project", r)
	return r, nil
}

func (r ProjectRelease) Validate() error {
	id := r.ID
	r.ID = ""
	if strings.TrimSpace(r.ProjectID) == "" || len(r.Members) == 0 || id != releaseHash("project", r) {
		return errors.New("invalid project release identity")
	}
	for service, member := range r.Members {
		if strings.TrimSpace(service) == "" || !releaseDigest.MatchString(member) {
			return errors.New("invalid service reference")
		}
	}
	return nil
}

type ReleasePlan struct {
	BaseID      string         `json:"baseID,omitempty"`
	CandidateID string         `json:"candidateID"`
	Result      ProjectRelease `json:"result"`
	Changed     []string       `json:"changed"`
}

// PlanRelease is a pure desired-state calculation. Neither a plan nor an
// artifact ID grants deployment permission. Full releases must include all
// deployed members. Removal requires the separate retention-aware lifecycle.
func PlanRelease(base *ProjectRelease, candidate ProjectRelease, selected []string) (ReleasePlan, error) {
	if err := candidate.Validate(); err != nil {
		return ReleasePlan{}, err
	}
	plan := ReleasePlan{Result: ProjectRelease{ProjectID: candidate.ProjectID, Members: map[string]string{}}, CandidateID: candidate.ID, Changed: []string{}}
	if base != nil {
		if err := base.Validate(); err != nil {
			return ReleasePlan{}, err
		}
		if base.ProjectID != candidate.ProjectID {
			return ReleasePlan{}, errors.New("release belongs to another project")
		}
		plan.BaseID = base.ID
		for svc, id := range base.Members {
			if len(selected) == 0 && candidate.Members[svc] == "" {
				return ReleasePlan{}, fmt.Errorf("full release omits deployed service %q", svc)
			}
			plan.Result.Members[svc] = id
		}
	}
	take := map[string]bool{}
	for _, svc := range selected {
		if take[svc] || candidate.Members[svc] == "" {
			return ReleasePlan{}, fmt.Errorf("unknown or duplicate service %q", svc)
		}
		take[svc] = true
	}
	for svc, id := range candidate.Members {
		if len(selected) > 0 && !take[svc] {
			continue
		}
		if plan.Result.Members[svc] != id {
			plan.Changed = append(plan.Changed, svc)
		}
		plan.Result.Members[svc] = id
	}
	slices.Sort(plan.Changed)
	plan.Result.ID = releaseHash("project", plan.Result)
	return plan, nil
}
