package rbac

type PreviewPolicy struct {
	DefaultHours int `json:"defaultHours" yaml:"defaultHours"`
	MaxHours     int `json:"maxHours" yaml:"maxHours"`
}

func (p PreviewPolicy) Defaults() PreviewPolicy {
	if p.DefaultHours == 0 {
		p.DefaultHours = 8
	}
	if p.MaxHours == 0 {
		p.MaxHours = 168
	}
	return p
}
func (p PreviewPolicy) Valid() bool {
	return p.DefaultHours >= 1 && p.MaxHours >= p.DefaultHours && p.MaxHours <= 8760
}

// OrgIntegrations stores destinations and references to the selected secret backend.
type OrgIntegrations struct {
	PreviewPolicy PreviewPolicy `json:"previewPolicy" yaml:"previewPolicy,omitempty"`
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
