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
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/api/resource"
)

type Argo struct {
	Config        Config
	DefaultBranch func(context.Context) (string, error)
	Run           func(context.Context, []string) ([]byte, int, error)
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
	var cmd *exec.Cmd
	if a.Config.UseExistingConnections && a.Config.ArgoServer == "" {
		dir, err := os.MkdirTemp("", "suparship-review-argo-")
		if err != nil {
			return nil, -1, fmt.Errorf("cannot prepare ArgoCD connection")
		}
		defer os.RemoveAll(dir)
		filename, err := coreKubeconfig(a.Config.Kubernetes, dir)
		if err != nil {
			return nil, -1, fmt.Errorf("cannot reuse Kubernetes connection for ArgoCD")
		}
		cmd = exec.CommandContext(ctx, "argocd", append(args, "--core", "--config", path.Join(dir, "argocd-config"), "--prompts-enabled=false")...)
		for _, env := range os.Environ() {
			if !strings.HasPrefix(env, "ARGOCD_") && !strings.HasPrefix(env, "KUBECONFIG=") && !strings.HasPrefix(env, "KUBECTL_EXTERNAL_DIFF=") {
				cmd.Env = append(cmd.Env, env)
			}
		}
		cmd.Env = append(cmd.Env, "KUBECONFIG="+filename, "KUBECTL_EXTERNAL_DIFF="+argoExternalDiff)
	} else {
		token, err := Credential(a.Config.ArgoToken, a.Config.ArgoTokenFile)
		if err != nil || strings.TrimSpace(string(token)) == "" {
			return nil, -1, fmt.Errorf("read Argo credential")
		}
		cmd = exec.CommandContext(ctx, "argocd", append(args, "--server", a.Config.ArgoServer, "--grpc-web", "--prompts-enabled=false")...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "ARGOCD_AUTH_TOKEN=" + strings.TrimSpace(string(token)), "KUBECONFIG=/dev/null", "KUBECTL_EXTERNAL_DIFF=" + argoExternalDiff}
	}

	var out limitedBuffer
	out.limit = 4 << 20
	cmd.Stdout = &out
	var diagnostic limitedBuffer
	diagnostic.limit = 8192
	cmd.Stderr = &diagnostic
	e := cmd.Run()
	if e != nil {
		if strings.Contains(diagnostic.String(), "pods/portforward") && strings.Contains(diagnostic.String(), "forbidden") {
			return nil, -1, fmt.Errorf("ArgoCD core cannot connect to the repo server. Configure Suparship with the existing ArgoCD API server and token")
		}
		if x, ok := e.(*exec.ExitError); ok {
			return out.Bytes(), x.ExitCode(), nil
		}
		return nil, -1, fmt.Errorf("Argo command failed")
	}
	return out.Bytes(), 0, nil
}

const argoExternalDiff = "diff -u"

func revisionArgs(positions []int, sha string) []string {
	if len(positions) == 0 {
		return []string{"--revision", sha}
	}
	args := make([]string, 0, 4*len(positions))
	for _, position := range positions {
		args = append(args, "--revisions", sha, "--source-positions", strconv.Itoa(position))
	}
	return args
}

var commitRevision = regexp.MustCompile(`^[a-f0-9]{40}$`)

func githubRepository(repo string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(repo, "https://github.com/"), "git@github.com:"), ".git")
}
func (a *Argo) application(ctx context.Context, s Scope) (map[string]any, error) {
	b, code, e := a.run(ctx, "app", "get", s.ArgoApplication, "-o", "json")
	if e != nil {
		return nil, e
	}
	if code != 0 {
		return nil, fmt.Errorf("cannot read Argo Application %s. Check the ArgoCD connection and application access", s.ArgoApplication)
	}
	var app map[string]any
	if e = json.Unmarshal(b, &app); e != nil {
		return nil, e
	}
	return app, nil
}
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func (a *Argo) Validate(ctx context.Context, s Scope) error {
	_, err := a.revisionPositions(ctx, s)
	return err
}

// Resolve once per comparison so base, proposed and live diffs override the
// same sources. Bundled charts and their values ref share a deployment branch.
// Independent sources retain their pinned revisions.
func (a *Argo) revisionPositions(ctx context.Context, s Scope) ([]int, error) {
	app, e := a.application(ctx, s)
	if e != nil {
		return nil, e
	}
	return a.positionsForApplication(ctx, s, app)
}
func (a *Argo) positionsForApplication(ctx context.Context, s Scope, app map[string]any) ([]int, error) {
	var e error
	spec := obj(app["spec"])
	project := s.Project
	if s.PreviewProject != "" {
		project = s.PreviewProject
	}
	if spec["project"] != project {
		return nil, fmt.Errorf("Argo Application project does not match scope")
	}
	defaultBranch := ""
	sourcesToCheck, _ := spec["sources"].([]any)
	sourcesToCheck = append(append([]any{}, sourcesToCheck...), spec["source"])
	for _, entry := range sourcesToCheck {
		src := obj(entry)
		repo, _ := src["repoURL"].(string)
		if githubRepository(repo) == a.Config.Repository && src["targetRevision"] == "HEAD" {
			if a.DefaultBranch == nil {
				return nil, fmt.Errorf("cannot verify GitOps default branch for HEAD revision")
			}
			defaultBranch, e = a.DefaultBranch(ctx)
			if e != nil || defaultBranch == "" {
				return nil, fmt.Errorf("cannot verify GitOps default branch for HEAD revision")
			}
			break
		}
	}
	matchesBranch := func(revision any) bool {
		return revision == a.Config.Branch || (revision == "HEAD" && defaultBranch == a.Config.Branch)
	}
	var positions []int
	source := obj(spec["source"])
	if s.SourcePosition > 0 {
		sources, _ := spec["sources"].([]any)
		if s.SourcePosition > len(sources) {
			return nil, fmt.Errorf("invalid Argo source position")
		}
		source = obj(sources[s.SourcePosition-1])
		for i, v := range sources {
			src := obj(v)
			repo, _ := src["repoURL"].(string)
			rev, _ := src["targetRevision"].(string)
			chart, _ := src["chart"].(string)
			if chart != "" {
				continue
			}
			if githubRepository(repo) == a.Config.Repository && matchesBranch(rev) {
				positions = append(positions, i+1)
			} else if !commitRevision.MatchString(rev) {
				return nil, fmt.Errorf("independent Git sources must use immutable commit revisions")
			}
		}
	} else {
		if len(obj(spec["source"])) == 0 {
			return nil, fmt.Errorf("multi-source Application requires sourcePosition")
		}
	}
	repo, _ := source["repoURL"].(string)
	repo = githubRepository(repo)
	if repo != a.Config.Repository || !matchesBranch(source["targetRevision"]) {
		return nil, fmt.Errorf("Argo GitOps source does not match configured repository/branch")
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
		return nil, fmt.Errorf("values file is not referenced by the Argo Application")
	}
	return positions, nil
}
func (a *Argo) manifests(ctx context.Context, s Scope, positions []int, sha string) ([]map[string]any, error) {
	args := append([]string{"app", "manifests", s.ArgoApplication}, revisionArgs(positions, sha)...)
	return a.readManifests(ctx, args)
}
func (a *Argo) readManifests(ctx context.Context, args []string) ([]map[string]any, error) {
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

func manifestGroupKind(m map[string]any) string {
	version, _ := m["apiVersion"].(string)
	group, _, ok := strings.Cut(version, "/")
	if !ok {
		group = ""
	}
	kind, _ := m["kind"].(string)
	return group + "/" + kind
}

// Argo filters out server defaults and ignored fields. Use its resource
// headers to scope the structured comparison, never its raw diff content.
// Fall back to all manifests if any header cannot be resolved.
func liveDiff(raw []byte, current, proposed []map[string]any) (string, error) {
	changed := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "=====") {
			continue
		}
		if !diffResourceHeader.MatchString(line) {
			return desiredDiff(current, proposed)
		}
		fields := strings.Fields(line)
		changed[fields[1]+" "+fields[2]] = true
	}
	if len(changed) == 0 {
		return desiredDiff(current, proposed)
	}
	filter := func(items []map[string]any) []map[string]any {
		var result []map[string]any
		for _, m := range items {
			meta := obj(m["metadata"])
			ns, _ := meta["namespace"].(string)
			name, _ := meta["name"].(string)
			key := manifestGroupKind(m) + " " + ns + "/" + name
			if _, ok := changed[key]; ok {
				changed[key] = true
				result = append(result, m)
			}
		}
		return result
	}
	before, after := filter(current), filter(proposed)
	for _, found := range changed {
		if !found {
			return desiredDiff(current, proposed)
		}
	}
	return desiredDiff(before, after)
}

// Argo can omit metadata.namespace on Helm output even though the live
// object has one. Only infer the destination for known namespaced kinds.
// Never collapse explicit namespaces or guess the scope of unknown CRDs.
func normalizeNamespaces(app map[string]any, manifests ...[]map[string]any) {
	dest, _ := obj(obj(app["spec"])["destination"])["namespace"].(string)
	namespaced := map[string]bool{"apps/Deployment": true, "apps/StatefulSet": true, "apps/DaemonSet": true, "/Service": true, "/ConfigMap": true, "/Secret": true, "batch/Job": true, "batch/CronJob": true}
	resources, _ := obj(app["status"])["resources"].([]any)
	for _, r := range resources {
		item := obj(r)
		group, _ := item["group"].(string)
		kind, _ := item["kind"].(string)
		if ns, _ := item["namespace"].(string); ns != "" {
			namespaced[group+"/"+kind] = true
		}
	}
	for _, items := range manifests {
		for _, m := range items {
			meta := obj(m["metadata"])
			if meta == nil {
				continue
			}
			if ns, _ := meta["namespace"].(string); ns != "" {
				continue
			}
			gk := manifestGroupKind(m)
			name, _ := meta["name"].(string)
			tracking, _ := obj(meta["annotations"])["argocd.argoproj.io/tracking-id"].(string)
			parts := strings.Split(tracking, ":")
			if len(parts) == 3 && parts[1] == gk {
				if ns, n, ok := strings.Cut(parts[2], "/"); ok && ns != "" && n == name && (dest == "" || dest == ns) {
					meta["namespace"] = ns
					continue
				}
			}
			if dest != "" && namespaced[gk] {
				meta["namespace"] = dest
			}
		}
	}
}

func manifestID(m map[string]any) string {
	meta := obj(m["metadata"])
	ns, _ := meta["namespace"].(string)
	return fmt.Sprintf("%v/%v/%s/%v", m["apiVersion"], m["kind"], ns, meta["name"])
}

// Redact structured manifests before formatting them. Raw CLI diff text is
// never used for full-values proposals: its context can contain credentials.
func redactManifest(manifest map[string]any) map[string]any {
	m := Clone(manifest)
	kind, _ := m["kind"].(string)
	if kind == "Secret" {
		for _, key := range []string{"data", "stringData"} {
			if _, ok := m[key]; ok {
				m[key] = "[redacted]"
			}
		}
	}
	if kind == "ConfigMap" {
		for _, key := range []string{"data", "binaryData"} {
			if _, ok := m[key]; ok {
				m[key] = "[redacted]"
			}
		}
	}
	delete(m, "status")
	meta := obj(m["metadata"])
	for _, key := range []string{"managedFields", "resourceVersion", "uid", "creationTimestamp", "generation"} {
		delete(meta, key)
	}
	var walk func(any)
	walk = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for key, child := range v {
				lower := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
				if strings.Contains(lower, "password") || strings.Contains(lower, "token") || strings.Contains(lower, "credential") || strings.Contains(lower, "privatekey") || strings.Contains(lower, "authorization") || strings.Contains(lower, "secret") || strings.Contains(lower, "lastappliedconfiguration") {
					v[key] = "[redacted]"
					continue
				}
				// Literal env entries can contain credentials even under innocent names.
				if key == "env" {
					if entries, ok := child.([]any); ok {
						for _, entry := range entries {
							item := obj(entry)
							if _, ok := item["value"]; ok {
								item["value"] = "[redacted]"
							}
						}
					}
				}
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(m)
	return m
}
func desiredDiff(base, proposed []map[string]any) (string, error) {
	old, next := map[string]map[string]any{}, map[string]map[string]any{}
	ids := map[string]bool{}
	for i, items := range [][]map[string]any{base, proposed} {
		target := old
		if i == 1 {
			target = next
		}
		for _, m := range items {
			id := manifestID(m)
			if target[id] != nil {
				return "", fmt.Errorf("duplicate rendered resource")
			}
			target[id] = m
			ids[id] = true
		}
	}
	names := make([]string, 0, len(ids))
	for id := range ids {
		names = append(names, id)
	}
	sort.Strings(names)
	var out strings.Builder
	for _, id := range names {
		b, bok := old[id]
		p, pok := next[id]
		if bok && pok && Digest(b) == Digest(p) {
			continue
		}
		action := "Modified"
		if !bok {
			action = "Added"
		}
		if !pok {
			action = "Removed"
		}
		var before, after any
		if bok {
			before = redactManifest(b)
		}
		if pok {
			after = redactManifest(p)
		}
		bb, _ := json.MarshalIndent(before, "", "  ")
		pp, _ := json.MarshalIndent(after, "", "  ")
		fmt.Fprintf(&out, "%s %s\nBefore:\n%s\nProposed:\n%s\n\n", action, id, bb, pp)
	}
	if out.Len() == 0 {
		return "No rendered differences.", nil
	}
	return out.String(), nil
}

var diffResourceHeader = regexp.MustCompile(`^===== [a-zA-Z0-9.-]*/[a-zA-Z][a-zA-Z0-9]* [a-z0-9.-]*/[a-z0-9.-]+ ======$`)
var tuningScalar = regexp.MustCompile(`^[0-9.eE+MGTPEKkmuni-]+$`)
var diffHunkHeader = regexp.MustCompile(`^@@ -[0-9]+(,[0-9]+)? \+[0-9]+(,[0-9]+)? @@$`)

func safeTuningLine(line string) bool {
	// Accept both GNU/BSD normal (<, >) and unified (+, -) output. YAML often
	// quotes integral resource quantities; validate the scalar, not arbitrary text.
	text := strings.TrimLeft(line, " +-<>")
	parts := strings.SplitN(text, ":", 2)
	if len(parts) != 2 {
		return false
	}
	scalar := strings.TrimSpace(parts[1])
	if len(scalar) > 128 {
		return false
	}
	// Reject comments and multiline scalars before echoing the original line.
	unquoted := scalar
	if len(scalar) >= 2 && ((scalar[0] == '"' && scalar[len(scalar)-1] == '"') || (scalar[0] == '\'' && scalar[len(scalar)-1] == '\'')) {
		unquoted = scalar[1 : len(scalar)-1]
	}
	if !tuningScalar.MatchString(unquoted) {
		return false
	}
	var value any
	if yaml.Unmarshal([]byte(scalar), &value) != nil {
		return false
	}
	switch parts[0] {
	case "replicas", "replicaCount":
		_, err := strconv.ParseUint(fmt.Sprint(value), 10, 32)
		return err == nil
	case "cpu", "memory":
		q, err := resource.ParseQuantity(fmt.Sprint(value))
		return err == nil && q.Sign() >= 0
	}
	return false
}

// Never persist raw CLI output: drift can include plaintext env/config values.
// Keep resource identities, numeric tuning changes and controlled hunk markers.
func redactDiff(b []byte) string {
	var out strings.Builder
	hidden := false
	for _, line := range strings.Split(string(b), "\n") {
		if diffResourceHeader.MatchString(line) || diffHunkHeader.MatchString(line) || safeTuningLine(line) {
			out.WriteString(line + "\n")
			hidden = false
		} else if line != "" && !hidden {
			out.WriteString("[non-tuning values redacted]\n")
			hidden = true
		}
	}
	return out.String()
}
func (a *Argo) Diff(ctx context.Context, r *Request) (string, string, error) {
	app, e := a.application(ctx, r.Scope)
	if e != nil {
		return "", "", e
	}
	positions, e := a.positionsForApplication(ctx, r.Scope, app)
	if e != nil {
		return "", "", e
	}
	// Recheck every sibling on refresh in case the Application sources changed.
	for name := range r.ComponentChanges {
		target, err := componentScope(r.Scope, name)
		if err != nil {
			return "", "", err
		}
		if _, err = a.positionsForApplication(ctx, target, app); err != nil {
			return "", "", err
		}
	}
	base, e := a.manifests(ctx, r.Scope, positions, r.Base)
	if e != nil {
		return "", "", e
	}
	proposed, e := a.manifests(ctx, r.Scope, positions, r.Head)
	if e != nil {
		return "", "", e
	}
	normalizeNamespaces(app, base, proposed)
	desired, e := desiredDiff(base, proposed)
	if e != nil {
		return "", "", e
	}
	args := append([]string{"app", "diff", r.Scope.ArgoApplication, "--exit-code", "--diff-exit-code", "1"}, revisionArgs(positions, r.Head)...)
	b, code, e := a.run(ctx, args...)
	if e != nil || code > 1 {
		return "", "", fmt.Errorf("Argo live diff failed")
	}
	live := redactDiff(b)
	if r.ValuesMode && code == 1 {
		current, err := a.readManifests(ctx, []string{"app", "manifests", r.Scope.ArgoApplication, "--source", "live"})
		if err != nil {
			return "", "", err
		}
		normalizeNamespaces(app, current)
		live, err = liveDiff(b, current, proposed)
		if err != nil {
			return "", "", err
		}
	}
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

// Authenticate rejects anonymous sessions even when the server permits them.
func (a *Argo) Authenticate(ctx context.Context) error {
	b, code, err := a.run(ctx, "account", "get-user-info", "-o", "json")
	var result struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if err != nil || code != 0 || json.Unmarshal(b, &result) != nil || !result.LoggedIn {
		return fmt.Errorf("cannot authenticate with ArgoCD")
	}
	return nil
}
