package registry

import (
	"context"
	"fmt"
	"github.com/suparcloud/suparship/internal/secrets"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestLegacyRegistryMigratesFirstAndLegacySavePreservesList(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: configMapName, Namespace: namespace}, Data: map[string]string{configMapKey: "enabled: true\nurl: ghcr.io\nusername: robot\nauthSecretRef: original\ninsecure: true\nenvironments: [prod]\n"}})
	backend := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
	store := NewStore(client, backend)
	entries, err := store.List(ctx)
	if err != nil || len(entries) != 1 {
		t.Fatalf("legacy list: %v %v", entries, err)
	}
	seedAuthSecret(t, store, "original", map[string][]byte{"password": []byte("original-password")})
	first := entries[0]
	if first.ID != "default" || first.AuthSecretRef != "original" || !first.Insecure || first.Environments[0] != "prod" {
		t.Fatalf("lost legacy fields: %+v", first)
	}
	entries = append(entries, Config{ID: "second", Enabled: true, URL: "docker.example.com", Username: "user", Credentials: map[string]string{"password": "private-password"}})
	if err := store.SaveAll(ctx, entries); err != nil {
		t.Fatal(err)
	}
	got, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].URL != "ghcr.io" || got[0].CredentialRef != "registry-default" {
		t.Fatalf("migration changed order: %+v", got)
	}
	if got[1].Credentials != nil || entries[1].Credentials != nil {
		t.Fatal("credentials were not cleared")
	}
	cm, _ := client.CoreV1().ConfigMaps(namespace).Get(ctx, configMapName, metav1.GetOptions{})
	if strings.Contains(cm.Data[configMapKey], "private-password") {
		t.Fatal("password leaked to ConfigMap")
	}
	data, err := backend.LoadPlatformCredentials(ctx, got[1].CredentialRef)
	if err != nil || string(data["password"]) != "private-password" {
		t.Fatal("missing backend credentials", err)
	}
	savedSecrets, _ := client.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{})
	if len(savedSecrets.Items) != 1 || savedSecrets.Items[0].Name != "original" {
		t.Fatal("created plaintext source Secret outside backend")
	}
	first.Name = "Updated"
	if err := store.Save(ctx, &first); err != nil {
		t.Fatal(err)
	}
	got, _ = store.List(ctx)
	if len(got) != 2 || got[1].URL != "docker.example.com" {
		t.Fatal("legacy save erased other registries")
	}
	if err := store.SaveAll(ctx, got); err != nil {
		t.Fatal(err)
	}
	data, err = backend.LoadPlatformCredentials(ctx, got[1].CredentialRef)
	if err != nil || string(data["password"]) != "private-password" {
		t.Fatal("save without credentials lost password")
	}

}

func TestMultipleKargoCredentialsAndCleanup(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	backend := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
	store := NewStore(client, backend)
	entries := []Config{
		{ID: "default", Enabled: true, URL: "ghcr.io", Username: "robot", Credentials: map[string]string{"password": "first"}},
		{ID: "ecr", Enabled: true, URL: "123456789012.dkr.ecr.us-east-1.amazonaws.com", Provider: "ecr", AuthMode: "accessKey", AWSRegion: "us-east-1", Credentials: map[string]string{"awsAccessKeyID": "key", "awsSecretAccessKey": "secret"}},
		{ID: "acr", Enabled: true, URL: "example.azurecr.io", Provider: "acr", AuthMode: "servicePrincipal", ClientID: "client", Credentials: map[string]string{"clientSecret": "secret"}},
	}
	if err := store.SaveAll(ctx, entries); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureKargoCred(ctx, "kargo-demo"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{KargoCredSecretName, KargoCredSecretName + "-ecr", KargoCredSecretName + "-acr"} {
		sec, err := client.CoreV1().Secrets("kargo-demo").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(sec.Data["repoURL"]) == 0 || string(sec.Data["repoURLIsRegex"]) != "true" {
			t.Fatal("missing scoped matching")
		}
		if name == KargoCredSecretName+"-ecr" && string(sec.Data["awsSecretAccessKey"]) != "secret" {
			t.Fatal("ECR keys not provisioned")
		}
		if name == KargoCredSecretName+"-acr" && string(sec.Data["username"]) != "client" {
			t.Fatal("ACR client ID missing")
		}
	}
	// An unrelated managed image Secret must survive cleanup.
	_, err := client.CoreV1().Secrets("kargo-demo").Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Labels: map[string]string{"app.kubernetes.io/managed-by": "suparship", kargoCredTypeLabel: kargoCredTypeImage}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	entries[0].Enabled = false
	entries[1].AuthMode = "workloadIdentity"
	if err := store.SaveAll(ctx, entries[:2]); err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureKargoCred(ctx, "kargo-demo"); err != nil {
		t.Fatal(err)
	}
	secs, err := client.CoreV1().Secrets("kargo-demo").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(secs.Items) != 1 || secs.Items[0].Name != "unrelated" {
		t.Fatalf("stale secrets or unsafe cleanup: %+v", secs.Items)
	}
}

func TestRegistryListValidation(t *testing.T) {
	cases := []struct {
		name    string
		entries []Config
	}{
		{"duplicate id", []Config{{ID: "same", Enabled: true, URL: "one.io"}, {ID: "same", Enabled: true, URL: "two.io"}}},
		{"duplicate host", []Config{{ID: "one", Enabled: true, URL: "one.io"}, {ID: "two", Enabled: true, URL: "one.io"}}},
		{"invalid mode", []Config{{Enabled: true, URL: "one.io", AuthMode: "workloadIdentity"}}},
		{"ECR host", []Config{{Enabled: true, URL: "attacker.example", Provider: "ecr", AuthMode: "accessKey", AWSRegion: "us-east-1"}}},
		{"ACR host", []Config{{Enabled: true, URL: "attacker.example", Provider: "acr", AuthMode: "managedIdentity"}}},
		{"role missing", []Config{{Enabled: true, URL: "123456789012.dkr.ecr.us-east-1.amazonaws.com", Provider: "ecr", AuthMode: "iamRole", AWSRegion: "us-east-1"}}},
		{"path", []Config{{Enabled: true, URL: "ghcr.io/org"}}},
		{"unknown credential", []Config{{Enabled: true, URL: "ghcr.io", Credentials: map[string]string{"unknown": "secret"}}}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if ValidateList(tt.entries) == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestRegistryEmptyListStaysEmpty(t *testing.T) {
	store := NewStore(fake.NewSimpleClientset())
	ctx := context.Background()
	if err := store.SaveAll(ctx, []Config{}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.List(ctx)
	if err != nil || len(entries) != 0 {
		t.Fatalf("%v %v", entries, err)
	}
}

type failingCredentialBackend struct{}

func (failingCredentialBackend) SavePlatformCredentials(context.Context, string, map[string][]byte) error {
	return fmt.Errorf("backend unavailable")
}
func (failingCredentialBackend) LoadPlatformCredentials(context.Context, string) (map[string][]byte, error) {
	return nil, fmt.Errorf("backend unavailable")
}

func TestRegistryBackendFailureDoesNotFallBackOrChangeConfig(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client)
	cfg := Config{ID: "default", Enabled: true, URL: "ghcr.io", AuthSecretRef: "original"}
	seedAuthSecret(t, store, "original", map[string][]byte{"password": []byte("original")})
	if err := store.Save(ctx, &cfg); err != nil {
		t.Fatal(err)
	}
	store.credentialsStore = failingCredentialBackend{}
	cfg.Credentials = map[string]string{"password": "new"}
	if err := store.Save(ctx, &cfg); err == nil {
		t.Fatal("expected backend error")
	}
	persisted, err := store.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.AuthSecretRef != "original" || persisted.CredentialRef != "" {
		t.Fatal("failed save changed persisted reference")
	}
	secretsList, _ := client.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{})
	if len(secretsList.Items) != 1 {
		t.Fatal("created fallback Secret")
	}
	persisted.CredentialRef = "registry-default"
	if _, err := store.credentialData(ctx, persisted); err == nil {
		t.Fatal("read fell back to original Secret")
	}
}

func TestRegistryMissingBackendRefusedForNewCredentials(t *testing.T) {
	store := NewStore(fake.NewSimpleClientset())
	if err := store.SaveAll(context.Background(), []Config{{ID: "default", Enabled: true, URL: "ghcr.io", Credentials: map[string]string{"password": "secret"}}}); err == nil {
		t.Fatal("new credentials accepted without a backend")
	}
}

func TestLegacyUpdatePreservesBackendCredentialReference(t *testing.T) {
	ctx := context.Background()
	backend := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
	store := NewStore(fake.NewSimpleClientset(), backend)
	if err := store.SaveAll(ctx, []Config{{ID: "default", Enabled: true, URL: "ghcr.io", Credentials: map[string]string{"password": "saved"}}}); err != nil {
		t.Fatal(err)
	}
	legacy := Config{Enabled: true, URL: "ghcr.io", Username: "updated"}
	if err := store.Save(ctx, &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.CredentialRef != "registry-default" {
		t.Fatal("old client lost backend credential reference")
	}
	if err := store.CheckCredentials(ctx, &legacy); err != nil {
		t.Fatal(err)
	}
}
