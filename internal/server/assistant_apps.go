package server

import (
	"encoding/json"
	"github.com/suparcloud/suparship/internal/assistant"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var projectWord = regexp.MustCompile(`[a-zA-Z0-9_][a-zA-Z0-9_.-]*`)

type assistantAppDraft struct {
	Project     string `json:"project"`
	App         string `json:"app"`
	Environment string `json:"environment"`
	Component   string `json:"component"`
	Template    string `json:"template"`
	Version     string `json:"version"`
}

type assistantApp struct {
	Name         string   `json:"name"`
	Components   []string `json:"components"`
	Environments []string `json:"environments"`
}
type assistantCatalog struct {
	Templates map[string]string
	Projects  map[string][]assistantApp
}

// Limit discovery to a selected or explicitly mentioned project. All reads
// run through the same access checks as the dashboard.
func (h *assistantHandler) appCatalog(r *http.Request, c assistantContext, messages []assistant.Message, resource map[string]any) assistantCatalog {
	cat := assistantCatalog{map[string]string{}, map[string][]assistantApp{}}
	if c.Template != "" || (c.Project == "" && resource["projects"] == nil) {
		return cat
	}
	var templates TemplatesResponse
	if h.read(r, "/api/v1/templates", &templates) != nil {
		return cat
	}
	for _, t := range templates.Templates {
		if !t.Disabled && assistantID.MatchString(t.Name) && len(cat.Templates) < 100 {
			cat.Templates[t.Name] = t.Version
		}
	}
	resource["availableTemplates"] = cat.Templates
	project := c.Project
	if project == "" {
		projects, _ := resource["projects"].(map[string]any)
		list, _ := projects["projects"].([]any)
		for i := len(messages) - 1; i >= 0 && project == ""; i-- {
			if messages[i].Role != "user" {
				continue
			}
			words := map[string]bool{}
			for _, word := range projectWord.FindAllString(messages[i].Content, -1) {
				words[strings.TrimRight(strings.ToLower(word), ".")] = true
			}
			for _, item := range list {
				obj, _ := item.(map[string]any)
				name, _ := obj["name"].(string)
				if assistantID.MatchString(name) && words[strings.ToLower(name)] {
					if project != "" {
						return cat
					}
					project = name
				}
			}
		}
	}
	if project == "" {
		return cat
	}
	var apps AppListResponse
	if h.read(r, "/api/v1/projects/"+url.PathEscape(project)+"/apps", &apps) != nil {
		return cat
	}
	cat.Projects[project] = []assistantApp{}
	for _, a := range apps.Apps {
		if c.App != "" && c.App != a.Name {
			continue
		}
		entry := assistantApp{Name: a.Name}
		for _, comp := range a.Components {
			entry.Components = append(entry.Components, comp.Name)
		}
		for _, env := range a.Environments {
			if env.EnvType != "preview" {
				entry.Environments = append(entry.Environments, env.EnvName)
			}
		}
		if len(cat.Projects[project]) >= 50 {
			break
		}
		cat.Projects[project] = append(cat.Projects[project], entry)
	}
	resource["projectApps"] = cat.Projects
	return cat
}

func (cat assistantCatalog) validate(raw string, c assistantContext) (assistantAppDraft, bool) {
	var d assistantAppDraft
	if json.Unmarshal([]byte(raw), &d) != nil {
		return d, false
	}
	apps, ok := cat.Projects[d.Project]
	d.Version = cat.Templates[d.Template]
	if !ok || d.Version == "" || (c.Project != "" && d.Project != c.Project) || (c.App != "" && d.App != c.App) || (c.Environment != "" && d.Environment != c.Environment) {
		return d, false
	}
	if d.App == "" {
		return d, d.Component == "" && d.Environment == ""
	}
	if !assistantID.MatchString(d.Component) || !assistantID.MatchString(d.App) || !assistantID.MatchString(d.Environment) {
		return d, false
	}
	for _, a := range apps {
		if a.Name != d.App {
			continue
		}
		for _, name := range a.Components {
			if name == d.Component {
				return d, false
			}
		}
		for _, env := range a.Environments {
			if env == d.Environment {
				return d, true
			}
		}
	}
	return d, false
}
