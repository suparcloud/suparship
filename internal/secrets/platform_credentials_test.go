package secrets_test

import (
	"context"
	"testing"

	"github.com/suparcloud/suparship/internal/secrets"
	"github.com/suparcloud/suparship/internal/secrets/hcvault"
	"github.com/suparcloud/suparship/internal/secrets/onepassword"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPlatformCredentialsBackends(t *testing.T) {
	ctx := context.Background()
	opClient := onepassword.NewFakeClient()
	if _, err := opClient.CreateVault(ctx, "platform-test", ""); err != nil {
		t.Fatal(err)
	}
	vaults, err := opClient.ListVaults(ctx)
	if err != nil {
		t.Fatal(err)
	}
	op := onepassword.NewSAVaultStore(opClient, func(secrets.Scope) (string, error) { return vaults[0].ID, nil })
	backends := map[string]secrets.VaultStore{
		"kubernetes": secrets.NewK8sVaultStore(fake.NewSimpleClientset()),
		"1password":  op,
		"vault":      hcvault.NewHCVaultStore(hcvault.NewFakeClient()),
	}
	for name, backend := range backends {
		t.Run(name, func(t *testing.T) {
			store := secrets.NewPlatformCredentialStore(backend)
			initial := map[string][]byte{"awsAccessKeyID": []byte("key"), "awsSecretAccessKey": []byte("secret"), "awsSessionToken": []byte("temporary")}
			if err := store.SavePlatformCredentials(ctx, "registry-default", initial); err != nil {
				t.Fatal(err)
			}
			got, err := store.LoadPlatformCredentials(ctx, "registry-default")
			if err != nil {
				t.Fatal(err)
			}
			if string(got["awsSecretAccessKey"]) != "secret" {
				t.Fatal("credentials did not round-trip")
			}
			if err := store.SavePlatformCredentials(ctx, "registry-default", map[string][]byte{"password": []byte("rotated")}); err != nil {
				t.Fatal(err)
			}
			got, err = store.LoadPlatformCredentials(ctx, "registry-default")
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || string(got["password"]) != "rotated" {
				t.Fatal("rotation retained old credential keys")
			}
			if _, err := store.LoadPlatformCredentials(ctx, "registry-other"); err == nil {
				t.Fatal("expected missing item error")
			}
			for _, tier := range []secrets.Tier{secrets.TierApp, secrets.TierShared} {
				keys, err := backend.ListKeys(ctx, secrets.GlobalScope(), tier, "registry-default")
				if err != nil {
					t.Fatal(err)
				}
				if len(keys) != 0 {
					t.Fatal("platform credentials mixed with application secrets")
				}
			}
		})
	}
}
