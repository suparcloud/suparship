package changerequest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Argo struct {
	Config Config
	Run    func(context.Context, []string) ([]byte, int, error)
}
type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, fmt.Errorf("Argo output exceeds limit")
	}
	return b.Buffer.Write(p)
}
func (a *Argo) run(ctx context.Context, args ...string) ([]byte, int, error) {
	if a.Run != nil {
		return a.Run(ctx, args)
	}
	token, e := os.ReadFile(a.Config.ArgoTokenFile)
	if e != nil {
		return nil, -1, fmt.Errorf("read Argo credential")
	}
	// Use env for the credential, never a command-line argument or shell command.
	cmd := exec.CommandContext(ctx, "argocd", append(args, "--server", a.Config.ArgoServer, "--grpc-web", "--prompts-enabled=false")...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "ARGOCD_AUTH_TOKEN=" + strings.TrimSpace(string(token)), "KUBECONFIG=/dev/null", "KUBECTL_EXTERNAL_DIFF=diff"}
	var out limitedBuffer
	out.limit = 4 << 20
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	e = cmd.Run()
	if e != nil {
		if x, ok := e.(*exec.ExitError); ok {
			return out.Bytes(), x.ExitCode(), nil
		}
		return nil, -1, fmt.Errorf("Argo command failed")
	}
	return out.Bytes(), 0, nil
}
func revisionArgs(s Scope, sha string) []string {
	if s.SourcePosition > 0 {
		return []string{"--revisions", sha, "--source-positions", strconv.Itoa(s.SourcePosition)}
	}
	return []string{"--revision", sha}
}
func (a *Argo) application(ctx context.Context, s Scope) (map[string]any, error) {
	b, code, e := a.run(ctx, "app", "get", s.ArgoApplication, "-o", "json")
	if e != nil || code != 0 {
		return nil, fmt.Errorf("cannot read Argo Application")
	}
	var app map[string]any
	if e = json.Unmarshal(b, &app); e != nil {
		return nil, e
	}
	return app, nil
}
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func (a *Argo) Validate(ctx context.Context, s Scope) error {
	app, e := a.application(ctx, s)
	if e != nil {
		return e
	}
	spec := obj(app["spec"])
	if spec["project"] != s.Project {
		return fmt.Errorf("Argo Application project does not match scope")
	}
	source := obj(spec["source"])
	if s.SourcePosition > 0 {
		sources, _ := spec["sources"].([]any)
		if s.SourcePosition > len(sources) {
			return fmt.Errorf("invalid Argo source position")
		}
		source = obj(sources[s.SourcePosition-1])
		for i, v := range sources {
			if i == s.SourcePosition-1 {
				continue
			}
			src := obj(v)
			rev, _ := src["targetRevision"].(string)
			if src["chart"] == nil && !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(rev) {
				return fmt.Errorf("other Git sources must use immutable commit revisions")
			}
		}
	} else {
		if len(obj(spec["source"])) == 0 {
			return fmt.Errorf("multi-source Application requires sourcePosition")
		}
	}
	repo, _ := source["repoURL"].(string)
	repo = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(repo, "https://github.com/"), "git@github.com:"), ".git")
	if repo != a.Config.Repository || source["targetRevision"] != a.Config.Branch {
		return fmt.Errorf("Argo GitOps source does not match configured repository/branch")
	}
	// Single-source Helm resolves values relative to its path. Multi-source values
	// use $<ref>/<path>; require an actual reference from a Helm source.
	matches := false
	if s.SourcePosition == 0 {
		helm := obj(source["helm"])
		files, _ := helm["valueFiles"].([]any)
		prefix, _ := source["path"].(string)
		for _, f := range files {
			if str, ok := f.(string); ok && path.Join(prefix, str) == s.ValuesPath {
				matches = true
			}
		}
	} else {
		ref, _ := source["ref"].(string)
		sources, _ := spec["sources"].([]any)
		for _, v := range sources {
			files, _ := obj(obj(v)["helm"])["valueFiles"].([]any)
			for _, f := range files {
				if ref != "" && f == "$"+ref+"/"+s.ValuesPath {
					matches = true
				}
			}
		}
	}
	if !matches {
		return fmt.Errorf("values file is not referenced by the Argo Application")
	}
	return nil
}
func (a *Argo) manifests(ctx context.Context, s Scope, sha string) ([]map[string]any, error) {
	args := append([]string{"app", "manifests", s.ArgoApplication}, revisionArgs(s, sha)...)
	b, code, e := a.run(ctx, args...)
	if e != nil || code != 0 {
		return nil, fmt.Errorf("Argo manifest generation failed")
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	out := []map[string]any{}
	for {
		var m map[string]any
		e = dec.Decode(&m)
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, fmt.Errorf("invalid Argo manifests")
		}
		if m != nil {
			out = append(out, m)
		}
	}
	return out, nil
}
func manifestID(m map[string]any) string {
	meta := obj(m["metadata"])
	return fmt.Sprintf("%v/%v/%v/%v", m["apiVersion"], m["kind"], meta["namespace"], meta["name"])
}

// tuning removes only supported workload tuning fields. Everything else must
// remain identical across desired revisions, including Secrets and ConfigMaps.
func tuning(m map[string]any) map[string]any {
	result := map[string]any{}
	spec := obj(m["spec"])
	kind, _ := m["kind"].(string)
	switch kind {
	case "Deployment", "StatefulSet", "ReplicaSet":
		result["replicas"] = spec["replicas"]
		delete(spec, "replicas")
	case "DaemonSet", "Job":
	default:
		return result
	}
	pod := obj(obj(spec["template"])["spec"])
	containers, _ := pod["containers"].([]any)
	for _, c := range containers {
		container := obj(c)
		name, _ := container["name"].(string)
		resources := obj(container["resources"])
		selected := map[string]any{}
		for _, kind := range []string{"requests", "limits"} {
			quantities := obj(resources[kind])
			values := map[string]any{}
			for _, key := range []string{"cpu", "memory"} {
				if v, ok := quantities[key]; ok {
					values[key] = v
					delete(quantities, key)
				}
			}
			if len(values) > 0 {
				selected[kind] = values
			}
			if len(quantities) == 0 {
				delete(resources, kind)
			}
		}
		if len(selected) > 0 {
			result[name] = selected
		}
		if len(resources) == 0 {
			delete(container, "resources")
		}
	}
	return result
}
func desiredDiff(base, proposed []map[string]any) (string, error) {
	old := map[string]map[string]any{}
	for _, m := range base {
		id := manifestID(m)
		if old[id] != nil {
			return "", fmt.Errorf("duplicate rendered resource")
		}
		old[id] = m
	}
	if len(old) != len(proposed) {
		return "", fmt.Errorf("review changes resource membership; unsupported")
	}
	var out strings.Builder
	seen := map[string]bool{}
	for _, m := range proposed {
		id := manifestID(m)
		before, ok := old[id]
		if !ok || seen[id] {
			return "", fmt.Errorf("review changes resource identity")
		}
		seen[id] = true
		b, p := Clone(before), Clone(m)
		bt, pt := tuning(b), tuning(p)
		if Digest(b) != Digest(p) {
			return "", fmt.Errorf("rendered change exceeds replicas/resources scope")
		}
		if Digest(bt) != Digest(pt) {
			bb, _ := json.MarshalIndent(bt, "", "  ")
			pp, _ := json.MarshalIndent(pt, "", "  ")
			fmt.Fprintf(&out, "%s\nBefore:\n%s\nProposed:\n%s\n\n", id, bb, pp)
		}
	}
	if out.Len() == 0 {
		return "", fmt.Errorf("proposal has no rendered deployment effect; verify chart tuning keys")
	}
	return out.String(), nil
}

var safeDiffLine = regexp.MustCompile(`^[ +\-]*(replicas|replicaCount|cpu|memory):[ 0-9A-Za-z.]+$`)

// Never persist raw CLI output: drift can include plaintext env/config values.
// Keep tuning values and structural diff markers; suppress other lines entirely.
func redactDiff(b []byte) string {
	var out strings.Builder
	hidden := false
	for _, line := range strings.Split(string(b), "\n") {
		if safeDiffLine.MatchString(line) || strings.HasPrefix(line, "@@") {
			out.WriteString(line + "\n")
			hidden = false
		} else if line != "" && !hidden {
			out.WriteString("[resource context or non-tuning values redacted]\n")
			hidden = true
		}
	}
	return out.String()
}
func (a *Argo) Diff(ctx context.Context, r *Request) (string, string, error) {
	if e := a.Validate(ctx, r.Scope); e != nil {
		return "", "", e
	}
	base, e := a.manifests(ctx, r.Scope, r.Base)
	if e != nil {
		return "", "", e
	}
	proposed, e := a.manifests(ctx, r.Scope, r.Head)
	if e != nil {
		return "", "", e
	}
	desired, e := desiredDiff(base, proposed)
	if e != nil {
		return "", "", e
	}
	args := append([]string{"app", "diff", r.Scope.ArgoApplication, "--exit-code", "--diff-exit-code", "1"}, revisionArgs(r.Scope, r.Head)...)
	b, code, e := a.run(ctx, args...)
	if e != nil || code > 1 {
		return "", "", fmt.Errorf("Argo live diff failed")
	}
	live := redactDiff(b)
	if code == 0 {
		live = "No live differences."
	}
	if len(live) > 200000 || len(desired) > 200000 {
		return "", "", fmt.Errorf("diff exceeds review limit")
	}
	return desired, live, nil
}
func (a *Argo) Deployment(ctx context.Context, r *Request) string {
	app, e := a.application(ctx, r.Scope)
	if e != nil {
		return "unknown"
	}
	status := obj(app["status"])
	sync := obj(status["sync"])
	rev, _ := sync["revision"].(string)
	if r.Scope.SourcePosition > 0 {
		revs, _ := sync["revisions"].([]any)
		if len(revs) >= r.Scope.SourcePosition {
			rev, _ = revs[r.Scope.SourcePosition-1].(string)
		}
	}
	if rev != r.MergedSHA {
		return "pending"
	}
	if obj(status["health"])["status"] == "Degraded" {
		return "failed"
	}
	if sync["status"] == "Synced" && obj(status["health"])["status"] == "Healthy" {
		return "healthy"
	}
	return "syncing"
}
