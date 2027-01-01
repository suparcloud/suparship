package domain

// PreviewOverride contains Helm overrides and non-secret literal variables.
type PreviewOverride struct {
	Values map[string]any    `json:"values,omitempty" yaml:"values,omitempty"`
	Vars   map[string]string `json:"vars,omitempty" yaml:"vars,omitempty"`
}

func (o PreviewOverride) Validate(service string) error {
	for name, value := range o.Vars {
		if err := validateComponentEnvVar(service, ComponentEnvVar{Name: name, Value: value}); err != nil {
			return err
		}
	}
	return nil
}

// PreviewLayers returns overrides in ascending priority after the shared preview band.
func (a *App) PreviewLayers(c ComponentSpec, base string) [2]PreviewOverride {
	layers := [2]PreviewOverride{c.PreviewOverrides[base], {}}
	if a.RenderingPreview != nil {
		layers[1] = a.RenderingPreview.Overrides[c.Name]
	}
	return layers
}
