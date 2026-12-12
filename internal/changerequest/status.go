package changerequest

import (
	"context"
	"fmt"
	"html"
	"net/url"
)

type commitStatus struct {
	Context string `json:"context"`
	State   string `json:"state"`
	Creator struct {
		ID int64 `json:"id"`
	} `json:"creator"`
}

func (g *GitHub) status(ctx context.Context, r *Request, name, state, summary string) error {
	if name == "deployment-diff" {
		if e := g.diffComment(ctx, r, state, summary); e != nil {
			return e
		}
	}
	contextName := "suparship/" + name
	// GitHub returns statuses newest first. Check authoritative state instead of
	// only our cache so a missing/replaced status is restored on the next refresh.
	for page := 1; page <= 20; page++ {
		var statuses []commitStatus
		if e := g.Do(ctx, "GET", fmt.Sprintf("%s/commits/%s/statuses?per_page=100&page=%d", g.repo(), url.PathEscape(r.Head), page), nil, &statuses); e != nil {
			return e
		}
		found := false
		for _, status := range statuses {
			if status.Context == contextName {
				if status.State == state && status.Creator.ID == g.Config.StatusPublisher {
					return nil
				}
				found = true
				break
			}
		}
		if found || len(statuses) < 100 {
			break
		}
		if page == 20 {
			return fmt.Errorf("too many commit statuses to verify safely")
		}
	}
	description := "Suparship " + name + ": " + state + ". See the PR diff comment and Suparship request."
	body := map[string]string{"context": contextName, "state": state, "description": description}
	if g.Config.PublicURL != "" {
		body["target_url"] = g.Config.PublicURL + "/projects/" + r.Scope.Project + "/apps/" + r.Scope.App + "?tab=reviews&environment=" + r.Scope.Environment
	}
	return g.Do(ctx, "POST", g.repo()+"/statuses/"+url.PathEscape(r.Head), body, nil)
}
func (g *GitHub) diffComment(ctx context.Context, r *Request, state, summary string) error {
	body := fmt.Sprintf("### Suparship ArgoCD comparison\n\nRequest `%s` · commit `%s`\n\n", r.ID, r.Head)
	if state == "success" {
		body += "<details open><summary>Desired → proposed</summary><pre>" + html.EscapeString(r.DesiredDiff) + "</pre></details>\n\n<details><summary>Live → proposed</summary><pre>" + html.EscapeString(r.Diff) + "</pre></details>"
	} else {
		body += "Diff is not currently validated. " + html.EscapeString(summary)
	}
	if len(body) > 55000 && state == "success" {
		body = fmt.Sprintf("### Suparship ArgoCD comparison\n\nRequest `%s` · commit `%s`\n\n<details open><summary>Desired → proposed</summary><pre>%s</pre></details>\n\nOpen Suparship for the full live comparison.", r.ID, r.Head, html.EscapeString(r.DesiredDiff))
	}
	if len(body) > 55000 {
		body = fmt.Sprintf("### Suparship ArgoCD comparison\n\nRequest `%s` · commit `%s`\n\nDiff exceeds GitHub's comment limit. Open this request in Suparship to inspect the full diff.", r.ID, r.Head)
	}
	digest := Digest(body)
	if r.DiffCommentID > 0 && r.DiffCommentDigest == digest {
		return nil
	}
	endpoint := fmt.Sprintf("%s/issues/%d/comments", g.repo(), r.PR)
	method := "POST"
	if r.DiffCommentID > 0 {
		endpoint = fmt.Sprintf("%s/issues/comments/%d", g.repo(), r.DiffCommentID)
		method = "PATCH"
	}
	var result struct {
		ID int64 `json:"id"`
	}
	if e := g.Do(ctx, method, endpoint, map[string]string{"body": body}, &result); e != nil {
		return e
	}
	if result.ID <= 0 {
		return fmt.Errorf("GitHub did not return the diff comment ID")
	}
	r.DiffCommentID = result.ID
	r.DiffCommentDigest = digest
	return nil
}
