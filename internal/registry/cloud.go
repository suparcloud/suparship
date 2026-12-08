package registry

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/containers/azcontainerregistry"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// cloudCredentialData obtains short-lived tokens. The server reconciles these
// every five minutes, including after restarts and configuration changes.
func (s *Store) cloudCredentialData(ctx context.Context, c *Config) (map[string][]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if c.Provider == "ecr" {
		opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(c.AWSRegion)}
		if c.AuthSecretRef != "" && c.Mode() != "suparshipWorkloadIdentity" {
			sec, err := s.client.CoreV1().Secrets(namespace).Get(ctx, c.AuthSecretRef, metav1.GetOptions{})
			if err != nil {
				return nil, err
			}
			id, key := string(sec.Data["awsAccessKeyID"]), string(sec.Data["awsSecretAccessKey"])
			if id == "" || key == "" {
				return nil, fmt.Errorf("AWS credential secret requires awsAccessKeyID and awsSecretAccessKey")
			}
			opts = append(opts, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(id, key, string(sec.Data["awsSessionToken"]))))
		}
		cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
		if err != nil {
			return nil, fmt.Errorf("load AWS credentials: %w", err)
		}
		if c.Mode() == "iamRole" {
			cfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), c.RoleARN, func(o *stscreds.AssumeRoleOptions) {
				o.RoleSessionName = "suparship-registry"
				if c.ExternalID != "" {
					o.ExternalID = aws.String(c.ExternalID)
				}
			}))
		}
		out, err := ecr.NewFromConfig(cfg).GetAuthorizationToken(ctx, &ecr.GetAuthorizationTokenInput{RegistryIds: []string{strings.Split(c.URL, ".")[0]}})
		if err != nil {
			return nil, fmt.Errorf("obtain ECR token: %w", err)
		}
		for _, auth := range out.AuthorizationData {
			if aws.ToString(auth.ProxyEndpoint) != "https://"+c.URL {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(aws.ToString(auth.AuthorizationToken))
			if err != nil {
				return nil, fmt.Errorf("invalid ECR token encoding")
			}
			u, p, ok := strings.Cut(string(raw), ":")
			if !ok || p == "" {
				return nil, fmt.Errorf("invalid ECR token")
			}
			return map[string][]byte{"username": []byte(u), "password": []byte(p)}, nil
		}
		return nil, fmt.Errorf("ECR returned no token for configured registry")
	}
	options := &azidentity.ManagedIdentityCredentialOptions{}
	if c.ClientID != "" {
		options.ID = azidentity.ClientID(c.ClientID)
	}
	var cred azcore.TokenCredential
	var err error
	if c.Mode() == "suparshipWorkloadIdentity" {
		cred, err = azidentity.NewWorkloadIdentityCredential(&azidentity.WorkloadIdentityCredentialOptions{ClientID: c.ClientID})
	} else {
		cred, err = azidentity.NewManagedIdentityCredential(options)
	}
	if err != nil {
		return nil, fmt.Errorf("initialize Azure managed identity: %w", err)
	}
	client, err := azcontainerregistry.NewAuthenticationClient("https://"+c.URL, nil)
	if err != nil {
		return nil, err
	}
	return exchangeACRCredential(ctx, c.URL, cred, client)
}

func exchangeACRCredential(ctx context.Context, host string, cred azcore.TokenCredential, client *azcontainerregistry.AuthenticationClient) (map[string][]byte, error) {
	token, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{"https://containerregistry.azure.net/.default"}})
	if err != nil {
		return nil, fmt.Errorf("obtain Azure identity token: %w", err)
	}
	out, err := client.ExchangeAADAccessTokenForACRRefreshToken(ctx, azcontainerregistry.PostContentSchemaGrantTypeAccessToken, host, &azcontainerregistry.AuthenticationClientExchangeAADAccessTokenForACRRefreshTokenOptions{AccessToken: &token.Token})
	if err != nil {
		return nil, fmt.Errorf("exchange ACR token: %w", err)
	}
	if out.RefreshToken == nil || *out.RefreshToken == "" {
		return nil, fmt.Errorf("ACR returned an empty token")
	}
	return map[string][]byte{"username": []byte("00000000-0000-0000-0000-000000000000"), "password": []byte(*out.RefreshToken)}, nil
}
