package rbac

type MetricsSettings struct {
	Default   MetricsBackend            `json:"default" yaml:"default"`
	Overrides map[string]MetricsBackend `json:"overrides" yaml:"overrides,omitempty"`
	Interval  int64                     `json:"interval" yaml:"interval,omitempty"`
	Range     string                    `json:"range" yaml:"range,omitempty"`
}

type MetricsBackend struct {
	Provider       string `json:"provider" yaml:"provider"`
	URL            string `json:"url" yaml:"url,omitempty"`
	Secret         string `json:"secret" yaml:"secret,omitempty"`
	ClusterLabel   string `json:"clusterLabel" yaml:"clusterLabel,omitempty"`
	ClusterValue   string `json:"clusterValue" yaml:"clusterValue,omitempty"`
	NamespaceLabel string `json:"namespaceLabel" yaml:"namespaceLabel,omitempty"`
	WorkloadLabel  string `json:"workloadLabel" yaml:"workloadLabel,omitempty"`
}
