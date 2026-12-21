package kube

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"

	"github.com/suparcloud/suparship/internal/domain"
	corev1 "k8s.io/api/core/v1"
)

const (
	CanonicalServicesKey   = "services.v1.json"
	canonicalMirrorHash    = "suparship.io/service-mirror-sha256"
	canonicalSourceVersion = "suparship.io/service-source-version"
)

func appMirrorHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func encodeServiceUnit(app *domain.App) (string, error) {
	unit, err := domain.NewServiceUnit(app)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(unit)
	return string(raw), err
}

func semanticAppEqual(a, b *domain.App) bool {
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && bytes.Equal(x, y)
}

// ReadServiceUnit returns authoritative service storage if present. An older
// binary may have updated the compatibility mirror; its changed hash indicates
// a downgrade write, so that mirror can be migrated again. An inconsistent
// canonical record with an unchanged mirror is a storage error.
func ReadServiceUnit(cm *corev1.ConfigMap) (domain.ServiceUnit, bool, error) {
	raw, ok := cm.Data[CanonicalServicesKey]
	if !ok {
		return domain.ServiceUnit{}, false, nil
	}
	mirror, ok := cm.Data[appConfigMapKey]
	if !ok {
		return domain.ServiceUnit{}, false, fmt.Errorf("missing compatibility service mirror in %s", cm.Name)
	}
	mirrorHash := cm.Annotations[canonicalMirrorHash]
	if mirrorHash == "" {
		return domain.ServiceUnit{}, false, fmt.Errorf("missing service mirror identity in %s", cm.Name)
	}
	if appMirrorHash(mirror) != mirrorHash {
		return domain.ServiceUnit{}, false, nil
	}
	var unit domain.ServiceUnit
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&unit); err != nil || decoder.Decode(new(any)) != io.EOF {
		return unit, false, fmt.Errorf("invalid canonical service record in %s", cm.Name)
	}
	reconstructed, err := unit.App()
	if err != nil {
		return unit, false, err
	}
	var legacy domain.App
	if err := json.Unmarshal([]byte(mirror), &legacy); err != nil {
		return unit, false, fmt.Errorf("invalid compatibility mirror in %s", cm.Name)
	}
	if cm.Name != appConfigMapName(unit.SourceProject, unit.SourceApp) || !semanticAppEqual(&legacy, reconstructed) {
		return unit, false, fmt.Errorf("canonical service record and compatibility mirror disagree in %s", cm.Name)
	}
	return unit, true, nil
}

// PrepareCanonicalServiceStorage returns a create-only schema update retaining
// the exact existing mirror bytes and the resource version used by release
// adoption. Callers must publish it using Kubernetes resourceVersion CAS.
func PrepareCanonicalServiceStorage(cm *corev1.ConfigMap) (*corev1.ConfigMap, bool, error) {
	if _, current, err := ReadServiceUnit(cm); err != nil {
		return nil, false, err
	} else if current {
		return cm, false, nil
	}
	raw, ok := cm.Data[appConfigMapKey]
	if !ok {
		return nil, false, fmt.Errorf("missing compatibility service mirror in %s", cm.Name)
	}
	var legacy domain.App
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
		return nil, false, fmt.Errorf("invalid compatibility service mirror in %s", cm.Name)
	}
	if cm.Name != appConfigMapName(legacy.ProjectName, legacy.Name) || cm.Labels["suparship.io/project"] != legacy.ProjectName || (cm.Labels["suparship.io/app"] != "" && cm.Labels["suparship.io/app"] != legacy.Name) {
		return nil, false, fmt.Errorf("invalid service source identity in %s", cm.Name)
	}
	data, err := encodeServiceUnit(&legacy)
	if err != nil {
		return nil, false, err
	}
	out := cm.DeepCopy()
	out.Data[CanonicalServicesKey] = data
	if out.Annotations == nil {
		out.Annotations = map[string]string{}
	}
	out.Annotations[canonicalMirrorHash] = appMirrorHash(raw)
	out.Annotations[canonicalSourceVersion] = cm.ResourceVersion
	return out, true, nil
}

// CanonicalFingerprintSource provides the pre-schema-change inventory view
// for unchanged mirrors. Real desired-state writes clear the source-version
// annotation, so later inventory generations change as before.
func CanonicalFingerprintSource(cm *corev1.ConfigMap) (*corev1.ConfigMap, error) {
	if _, ok := cm.Data[CanonicalServicesKey]; !ok {
		return cm, nil
	}
	_, current, err := ReadServiceUnit(cm)
	if err != nil {
		return nil, err
	}
	out := cm.DeepCopy()
	delete(out.Data, CanonicalServicesKey)
	delete(out.Data, mappedServiceSourceKey)
	if sourceVersion, ok := cm.Annotations[canonicalSourceVersion]; current && ok {
		out.ResourceVersion = sourceVersion
	}
	return out, nil
}
