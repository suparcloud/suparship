package gitops

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func (p *Publisher) deliveryProject(dir, scope, app string) (string, map[string]string, error) {
	read := func(name string) (map[string]string, error) {
		data, err := os.ReadFile(p.outputDir(dir, "_infra", "kargo", KargoNamespaceForProject(name)+"-project.yaml"))
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var obj KargoProject
		if err := yaml.Unmarshal(data, &obj); err != nil {
			return nil, err
		}
		return obj.Metadata.Annotations, nil
	}
	src, err := read(scope)
	if err != nil {
		return "", nil, err
	}
	if src["suparship.io/source-application"] != "" {
		return "", nil, fmt.Errorf("delivery project %s is reserved", scope)
	}
	var routes map[string]string
	if raw := src["suparship.io/delivery-routes"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &routes); err != nil {
			return "", nil, err
		}
	}
	target, ok := routes[app]
	if !ok {
		return scope, src, nil
	}
	native, err := p.nativeLayout(dir, scope, app)
	if err != nil {
		return "", nil, err
	}
	if target == "" || target != native || filepath.Base(target) != target || !p.dedicated(dir, app) {
		return "", nil, fmt.Errorf("invalid dedicated delivery target for %s/%s", scope, app)
	}
	dst, err := read(target)
	if err != nil {
		return "", nil, err
	}
	if dst["suparship.io/source-application"] != scope+"/"+app {
		return "", nil, fmt.Errorf("unexpected delivery owner for %s", target)
	}
	return target, dst, nil
}
