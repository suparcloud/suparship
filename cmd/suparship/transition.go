package main

import (
	"encoding/json"
	"errors"

	"github.com/spf13/cobra"
	"github.com/suparcloud/suparship/internal/k8s"
	"github.com/suparcloud/suparship/internal/kube"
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
		store := kube.NewK8sAppStore(client)
		review, err := store.ReviewTransition(ctx, cluster, scope, name)
		if err != nil {
			return err
		}
		if action != "plan" {
			if reviewed != review.Review {
				return errors.New("run plan again and supply its current --review digest")
			}
			if len(review.Blockers) > 0 && action != "rollback" {
				return errors.New("resolve plan blockers first")
			}
			updated, err := store.Transition(ctx, scope, name, action, review.State.Revision, review.Dependencies)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(updated)
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(review.Output)
	}}
	cmd.Flags().StringVar(&reviewed, "review", "", "Digest from the reviewed plan")
	return cmd
}
