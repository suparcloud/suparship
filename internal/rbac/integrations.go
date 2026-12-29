package rbac

// OrgIntegrations stores destinations and references to the selected secret backend.
type OrgIntegrations struct {
	// CredentialsMigrated disables legacy Secret fallback, including after clearing a token.
	CredentialsMigrated bool              `json:"-" yaml:"credentialsMigrated,omitempty"`
	Slack               SlackIntegration  `json:"slack" yaml:"slack,omitempty"`
	GitHub              GitHubIntegration `json:"github" yaml:"github,omitempty"`
}
type SlackIntegration struct {
	// DeploymentAlertDelayMinutes defaults to 10 when unset (zero).
	DeploymentAlertDelayMinutes int    `json:"deploymentAlertDelayMinutes,omitempty" yaml:"deploymentAlertDelayMinutes,omitempty"`
	CredentialRef               string `json:"-" yaml:"credentialRef,omitempty"`
	NotifyOnSuccess             bool   `json:"notifyOnSuccess" yaml:"notifyOnSuccess,omitempty"`
	Enabled                     bool   `json:"enabled" yaml:"enabled"`
	DefaultChannel              string `json:"defaultChannel" yaml:"defaultChannel,omitempty"`
}
type GitHubIntegration struct {
	CredentialRef     string `json:"-" yaml:"credentialRef,omitempty"`
	Enabled           bool   `json:"enabled" yaml:"enabled"`
	DefaultRepository string `json:"defaultRepository" yaml:"defaultRepository,omitempty"`
}
