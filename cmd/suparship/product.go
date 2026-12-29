package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/suparcloud/suparship/internal/k8s"
	"github.com/suparcloud/suparship/internal/product"
)

func init() {
	projects := &cobra.Command{Use: "project", Short: "Inspect and import Projects"}
	services := &cobra.Command{Use: "service", Short: "Inspect Project Services"}
	rootCmd.AddCommand(projects, services)
	projects.AddCommand(transitionCommand())
	var namespace string
	var report bool
	var projectSlugs map[string]string
	inventory := &cobra.Command{Use: "import SOURCE_SCOPE", Short: "Plan the import of legacy Apps, optionally staging separate native records", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		cfg, _ := cmd.Root().PersistentFlags().GetString("kubeconfig")
		cluster, _ := cmd.Root().PersistentFlags().GetString("context")
		client, err := k8s.NewClientset(cfg, cluster)
		if err != nil {
			return err
		}
		input, err := product.LoadLegacyScope(ctx, client, args[0])
		if err != nil {
			return err
		}
		if len(input.Apps) == 0 {
			return errors.New("no legacy App records found")
		}
		input.ProjectSlugs = projectSlugs
		plan, err := product.PlanLegacyImport(input)
		if err != nil {
			return err
		}
		if report {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				Inventory product.Inventory     `json:"inventory"`
				Aliases   []product.SourceAlias `json:"aliases"`
			}{plan.Inventory(input), plan.Aliases})
		}
		if namespace != "" {
			dyn, err := k8s.NewDynamicClient(cfg, cluster)
			if err != nil {
				return err
			}
			if err := product.ApplyImport(ctx, product.NewConfigMapStore(dyn, namespace), plan); err != nil {
				return err
			}
		}
		// Do not emit source data, secret refs or user membership.
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"projects": len(plan.Projects), "services": len(plan.Services), "environments": len(plan.Environments), "aliases": plan.Aliases, "stagedNamespace": namespace})
	}}
	inventory.Flags().BoolVar(&report, "inventory", false, "Report source mappings and configuration counts without staging or revealing values")
	inventory.Flags().StringVar(&namespace, "stage-namespace", "", "Write native records to this existing restricted namespace without switching writers")
	inventory.Flags().StringToStringVar(&projectSlugs, "project-slug", nil, "Explicit mapping from stable Project ID to collision-free slug")
	inventory.MarkFlagsMutuallyExclusive("inventory", "stage-namespace")
	projects.AddCommand(inventory)
	registerProductCatalogCommands(projects, services)
	registerDeliveryCommands(projects)
	var selected []string
	var base string
	plan := &cobra.Command{Use: "plan CANDIDATE.json", Short: "Preview release composition without deploying", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var candidate product.ProjectRelease
		if err := readProductJSON(args[0], &candidate); err != nil {
			return err
		}
		var prior *product.ProjectRelease
		if base != "" {
			prior = &product.ProjectRelease{}
			if err := readProductJSON(base, prior); err != nil {
				return err
			}
		}
		result, err := product.PlanRelease(prior, candidate, selected)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
	}}
	plan.Flags().StringSliceVar(&selected, "service", nil, "Stable Service IDs to select, default all")
	plan.Flags().StringVar(&base, "base", "", "Destination Project Release, omit for initial deployment")
	projects.AddCommand(plan)
	projects.AddCommand(&cobra.Command{Use: "release PROJECT_ID SERVICE_RELEASE.json...", Short: "Compose a Project Release from immutable Service Releases", Args: cobra.MinimumNArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		list := make([]product.ServiceRelease, len(args)-1)
		for i, path := range args[1:] {
			if err := readProductJSON(path, &list[i]); err != nil {
				return err
			}
		}
		release, err := product.NewProjectRelease(args[0], list)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(release)
	}})
	services.AddCommand(&cobra.Command{Use: "release PROJECT_ID SERVICE_ID IMAGE@DIGEST CHART@DIGEST CONFIG_DIGEST", Short: "Create an immutable Service Release document", Args: cobra.ExactArgs(5), RunE: func(cmd *cobra.Command, args []string) error {
		release, err := product.NewServiceRelease(args[0], args[1], args[2], args[3], args[4])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(release)
	}})
}
func readProductJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("invalid release %s: %w", path, err)
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing release data")
	}
	return nil
}

// The CLI is an operator client using the selected Kubernetes credentials.
// Source scope remains explicit until native authority is switched.
func registerProductCatalogCommands(projects, services *cobra.Command) {
	projects.AddCommand(&cobra.Command{Use: "list SOURCE_SCOPE", Short: "List Projects in the source inventory", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		catalog, err := loadProductCatalog(cmd, args[0])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"projects": catalog})
	}})
	projects.AddCommand(&cobra.Command{Use: "get SOURCE_SCOPE PROJECT", Short: "Get a Project by stable ID or slug", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		catalog, err := loadProductCatalog(cmd, args[0])
		if err != nil {
			return err
		}
		project, err := product.FindProject(catalog, args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(project)
	}})
	services.AddCommand(&cobra.Command{Use: "list SOURCE_SCOPE PROJECT", Short: "List Services in a Project", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		catalog, err := loadProductCatalog(cmd, args[0])
		if err != nil {
			return err
		}
		project, err := product.FindProject(catalog, args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"services": project.Services})
	}})
	services.AddCommand(&cobra.Command{Use: "get SOURCE_SCOPE PROJECT SERVICE", Short: "Get a Service by stable ID or slug", Args: cobra.ExactArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		catalog, err := loadProductCatalog(cmd, args[0])
		if err != nil {
			return err
		}
		project, err := product.FindProject(catalog, args[1])
		if err != nil {
			return err
		}
		service, err := product.FindService(project, args[2])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(service)
	}})
}
func loadProductCatalog(cmd *cobra.Command, scope string) ([]product.CatalogProject, error) {
	cfg, _ := cmd.Root().PersistentFlags().GetString("kubeconfig")
	cluster, _ := cmd.Root().PersistentFlags().GetString("context")
	client, err := k8s.NewClientset(cfg, cluster)
	if err != nil {
		return nil, err
	}
	input, err := product.LoadLegacyScopeCatalog(cmd.Context(), client, scope)
	if err != nil {
		return nil, err
	}
	plan, err := product.PlanLegacyImport(input)
	if err != nil {
		return nil, err
	}
	return product.Catalog(plan), nil
}
