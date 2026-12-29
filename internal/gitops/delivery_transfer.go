package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

const routesKey = "suparship.io/delivery-routes"
const sourceKey = "suparship.io/source-application"

// DeliveryTransfer persists only the exact stage releases and policies needed
// to retry a handoff. Credentials and Freight contents stay in Kubernetes.
type DeliveryTransfer struct {
	Scope, App, From, To string
	Stages               map[string]string
	Policies             []KargoPromotionPolicy
	Moved                bool
}

func (p *Publisher) deliveryFile(dir, scope, app string) string {
	return p.outputDir(dir, ".suparship", "delivery", scope, app+".json")
}
func (p *Publisher) saveDelivery(dir string, d *DeliveryTransfer) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return p.writeFile(p.deliveryFile(dir, d.Scope, d.App), b)
}

func (p *Publisher) writeDeliveryProject(dir, project string, annotations map[string]string) error {
	obj := BuildKargoProject(project, p.cfg.Branding)
	obj.Metadata.Annotations = annotations
	b, err := yaml.Marshal(obj)
	if err != nil {
		return err
	}
	return p.writeFile(p.outputDir(dir, "_infra", "kargo", obj.Metadata.Name+"-project.yaml"), b)
}

func (p *Publisher) EnsureDeliveryProject(ctx context.Context, project string) error {
	if len(validation.IsDNS1123Label(KargoNamespaceForProject(project))) != 0 {
		return errors.New("invalid delivery project")
	}
	return p.withClonedRepo(ctx, func(dir string) error {
		_, a, err := p.deliveryProject(dir, project, "")
		if err != nil {
			return err
		}
		if a == nil {
			a = map[string]string{}
		}
		a["suparship.io/native-project"] = project
		if err = p.writeDeliveryProject(dir, project, a); err != nil {
			return err
		}
		return p.commitAndPush(ctx, dir, "Provision Kargo project "+project)
	})
}

func (p *Publisher) pipelineFiles(dir, project, scope, app string) ([]string, error) {
	root := p.outputDir(dir, "_infra", "kargo")
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, KargoNamespaceForProject(project)+"-"+app+"-") || (!strings.HasSuffix(n, "-stage.yaml") && !strings.HasSuffix(n, "-warehouse.yaml")) {
			continue
		}
		f := filepath.Join(root, n)
		if kargoManifestLabel(f, labelApp) == app && kargoManifestLabel(f, labelProject) == scope {
			files = append(files, f)
		}
	}
	return files, nil
}

// Move only the generated resources carrying both source labels. Retain the
// empty dedicated Project on reversal to preserve its Freight and audit trail.
func (p *Publisher) moveDelivery(dir string, d *DeliveryTransfer) error {
	root := p.outputDir(dir, "_infra", "kargo")
	from, to := KargoNamespaceForProject(d.From), KargoNamespaceForProject(d.To)
	files, err := p.pipelineFiles(dir, d.From, d.Scope, d.App)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("source pipeline disappeared")
	}
	target := d.To
	if d.To == d.Scope {
		target = d.From
	}
	if err = p.bindDelivery(dir, d); err != nil {
		return err
	}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var doc yaml.Node
		if err = yaml.Unmarshal(b, &doc); err != nil {
			return err
		}
		meta := field(doc.Content[0], "metadata")
		ns, label := field(meta, "namespace"), field(field(meta, "labels"), labelKargoProject)
		if ns == nil || label == nil || ns.Value != from || label.Value != from {
			return fmt.Errorf("unexpected Kargo ownership for %s", file)
		}
		ns.Value = to
		label.Value = to
		b, err = yaml.Marshal(&doc)
		if err != nil {
			return err
		}
		dest := filepath.Join(root, to+strings.TrimPrefix(filepath.Base(file), from))
		if _, err = os.Lstat(dest); !os.IsNotExist(err) {
			return errors.New("destination pipeline already exists")
		}
		for stage := range d.Stages {
			env := strings.TrimPrefix(stage, d.App+"-")
			old, newMsg := promotionMessage(d.Scope, d.App, "", env), promotionMessage(d.Scope, d.App, target, env)
			if d.To == d.Scope {
				old, newMsg = newMsg, old
			}
			b = []byte(strings.ReplaceAll(string(b), "message: "+old+"\n", "message: "+newMsg+"\n"))
		}
		if err = os.WriteFile(dest, b, 0644); err != nil {
			return err
		}
		if err = os.Remove(file); err != nil {
			return err
		}
	}
	for _, base := range []string{p.outputDir(dir, "_composed-apps"), p.outputDir(dir, ".suparship", "releases", d.Scope, d.App)} {
		if _, err = os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err = filepath.WalkDir(base, func(file string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(file, ".yaml") {
				return err
			}
			b, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			text := string(b)
			for stage := range d.Stages {
				key := "kargo.akuity.io/authorized-stage: "
				text = strings.ReplaceAll(text, key+from+":"+stage+"\n", key+to+":"+stage+"\n")
			}
			if text != string(b) {
				return os.WriteFile(file, []byte(text), 0644)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *Publisher) deliveryPolicies(dir, project string, d *DeliveryTransfer, keep, auto bool) error {
	root := p.outputDir(dir, "_infra", "kargo")
	policies, err := p.readKargoPromotionPolicies(root, KargoNamespaceForProject(project))
	if err != nil {
		return err
	}
	out := policies[:0]
	for _, policy := range policies {
		if _, owned := d.Stages[policy.Stage]; !owned {
			out = append(out, policy)
		}
	}
	if keep {
		for _, policy := range d.Policies {
			policy.AutoPromotionEnabled = auto && policy.AutoPromotionEnabled
			out = append(out, policy)
		}
	}
	return p.writeKargoProjectConfig(root, project, out)
}

// TransferDelivery runs after Argo adoption and before restoring the original
// identity. Each push is a durable checkpoint for interrupted transfers.
func (p *Publisher) TransferDelivery(ctx context.Context, scope, app, target string, reverse bool, revision string) error {
	if len(validation.IsDNS1123Label(scope))+len(validation.IsDNS1123Label(app))+len(validation.IsDNS1123Label(target))+len(validation.IsDNS1123Label(KargoNamespaceForProject(target))) != 0 || target == scope || target == "default" {
		return errors.New("invalid delivery identity")
	}
	// Do not hold the shared publisher cache lock while waiting on controllers.
	tmp, err := os.MkdirTemp("", "suparship-delivery-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	isolated := &Publisher{cfg: p.cfg, repoCacheDir: filepath.Join(tmp, "checkout")}
	defer repoLocks.Delete(isolated.repoCacheDir)
	return isolated.withClonedRepo(ctx, func(dir string) error {
		if err := isolated.checkCheckout(dir); err != nil {
			return err
		}
		if revision != "" {
			head, err := layoutGit(ctx, dir, "rev-parse", "HEAD")
			if err != nil || head != revision {
				return errors.New("review delivery changes again")
			}
		}
		native, err := p.nativeLayout(dir, scope, app)
		if err != nil || native != target || !p.dedicated(dir, app) {
			return errors.New("dedicated project required")
		}
		current, _, err := p.deliveryProject(dir, scope, app)
		if err != nil {
			return err
		}
		from, to := scope, target
		if reverse {
			from, to = to, from
		}
		file := p.deliveryFile(dir, scope, app)
		var d DeliveryTransfer
		data, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			if current == to {
				return nil
			}
			files, err := p.pipelineFiles(dir, from, scope, app)
			if err != nil || len(files) == 0 {
				return err
			}
			if !reverse {
				if _, err = p.targetAnnotations(dir, to, scope, app); err != nil {
					return err
				}
			}
			d = DeliveryTransfer{Scope: scope, App: app, From: from, To: to, Stages: map[string]string{}}
			for _, f := range files {
				if !strings.HasSuffix(f, "-stage.yaml") {
					continue
				}
				stage := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), KargoNamespaceForProject(from)+"-"), "-stage.yaml")
				d.Stages[stage] = ""
			}
			policies, e := p.readKargoPromotionPolicies(p.outputDir(dir, "_infra", "kargo"), KargoNamespaceForProject(from))
			if e != nil {
				return e
			}
			for _, policy := range policies {
				if _, ok := d.Stages[policy.Stage]; ok {
					d.Policies = append(d.Policies, policy)
				}
			}
			if p.cfg.DeliveryCheck == nil {
				return errors.New("delivery verification unavailable")
			}
			if err = p.deliveryPolicies(dir, from, &d, true, false); err != nil {
				return err
			}
			if err = p.setDeliveryHold(dir, &d, true); err != nil {
				return err
			}
			if err = p.saveDelivery(dir, &d); err != nil {
				return err
			}
			if err = p.commitAndPush(ctx, dir, "Pause promotions for "+target); err != nil {
				return err
			}
		} else if err != nil || json.Unmarshal(data, &d) != nil || d.Scope != scope || d.App != app || d.From != from || d.To != to || d.Moved != (current == to) {
			return errors.New("retry the original delivery transfer")
		}
		if p.cfg.DeliveryCheck == nil {
			return errors.New("delivery verification unavailable")
		}
		if !d.Moved {
			if err = p.cfg.DeliveryCheck(ctx, &d); err != nil {
				return err
			}
			if err = p.moveDelivery(dir, &d); err != nil {
				return err
			}
			if err = p.deliveryPolicies(dir, from, &d, false, false); err != nil {
				return err
			}
			if err = p.deliveryPolicies(dir, to, &d, true, false); err != nil {
				return err
			}
			d.Moved = true
			if err = p.saveDelivery(dir, &d); err != nil {
				return err
			}
			if err = p.commitAndPush(ctx, dir, "Transfer Kargo delivery to "+to); err != nil {
				return err
			}
		}
		if err = p.cfg.DeliveryCheck(ctx, &d); err != nil {
			return err
		}
		if err = p.deliveryPolicies(dir, to, &d, true, true); err != nil {
			return err
		}
		if err = p.setDeliveryHold(dir, &d, false); err != nil {
			return err
		}
		if err = os.Remove(file); err != nil {
			return err
		}
		return p.commitAndPush(ctx, dir, "Resume verified delivery for "+to)
	})
}
func (p *Publisher) setDeliveryHold(dir string, d *DeliveryTransfer, hold bool) error {
	_, a, err := p.deliveryProject(dir, d.Scope, "")
	if err != nil {
		return err
	}
	if a == nil {
		a = map[string]string{}
	}
	key := "suparship.io/hold-" + d.App
	if hold {
		a[key] = "true"
	} else {
		delete(a, key)
	}
	return p.writeDeliveryProject(dir, d.Scope, a)
}

// New pipelines can bind immediately. Never move an existing Warehouse or
// Stage on ordinary publication, which would bypass the verified handoff.
func (p *Publisher) bootstrapDelivery(dir, scope, app string) error {
	target, err := p.nativeLayout(dir, scope, app)
	if err != nil || target == "" || !p.dedicated(dir, app) || target == scope {
		return err
	}
	existing, _, err := p.deliveryProject(dir, scope, app)
	if err != nil || existing != scope {
		return err
	}
	files, err := p.pipelineFiles(dir, scope, scope, app)
	if err != nil || len(files) > 0 {
		return err
	}
	return p.bindDelivery(dir, &DeliveryTransfer{Scope: scope, App: app, From: scope, To: target})
}

func (p *Publisher) bindDelivery(dir string, d *DeliveryTransfer) error {
	target := d.To
	if d.To == d.Scope {
		target = d.From
	}
	_, src, err := p.deliveryProject(dir, d.Scope, "")
	if err != nil {
		return err
	}
	if src == nil {
		src = map[string]string{}
	}
	routes := map[string]string{}
	if raw := src[routesKey]; raw != "" {
		if err = json.Unmarshal([]byte(raw), &routes); err != nil || routes == nil {
			return errors.New("invalid delivery routes")
		}
	}
	if d.To == d.Scope {
		delete(routes, d.App)
	} else {
		routes[d.App] = target
	}
	raw, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	src[routesKey] = string(raw)
	if len(routes) == 0 {
		delete(src, routesKey)
	}
	if err = p.writeDeliveryProject(dir, d.Scope, src); err != nil {
		return err
	}
	if d.To != d.Scope {
		if len(validation.IsDNS1123Label(KargoNamespaceForProject(target))) != 0 {
			return errors.New("invalid Kargo namespace")
		}
		annotations, e := p.targetAnnotations(dir, target, d.Scope, d.App)
		if e != nil {
			return e
		}
		if err = p.writeDeliveryProject(dir, target, annotations); err != nil {
			return err
		}
	}

	return nil
}

func (p *Publisher) targetAnnotations(dir, target, scope, app string) (map[string]string, error) {
	b, e := os.ReadFile(p.outputDir(dir, "_infra", "kargo", KargoNamespaceForProject(target)+"-project.yaml"))
	if os.IsNotExist(e) {
		return map[string]string{sourceKey: scope + "/" + app}, nil
	}
	var obj KargoProject
	if e != nil || yaml.Unmarshal(b, &obj) != nil || obj.Metadata.Annotations[sourceKey] != scope+"/"+app || obj.Metadata.Annotations["suparship.io/delivery-hold"] != "" {
		return nil, errors.New("destination project reserved or paused")
	}
	return obj.Metadata.Annotations, nil
}
