package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/containers/azcontainerregistry"
	"github.com/suparcloud/suparship/internal/secrets"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestECRRoleTokenRefreshAndFailurePreservesCredential(t *testing.T) {
	var generation atomic.Int32
	generation.Store(1)
	var stsCalls atomic.Int32
	stsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stsCalls.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("Action") != "AssumeRole" || r.Form.Get("ExternalId") != "registry-external" || r.Form.Get("RoleArn") != "arn:aws:iam::123456789012:role/registry-reader" {
			t.Error("incorrect role request")
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprintf(w, `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult><Credentials><AccessKeyId>assumed-key</AccessKeyId><SecretAccessKey>assumed-secret</SecretAccessKey><SessionToken>assumed-session</SessionToken><Expiration>%s</Expiration></Credentials></AssumeRoleResult></AssumeRoleResponse>`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	}))
	defer stsServer.Close()
	ecrServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "assumed-key") || r.Header.Get("X-Amz-Security-Token") != "assumed-session" {
			t.Error("ECR request did not use assumed credentials")
		}
		if generation.Load() == 3 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"__type":"AccessDeniedException","message":"denied"}`))
			return
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		_ = json.NewEncoder(w).Encode(map[string]any{"authorizationData": []map[string]any{{"authorizationToken": base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("AWS:token-%d", generation.Load()))), "proxyEndpoint": "https://123456789012.dkr.ecr.us-east-1.amazonaws.com", "expiresAt": time.Now().Add(12 * time.Hour).Unix()}}})
	}))
	defer ecrServer.Close()
	t.Setenv("AWS_ENDPOINT_URL_STS", stsServer.URL)
	t.Setenv("AWS_ENDPOINT_URL_ECR", ecrServer.URL)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore()))
	entries := []Config{{ID: "default", Enabled: true, URL: "123456789012.dkr.ecr.us-east-1.amazonaws.com", Provider: "ecr", AuthMode: "iamRole", AWSRegion: "us-east-1", RoleARN: "arn:aws:iam::123456789012:role/registry-reader", ExternalID: "registry-external", Credentials: map[string]string{"awsAccessKeyID": "source-key", "awsSecretAccessKey": "source-secret"}}}
	if err := store.SaveAll(ctx, entries); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		generation.Store(int32(i))
		err := store.EnsureKargoCred(ctx, "kargo-demo")
		if i < 3 && err != nil {
			t.Fatal(err)
		}
		if i == 3 && err == nil {
			t.Fatal("expected cloud failure")
		}
		sec, err := client.CoreV1().Secrets("kargo-demo").Get(ctx, KargoCredSecretName, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		want := i
		if want == 3 {
			want = 2
		}
		if string(sec.Data["password"]) != fmt.Sprintf("token-%d", want) {
			t.Fatal("token did not refresh or was erased on failure")
		}
	}
	if stsCalls.Load() != 3 {
		t.Fatalf("expected role renewal, got %d calls", stsCalls.Load())
	}
}

type testAzureCredential struct{ fail bool }

func (c testAzureCredential) GetToken(_ context.Context, opts policy.TokenRequestOptions) (azcore.AccessToken, error) {
	if c.fail {
		return azcore.AccessToken{}, fmt.Errorf("identity unavailable")
	}
	if len(opts.Scopes) != 1 || opts.Scopes[0] != "https://containerregistry.azure.net/.default" {
		return azcore.AccessToken{}, fmt.Errorf("wrong scope")
	}
	return azcore.AccessToken{Token: "identity-token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

type testAzureTransport struct {
	t    *testing.T
	fail bool
}

func (tr testAzureTransport) Do(r *http.Request) (*http.Response, error) {
	if tr.fail {
		return nil, fmt.Errorf("exchange unavailable")
	}
	if err := r.ParseForm(); err != nil {
		tr.t.Fatal(err)
	}
	if r.URL.Host != "example.azurecr.io" || r.URL.Path != "/oauth2/exchange" || r.Form.Get("grant_type") != "access_token" || r.Form.Get("access_token") != "identity-token" || r.Form.Get("service") != "example.azurecr.io" {
		tr.t.Error("invalid ACR token exchange")
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"refresh_token":"registry-token"}`)), Request: r}, nil
}
func TestACRIdentityTokenExchange(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		identityFails, exchangeFails bool
	}{{"success", false, false}, {"identity failure", true, false}, {"exchange failure", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := azcontainerregistry.NewAuthenticationClient("https://example.azurecr.io", &azcontainerregistry.AuthenticationClientOptions{ClientOptions: policy.ClientOptions{Transport: testAzureTransport{t: t, fail: tc.exchangeFails}, Retry: policy.RetryOptions{MaxRetries: -1}}})
			if err != nil {
				t.Fatal(err)
			}
			got, err := exchangeACRCredential(context.Background(), "example.azurecr.io", testAzureCredential{fail: tc.identityFails}, client)
			if tc.identityFails || tc.exchangeFails {
				if err == nil {
					t.Fatal("expected failure")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(got["username"]) != "00000000-0000-0000-0000-000000000000" || string(got["password"]) != "registry-token" {
				t.Fatal("incorrect Docker credentials")
			}
		})
	}
}
