package changerequest

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// VerifyExisting checks the inherited connection, never creates a second one.
// A diagnostic status proves Commit statuses write and identifies the PAT
// owner without asking the operator to duplicate credentials.
func (m *Manager) VerifyExisting(ctx context.Context, version, publicURL string) error {
	return m.VerifyWithArgo(ctx, version, publicURL, nil)
}

func (m *Manager) VerifyWithArgo(ctx context.Context, version, publicURL string, ref *ArgoAPIReference) error {
	unlock, err := m.Store.Lock(ctx, newID())
	if err != nil {
		return err
	}
	defer unlock()
	old, v, err := m.readStored(ctx)
	if err != nil {
		return err
	}
	if version != v {
		return fmt.Errorf("settings changed; reload before verifying")
	}
	if m.Connections == nil {
		return fmt.Errorf("existing GitOps connection unavailable")
	}
	c, err := m.Connections(ctx)
	if err != nil {
		return err
	}
	if ref == nil && old != nil {
		ref = old.ArgoAPI
	}
	if ref != nil && *ref == (ArgoAPIReference{}) {
		ref = nil
	}
	c.ArgoAPI = ref
	if err = m.resolveArgo(ctx, &c); err != nil {
		return err
	}
	c.UseExistingConnections = true
	c.EligibilityRepository = c.Repository
	if publicURL != "" {
		u, e := url.Parse(publicURL)
		if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
			return fmt.Errorf("Suparship public origin must use HTTPS")
		}
		c.PublicURL = publicURL
	}
	if old != nil {
		c.Scopes = old.Scopes
		if c.PublicURL == "" {
			c.PublicURL = old.PublicURL
		}
		if old.Repository != c.Repository || old.Branch != c.Branch {
			if len(old.Scopes) > 0 {
				return fmt.Errorf("disable app reviews before changing the existing GitOps target")
			}
			requests, e := m.Store.List(ctx)
			if e != nil {
				return e
			}
			if len(requests) > 0 {
				return fmt.Errorf("existing review history belongs to the previous GitOps target")
			}
		}
	}
	if err = c.Validate(); err != nil {
		return err
	}
	if m.Probe != nil {
		if err = m.Probe(ctx, New(c, m.Store, m.Apps, m.Authz), nil); err != nil {
			return err
		}
	} else {
		if c.ArgoServer == "" {
			if err = m.checkKubernetesPermissions(ctx); err != nil {
				return err
			}
		} else if c.ArgoToken == "" && c.ArgoTokenFile == "" {
			return fmt.Errorf("existing ArgoCD API connection needs its access token")
		}
		s := New(c, m.Store, m.Apps, m.Authz)
		if c.ArgoAPI != nil && len(c.Scopes) == 0 {
			if _, code, e := s.Argo.run(ctx, "account", "get-user-info"); e != nil || code != 0 {
				return fmt.Errorf("ArgoCD API verification failed. Check the server, TLS trust and token")
			}
		}
		c.StatusPublisher, err = s.GitHub.VerifyReviewAccess(ctx)
		if err != nil {
			return err
		}
		for _, scope := range c.Scopes {
			if err = s.Argo.Validate(ctx, scope); err != nil {
				return err
			}
		}
	}
	if old != nil && (old.UseExistingConnections != c.UseExistingConnections || old.StatusPublisher != c.StatusPublisher) {
		requests, e := m.Store.List(ctx)
		if e != nil {
			return e
		}
		for _, r := range requests {
			if r.State != "closed" && !(r.State == "merged" && r.Deployment == "healthy") {
				return fmt.Errorf("close or reconcile pending reviews before changing the GitHub status publisher")
			}
		}
	}
	return m.save(ctx, c, v)
}

func (g *GitHub) VerifyReviewAccess(ctx context.Context) (int64, error) {
	base, e := g.Base(ctx)
	if e != nil {
		return 0, fmt.Errorf("could not verify the existing GitOps branch: %w", e)
	}
	var pulls any
	if e = g.Do(ctx, "GET", g.repo()+"/pulls?state=open&per_page=1", nil, &pulls); e != nil {
		return 0, fmt.Errorf("could not verify pull request access: %w", e)
	}
	// Never change branch protection as a side effect of verifying credentials.
	if g.Config.RequireApproval {
		if _, e = g.branchRequirements(ctx); e != nil {
			return 0, e
		}
	}
	var user struct {
		ID int64 `json:"id"`
	}
	if e = g.Do(ctx, "GET", "/user", nil, &user); e != nil || user.ID <= 0 {
		return 0, fmt.Errorf("cannot identify the existing GitOps PAT owner; verify the token in GitOps settings")
	}
	body := map[string]string{"context": "suparship/connection-test", "state": "success", "description": "Existing GitOps PAT can publish review statuses; no deployment or approval."}
	if e = g.Do(ctx, "POST", g.repo()+"/statuses/"+base, body, nil); e != nil {
		return 0, fmt.Errorf("could not verify commit status publishing: %w", e)
	}
	return user.ID, nil
}

// Core mode uses exactly the same Kubernetes identity as the platform. Its
// local Argo server needs read/watch access and port forwarding to repo-server
// and Redis. Report denied permissions without automatically broadening RBAC.
func (m *Manager) checkKubernetesPermissions(ctx context.Context) error {
	missing := []string{}
	for _, group := range []struct {
		api       string
		resources []string
		verbs     []string
	}{
		{"", []string{"pods", "services", "configmaps", "secrets"}, []string{"get", "list", "watch"}},
		{"argoproj.io", []string{"applications", "appprojects"}, []string{"get", "list", "watch"}},
		{"", []string{"pods/portforward"}, []string{"create"}},
	} {
		for _, resource := range group.resources {
			for _, verb := range group.verbs {
				parts := strings.SplitN(resource, "/", 2)
				attrs := &authorizationv1.ResourceAttributes{Namespace: "argocd", Group: group.api, Resource: parts[0], Verb: verb}
				if len(parts) == 2 {
					attrs.Subresource = parts[1]
				}
				result, e := m.Store.Client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: attrs}}, metav1.CreateOptions{})
				if e != nil {
					return fmt.Errorf("cannot inspect existing Kubernetes permissions for ArgoCD")
				}
				if !result.Status.Allowed {
					missing = append(missing, verb+" "+resource)
				}
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("existing Kubernetes identity needs these permissions in namespace argocd for review diffs: %s", strings.Join(missing, ", "))
	}
	return nil
}

// A private temporary kubeconfig pins the existing cluster/context to argocd
// without modifying the user's kubeconfig or persisting a duplicate credential.
func coreKubeconfig(cfg *rest.Config, dir string) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("existing Kubernetes connection unavailable")
	}
	cluster := &clientcmdapi.Cluster{Server: cfg.Host, TLSServerName: cfg.ServerName, InsecureSkipTLSVerify: cfg.Insecure, CertificateAuthority: cfg.CAFile, CertificateAuthorityData: cfg.CAData}
	if cfg.Proxy != nil {
		req, e := http.NewRequest("GET", cfg.Host, nil)
		if e != nil {
			return "", e
		}
		proxy, e := cfg.Proxy(req)
		if e != nil {
			return "", e
		}
		if proxy != nil {
			cluster.ProxyURL = proxy.String()
		}
	}
	user := &clientcmdapi.AuthInfo{Token: cfg.BearerToken, TokenFile: cfg.BearerTokenFile, ClientCertificate: cfg.CertFile, ClientCertificateData: cfg.CertData, ClientKey: cfg.KeyFile, ClientKeyData: cfg.KeyData, Username: cfg.Username, Password: cfg.Password, Exec: cfg.ExecProvider, AuthProvider: cfg.AuthProvider, Impersonate: cfg.Impersonate.UserName, ImpersonateUID: cfg.Impersonate.UID, ImpersonateGroups: cfg.Impersonate.Groups, ImpersonateUserExtra: cfg.Impersonate.Extra}
	config := clientcmdapi.Config{Clusters: map[string]*clientcmdapi.Cluster{"existing": cluster}, AuthInfos: map[string]*clientcmdapi.AuthInfo{"existing": user}, Contexts: map[string]*clientcmdapi.Context{"existing": {Cluster: "existing", AuthInfo: "existing", Namespace: "argocd"}}, CurrentContext: "existing"}
	raw, e := clientcmd.Write(config)
	if e != nil {
		return "", e
	}
	name := filepath.Join(dir, "kubeconfig")
	if e = os.WriteFile(name, raw, 0600); e != nil {
		return "", e
	}
	return name, nil
}
