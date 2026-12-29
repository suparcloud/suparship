package changerequest

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const namespace = "suparship-system"

// Store persists bounded request records and verified account links. Updates use
// resourceVersion; callers must never overwrite a concurrent review/worker result.
type Store struct{ Client kubernetes.Interface }

func (s *Store) Save(ctx context.Context, r *Request) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	if len(b) > 700000 {
		return fmt.Errorf("review artifact exceeds storage limit")
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "suparship-review-" + r.ID, Namespace: namespace, ResourceVersion: r.Version, Labels: map[string]string{"suparship.io/type": "change-review", "suparship.io/review-scope": r.Scope.Key()}}, Data: map[string]string{"request.json": string(b)}}
	var out *corev1.ConfigMap
	if r.Version == "" {
		out, e = s.Client.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	} else {
		out, e = s.Client.CoreV1().ConfigMaps(namespace).Update(ctx, cm, metav1.UpdateOptions{})
	}
	if e == nil {
		r.Version = out.ResourceVersion
	}
	return e
}
func requestFrom(cm *corev1.ConfigMap) (*Request, error) {
	var r Request
	e := json.Unmarshal([]byte(cm.Data["request.json"]), &r)
	r.Version = cm.ResourceVersion
	return &r, e
}
func (s *Store) Get(ctx context.Context, id string) (*Request, error) {
	cm, e := s.Client.CoreV1().ConfigMaps(namespace).Get(ctx, "suparship-review-"+id, metav1.GetOptions{})
	if e != nil {
		return nil, e
	}
	return requestFrom(cm)
}
func (s *Store) List(ctx context.Context) ([]*Request, error) {
	cms, e := s.Client.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{LabelSelector: "suparship.io/type=change-review"})
	if e != nil {
		return nil, e
	}
	out := []*Request{}
	for i := range cms.Items {
		r, e := requestFrom(&cms.Items[i])
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, nil
}
func identityName(user string) string { return "suparship-review-user-" + Digest(user)[:32] }
func (s *Store) Link(ctx context.Context, id Identity) error {
	// A GitHub identity may be linked to exactly one Suparship user. A single
	// indexed ConfigMap gives that uniqueness a Kubernetes CAS boundary.
	name := "suparship-review-identities"
	cm, e := s.Client.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	create := apierrors.IsNotFound(e)
	if e != nil && !create {
		return e
	}
	if create {
		cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name}, Data: map[string]string{}}
	}
	if cm.Data == nil {
		cm.Data = map[string]string{}
	}
	for _, v := range cm.Data {
		var old Identity
		if json.Unmarshal([]byte(v), &old) != nil {
			return fmt.Errorf("invalid identity registry")
		}
		if old.GitHubID == id.GitHubID && old.User != id.User {
			return fmt.Errorf("GitHub account already linked")
		}
		if old.User == id.User && old.GitHubID != id.GitHubID {
			return fmt.Errorf("account relinking requires administrator removal of the existing link")
		}
	}
	b, _ := json.Marshal(id)
	cm.Data[identityName(id.User)] = string(b)
	if create {
		_, e = s.Client.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	} else {
		_, e = s.Client.CoreV1().ConfigMaps(namespace).Update(ctx, cm, metav1.UpdateOptions{})
	}
	return e
}
func (s *Store) Identities(ctx context.Context) ([]Identity, error) {
	cm, e := s.Client.CoreV1().ConfigMaps(namespace).Get(ctx, "suparship-review-identities", metav1.GetOptions{})
	if apierrors.IsNotFound(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	out := []Identity{}
	for _, raw := range cm.Data {
		var id Identity
		if e = json.Unmarshal([]byte(raw), &id); e != nil {
			return nil, e
		}
		out = append(out, id)
	}
	return out, nil
}

// Lock serializes all side effects across replicas. Jobs are bounded below the
// lease duration. A crashed worker's lock is reclaimed; release is owner-checked.
func (s *Store) Lock(ctx context.Context, owner string) (func(), error) {
	name := "suparship-review-worker-lock"
	now := time.Now()
	cm, e := s.Client.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	create := apierrors.IsNotFound(e)
	if e != nil && !create {
		return nil, e
	}
	if create {
		cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name}}
	} else {
		until, _ := time.Parse(time.RFC3339Nano, cm.Data["until"])
		if until.After(now) {
			return nil, fmt.Errorf("another review operation is running; retry shortly")
		}
	}
	cm.Data = map[string]string{"owner": owner, "until": now.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	if create {
		_, e = s.Client.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	} else {
		_, e = s.Client.CoreV1().ConfigMaps(namespace).Update(ctx, cm, metav1.UpdateOptions{})
	}
	if e != nil {
		return nil, e
	}
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cur, e := s.Client.CoreV1().ConfigMaps(namespace).Get(c, name, metav1.GetOptions{})
		if e == nil && cur.Data["owner"] == owner {
			cur.Data["until"] = time.Now().Format(time.RFC3339Nano)
			_, _ = s.Client.CoreV1().ConfigMaps(namespace).Update(c, cur, metav1.UpdateOptions{})
		}
	}, nil
}
