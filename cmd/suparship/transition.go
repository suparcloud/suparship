package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spf13/cobra"
	"github.com/suparcloud/suparship/internal/k8s"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/product"
)

func transitionCommand() *cobra.Command {
	var reviewed string
	cmd := &cobra.Command{Use: "transition SCOPE APP plan|stage|activate|rollback", Short: "Transfer configuration ownership while retaining Classic read compatibility", Args: cobra.ExactArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		flags := cmd.Root().PersistentFlags()
		cfg, _ := flags.GetString("kubeconfig")
		cluster, _ := flags.GetString("context")
		if cluster == "" {
			return errors.New("specify --context explicitly")
		}
		client, err := k8s.NewClientset(cfg, cluster)
		if err != nil {
			return err
		}
		scope, name, action := args[0], args[1], args[2]
		input, err := product.LoadLegacyScope(ctx, client, scope)
		if err != nil {
			return err
		}
		plan, err := product.PlanLegacyImport(input)
		if err != nil {
			return err
		}
		store := kube.NewK8sAppStore(client)
		sourceKey := "suparship-app-" + scope + "-" + name
		versions := map[string]string{}
		for key, v := range input.InputVersions {
			if key != sourceKey {
				versions[key] = v
			}
		}
		snapshot, err := json.Marshal(versions)
		if err != nil {
			return err
		}
		dependencies := fmt.Sprintf("%x", sha256.Sum256(snapshot))
		state, err := store.Transition(ctx, scope, name, "plan", "", dependencies)
		if err != nil {
			return err
		}
		inv := plan.Inventory(input)
		var row *product.ProjectInventory
		for i := range inv.Projects {
			if inv.Projects[i].ID == state.Project {
				row = &inv.Projects[i]
			}
		}
		if row == nil {
			return errors.New("missing source project")
		}
		proof := plan.CompareAccess(input, scope, state.Project)
		blockers := []string{}
		if proof.Differences > 0 {
			blockers = append(blockers, "access or token scope mismatch")
		}
		if state.Publication != "" {
			blockers = append(blockers, "publication in progress")
		}
		if state.DependencyDrift {
			blockers = append(blockers, "dependencies changed since stage")
		}

		if row.DirectDelivery {
			blockers = append(blockers, "direct delivery needs separate verification")
		}
		if len(row.Environments) == 0 {
			blockers = append(blockers, "no registered environments")
		}
		ids := map[string]bool{}
		for _, id := range state.Services {
			ids[id] = true
		}
		for _, svc := range row.Services {
			if !ids[svc.ID] {
				blockers = append(blockers, "service identity mismatch")
			}
		}
		if len(row.Services) != len(state.Services) {
			blockers = append(blockers, "service count mismatch")
		}
		if input.InputVersions["suparship-app-"+scope+"-"+name] != state.Revision {
			return errors.New("source changed during planning")
		}
		raw, err := json.Marshal([]any{cluster, state, input.InputVersions})
		if err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		if action != "plan" {
			if reviewed != digest {
				return errors.New("run plan again and supply its current --review digest")
			}
			if len(blockers) > 0 && action != "rollback" {
				return errors.New("resolve plan blockers first")
			}
			updated, err := store.Transition(ctx, scope, name, action, state.Revision, dependencies)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(updated)
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"access": proof, "state": state, "review": digest, "inventory": row, "blockers": blockers, "scopeBindings": inv.AccessBindings, "scopeTokens": inv.TokenScopes, "scopeStacks": inv.Stacks, "sourceCount": len(input.InputVersions)})
	}}
	cmd.Flags().StringVar(&reviewed, "review", "", "Digest from the reviewed plan")
	return cmd
}
