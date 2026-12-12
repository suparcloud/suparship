package changerequest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type githubHTTPError struct {
	Method string
	Status int
}

func (e *githubHTTPError) Error() string {
	return fmt.Sprintf("GitHub %s returned %d", e.Method, e.Status)
}

type GitHub struct {
	Config            Config
	Client            *http.Client
	API               string
	mu                sync.Mutex
	token             string
	expires           time.Time
	publisherVerified bool
}

func (g *GitHub) api() string {
	if g.API != "" {
		return g.API
	}
	return "https://api.github.com"
}
func (g *GitHub) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func (g *GitHub) call(ctx context.Context, method, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, e := json.Marshal(in)
		if e != nil {
			return e
		}
		body = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, g.api()+path, body)
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Content-Type", "application/json")
	res, e := g.client().Do(req)
	if e != nil {
		return fmt.Errorf("GitHub request failed")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if g.Config.UseExistingConnections {
			if res.StatusCode == 401 {
				return fmt.Errorf("existing GitOps GitHub credential is expired or invalid; update it in GitOps settings")
			}
			if res.StatusCode == 403 {
				permission := "repository access"
				if strings.Contains(path, "/statuses/") {
					permission = "Commit statuses write"
				} else if strings.Contains(path, "/issues/") {
					permission = "Pull requests write for diff comments"
				} else if strings.Contains(path, "/check-runs") {
					permission = "Checks write (GitHub App token)"
				} else if strings.Contains(path, "/protection") {
					permission = "Administration read"
				} else if strings.Contains(path, "/pulls") {
					permission = "Pull requests read"
					if method != "GET" {
						permission = "Pull requests write"
					}
				} else if strings.Contains(path, "/git/") {
					permission = "Contents read"
					if method != "GET" {
						permission = "Contents write"
					}
				} else if strings.Contains(path, "/collaborators/") {
					permission = "repository collaborator permission read"
				}
				return fmt.Errorf("existing GitOps connection is denied %s; update only this permission in GitOps settings", permission)
			}
		}
		return &githubHTTPError{Method: method, Status: res.StatusCode}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}
func (g *GitHub) Token(ctx context.Context) (string, error) {
	if g.Config.UseExistingConnections {
		if g.Config.GitHubToken == "" {
			return "", fmt.Errorf("GitOps connection has no GitHub API token; update its credential in GitOps settings")
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.Config.StatusPublisher > 0 && !g.publisherVerified {
			var actor struct {
				ID int64 `json:"id"`
			}
			if e := g.call(ctx, "GET", "/user", g.Config.GitHubToken, nil, &actor); e != nil {
				return "", e
			}
			if actor.ID != g.Config.StatusPublisher {
				return "", fmt.Errorf("GitOps PAT owner changed; verify review connections again in organization settings")
			}
			g.publisherVerified = true
		}
		return g.Config.GitHubToken, nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Now().Add(time.Minute).Before(g.expires) {
		return g.token, nil
	}
	b, e := Credential(g.Config.PrivateKey, g.Config.PrivateKeyFile)
	if e != nil {
		return "", fmt.Errorf("read GitHub signing key: %w", e)
	}
	key, e := jwt.ParseRSAPrivateKeyFromPEM(b)
	if e != nil {
		return "", fmt.Errorf("invalid GitHub signing key")
	}
	now := time.Now()
	j := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": g.Config.AppID})
	signed, e := j.SignedString(key)
	if e != nil {
		return "", e
	}
	var resp struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	e = g.call(ctx, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", g.Config.InstallationID), signed, map[string]any{}, &resp)
	if e != nil {
		return "", e
	}
	g.token, g.expires = resp.Token, resp.ExpiresAt
	return g.token, nil
}
func (g *GitHub) Do(ctx context.Context, method, path string, in, out any) error {
	t, e := g.Token(ctx)
	if e != nil {
		return e
	}
	return g.call(ctx, method, path, t, in, out)
}
func (g *GitHub) repo() string { return "/repos/" + g.Config.Repository }
func (g *GitHub) VerifyUser(ctx context.Context, token string) (Identity, error) {
	var u struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Type  string `json:"type"`
	}
	e := g.call(ctx, "GET", "/user", token, nil, &u)
	if e != nil {
		return Identity{}, e
	}
	if u.ID <= 0 || u.Type != "User" {
		return Identity{}, fmt.Errorf("a personal GitHub user is required")
	}
	return Identity{GitHubID: u.ID, Login: u.Login}, nil
}
func (g *GitHub) CanReview(ctx context.Context, id Identity) (bool, error) {
	// Resolve the current login by immutable ID, so account renames cannot transfer eligibility.
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if e := g.Do(ctx, "GET", fmt.Sprintf("/user/%d", id.GitHubID), nil, &user); e != nil {
		return false, e
	}
	if user.ID != id.GitHubID {
		return false, nil
	}
	var p struct {
		Permission string `json:"permission"`
	}
	e := g.Do(ctx, "GET", "/repos/"+g.Config.EligibilityRepository+"/collaborators/"+url.PathEscape(user.Login)+"/permission", nil, &p)
	return p.Permission == "admin" || p.Permission == "write" || p.Permission == "maintain", e
}
func (g *GitHub) Base(ctx context.Context) (string, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	e := g.Do(ctx, "GET", g.repo()+"/git/ref/heads/"+url.PathEscape(g.Config.Branch), nil, &ref)
	return ref.Object.SHA, e
}
func (g *GitHub) File(ctx context.Context, path, ref string) ([]byte, error) {
	var f struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		Type     string `json:"type"`
	}
	e := g.Do(ctx, "GET", g.repo()+"/contents/"+path+"?ref="+url.QueryEscape(ref), nil, &f)
	if e != nil {
		return nil, e
	}
	if f.Encoding != "base64" || f.Type != "file" {
		return nil, fmt.Errorf("unsupported Git file")
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
}

type Pull struct {
	Number   int    `json:"number"`
	URL      string `json:"html_url"`
	State    string `json:"state"`
	Merged   bool   `json:"merged"`
	MergeSHA string `json:"merge_commit_sha"`
	Head     struct {
		SHA  string `json:"sha"`
		Ref  string `json:"ref"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"base"`
}

func (g *GitHub) Pull(ctx context.Context, n int) (Pull, error) {
	var p Pull
	e := g.Do(ctx, "GET", fmt.Sprintf("%s/pulls/%d", g.repo(), n), nil, &p)
	return p, e
}
func (g *GitHub) Publish(ctx context.Context, r *Request, files map[string][]byte) error {
	entries := []map[string]any{}
	for path, contents := range files {
		entries = append(entries, map[string]any{"path": path, "mode": "100644", "type": "blob", "content": string(contents)})
	}
	baseTree, err := g.Tree(ctx, r.Base)
	if err != nil {
		return err
	}
	var tree struct {
		SHA string `json:"sha"`
	}
	if e := g.Do(ctx, "POST", g.repo()+"/git/trees", map[string]any{"base_tree": baseTree, "tree": entries}, &tree); e != nil {
		return e
	}
	var commit struct {
		SHA string `json:"sha"`
	}
	if e := g.Do(ctx, "POST", g.repo()+"/git/commits", map[string]any{"message": "Review: " + r.Title, "tree": tree.SHA, "parents": []string{r.Base}}, &commit); e != nil {
		return e
	}
	// A deterministic branch recovers a crash between ref creation and PR persistence.
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if e := g.Do(ctx, "GET", g.repo()+"/git/ref/heads/"+r.Branch, nil, &ref); e != nil {
		if e = g.Do(ctx, "POST", g.repo()+"/git/refs", map[string]any{"ref": "refs/heads/" + r.Branch, "sha": commit.SHA}, nil); e != nil {
			return e
		}
	} else {
		if e = g.Do(ctx, "PATCH", g.repo()+"/git/refs/heads/"+r.Branch, map[string]any{"sha": commit.SHA, "force": true}, nil); e != nil {
			return e
		}
	}
	r.Head, r.Tree = commit.SHA, tree.SHA
	if r.PreviewOnly {
		return nil
	}
	if r.PR == 0 {
		var prs []Pull
		owner := strings.Split(g.Config.Repository, "/")[0]
		if e := g.Do(ctx, "GET", g.repo()+"/pulls?state=all&head="+url.QueryEscape(owner+":"+r.Branch), nil, &prs); e != nil {
			return e
		}
		if len(prs) > 0 {
			r.PR, r.URL = prs[0].Number, prs[0].URL
		} else {
			var pr Pull
			body := fmt.Sprintf("Review configuration for **%s/%s · %s**.\n\nRequested by %s.\n\n[Review in Suparship](%s/projects/%s/apps/%s?tab=reviews&environment=%s)\n\nRequest: `%s`. Review the deployment diff before applying. Merge follows the existing ArgoCD sync policy.", r.Scope.Project, r.Scope.App, r.Scope.Environment, r.Author.User, strings.TrimSuffix(g.Config.PublicURL, "/"), r.Scope.Project, r.Scope.App, r.Scope.Environment, r.ID)
			if g.Config.PublicURL == "" {
				body = fmt.Sprintf("Review configuration for **%s/%s · %s**.\n\nRequested by %s.\n\nRequest: `%s`. Review the deployment diff before applying. Merge follows the existing ArgoCD sync policy.", r.Scope.Project, r.Scope.App, r.Scope.Environment, r.Author.User, r.ID)
			}
			if e := g.Do(ctx, "POST", g.repo()+"/pulls", map[string]any{"title": r.Title, "body": body, "head": r.Branch, "base": g.Config.Branch, "draft": false}, &pr); e != nil {
				return e
			}
			r.PR, r.URL = pr.Number, pr.URL
		}
	}
	return g.Do(ctx, "PATCH", fmt.Sprintf("%s/pulls/%d", g.repo(), r.PR), map[string]string{"title": r.Title}, nil)
}
func (g *GitHub) Tree(ctx context.Context, sha string) (string, error) {
	var c struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	e := g.Do(ctx, "GET", g.repo()+"/git/commits/"+sha, nil, &c)
	return c.Tree.SHA, e
}
func (g *GitHub) Check(ctx context.Context, r *Request, name, conclusion, summary string) error {
	if g.Config.UseExistingConnections {
		return g.status(ctx, r, name, conclusion, summary)
	}
	body := map[string]any{"name": "suparship/" + name, "status": "completed", "conclusion": conclusion, "output": map[string]string{"title": "Suparship " + name, "summary": summary}}
	if previous := r.CheckRuns[name]; previous.ID != 0 && previous.Head == r.Head {
		return g.Do(ctx, "PATCH", fmt.Sprintf("%s/check-runs/%d", g.repo(), previous.ID), body, nil)
	}
	body["head_sha"] = r.Head
	var result struct {
		ID int64 `json:"id"`
	}
	if err := g.Do(ctx, "POST", g.repo()+"/check-runs", body, &result); err != nil {
		return err
	}
	if r.CheckRuns == nil {
		r.CheckRuns = map[string]CheckRun{}
	}
	r.CheckRuns[name] = CheckRun{result.ID, r.Head}
	return nil
}

func (g *GitHub) Reviews(ctx context.Context, r *Request) ([]Review, error) {
	out := []Review{}
	for page := 1; page <= 20; page++ {
		var list []struct {
			User struct {
				ID    int64  `json:"id"`
				Login string `json:"login"`
			} `json:"user"`
			State  string    `json:"state"`
			Commit string    `json:"commit_id"`
			At     time.Time `json:"submitted_at"`
		}
		e := g.Do(ctx, "GET", fmt.Sprintf("%s/pulls/%d/reviews?per_page=100&page=%d", g.repo(), r.PR, page), nil, &list)
		if e != nil {
			return nil, e
		}
		for _, v := range list {
			if v.State == "COMMENTED" || v.State == "PENDING" {
				continue
			}
			out = append(out, Review{GitHubID: v.User.ID, Head: v.Commit, Verdict: strings.ToLower(v.State), Origin: "github", At: v.At})
		}
		if len(list) < 100 {
			return out, nil
		}
	}
	return nil, fmt.Errorf("too many PR reviews")
}
func (g *GitHub) Merge(ctx context.Context, r *Request) error {
	var result struct {
		Merged bool `json:"merged"`
	}
	e := g.Do(ctx, "PUT", fmt.Sprintf("%s/pulls/%d/merge", g.repo(), r.PR), map[string]any{"sha": r.Head, "merge_method": "merge"}, &result)
	if e != nil {
		return e
	}
	if !result.Merged {
		return fmt.Errorf("GitHub refused merge")
	}
	return nil
}
func (g *GitHub) Close(ctx context.Context, r *Request) error {
	return g.Do(ctx, "PATCH", fmt.Sprintf("%s/pulls/%d", g.repo(), r.PR), map[string]string{"state": "closed"}, nil)
}

// Protection verifies the merge gate is enforceable by GitHub, not merely a UI
// convention. Required check contexts must be restricted to this integration.
func (g *GitHub) Protection(ctx context.Context) error {
	p, err := g.branchRequirements(ctx)
	if err != nil {
		return err
	}
	if !p.Required.Strict {
		return fmt.Errorf("review branch protection must require up-to-date branches")
	}
	for _, name := range []string{"validation", "deployment-diff", "approval"} {
		found := false
		for _, c := range p.Required.Checks {
			if c.Context == "suparship/"+name && ((!g.Config.UseExistingConnections && c.AppID == g.Config.AppID) || (g.Config.UseExistingConnections && c.AppID <= 0)) {
				found = true
			}
		}
		if !found {
			if g.Config.UseExistingConnections {
				return fmt.Errorf("GitOps branch must require suparship/%s with any source for PAT statuses; configure branch protection without changing GitOps credentials", name)
			}
			return fmt.Errorf("branch must require suparship/%s from the configured GitHub App", name)
		}
	}
	return nil
}

// branchRequirements accepts classic protection or active repository/organization
// rulesets. Only a genuine classic-protection 404 permits the ruleset fallback;
// authentication and permission failures must remain visible.
type branchProtection struct {
	Required struct {
		Strict bool            `json:"strict"`
		Checks []requiredCheck `json:"checks"`
	} `json:"required_status_checks"`
}
type requiredCheck struct {
	Context string `json:"context"`
	AppID   int64  `json:"app_id"`
}

func (g *GitHub) branchRequirements(ctx context.Context) (branchProtection, error) {
	var p branchProtection
	err := g.Do(ctx, "GET", g.repo()+"/branches/"+url.PathEscape(g.Config.Branch)+"/protection", nil, &p)
	if err == nil {
		return p, nil
	}
	var status *githubHTTPError
	if !errors.As(err, &status) || status.Status != http.StatusNotFound {
		return p, fmt.Errorf("cannot verify branch protection (connection needs Administration read): %w", err)
	}
	var rules []struct {
		Type       string `json:"type"`
		Parameters struct {
			Strict bool `json:"strict_required_status_checks_policy"`
			Checks []struct {
				Context       string `json:"context"`
				IntegrationID int64  `json:"integration_id"`
			} `json:"required_status_checks"`
		} `json:"parameters"`
	}
	if err = g.Do(ctx, "GET", g.repo()+"/rules/branches/"+url.PathEscape(g.Config.Branch), nil, &rules); err != nil {
		return p, fmt.Errorf("cannot inspect active GitOps branch rules: %w", err)
	}
	for _, rule := range rules {
		if rule.Type != "required_status_checks" {
			continue
		}
		p.Required.Strict = p.Required.Strict || rule.Parameters.Strict
		for _, check := range rule.Parameters.Checks {
			p.Required.Checks = append(p.Required.Checks, requiredCheck{Context: check.Context, AppID: check.IntegrationID})
		}
	}
	return p, nil
}
