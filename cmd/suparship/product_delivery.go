package main

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/spf13/cobra"
	"github.com/suparcloud/suparship/internal/k8s"
	"github.com/suparcloud/suparship/internal/product"
)

// The operator needs access to the trusted record namespace. These commands
// never move Git refs or accept inline verification records.
func registerDeliveryCommands(projects *cobra.Command) {
	delivery := &cobra.Command{Use: "delivery", Short: "Review production deliveries and prepare compensating releases"}
	projects.AddCommand(delivery)
	delivery.AddCommand(&cobra.Command{Use: "review REQUEST.json", Short: "Show the exact release plan and digest for review", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		var r product.DeliveryRequest
		if err := readProductJSON(args[0], &r); err != nil {
			return err
		}
		digest, err := r.RequestDigest()
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"request": r, "digest": digest})
	}})
	delivery.AddCommand(&cobra.Command{Use: "rollback-plan REQUEST.json CURRENT.json", Short: "Plan a rollback of all affected targets, subject to a fresh approval", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		var r product.DeliveryRequest
		var current product.ProjectRelease
		if err := readProductJSON(args[0], &r); err != nil {
			return err
		}
		if err := readProductJSON(args[1], &current); err != nil {
			return err
		}
		plan, err := product.PlanRollback(r, current)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"plan": plan, "targets": r.Targets, "selected": r.Plan.Changed, "requiresApproval": true})
	}})
	var namespace string
	delivery.PersistentFlags().StringVar(&namespace, "records-namespace", "", "Trusted delivery record namespace")
	var ttl time.Duration
	approve := &cobra.Command{Use: "approve REQUEST.json REVIEWED_DIGEST", Short: "Record a time-limited operator approval using Kubernetes RBAC", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		var r product.DeliveryRequest
		if err := readProductJSON(args[0], &r); err != nil {
			return err
		}
		digest, err := r.RequestDigest()
		if err != nil {
			return err
		}
		if digest != args[1] || ttl <= 0 || ttl > 24*time.Hour || namespace == "" {
			return errors.New("require matching reviewed digest, records namespace and TTL up to 24 hours")
		}
		cfg, _ := cmd.Root().PersistentFlags().GetString("kubeconfig")
		cluster, _ := cmd.Root().PersistentFlags().GetString("context")
		client, err := k8s.NewDynamicClient(cfg, cluster)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		approval, err := product.StoreDeliveryApproval(cmd.Context(), product.NewConfigMapStore(client, namespace), r, now.Add(ttl), now)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(approval)
	}}
	approve.Flags().DurationVar(&ttl, "ttl", 30*time.Minute, "Approval lifetime")
	delivery.AddCommand(approve)
	delivery.AddCommand(&cobra.Command{Use: "check REQUEST.json RELEASES.json APPROVAL_ID EVIDENCE_ID...", Short: "Recheck every upstream cluster against live Kargo and stored approval", Args: cobra.MinimumNArgs(4), RunE: func(cmd *cobra.Command, args []string) error {
		if namespace == "" {
			return errors.New("records namespace required")
		}
		var r product.DeliveryRequest
		var releases []product.ServiceRelease
		if err := readProductJSON(args[0], &r); err != nil {
			return err
		}
		if err := readProductJSON(args[1], &releases); err != nil {
			return err
		}
		cfg, _ := cmd.Root().PersistentFlags().GetString("kubeconfig")
		cluster, _ := cmd.Root().PersistentFlags().GetString("context")
		client, err := k8s.NewDynamicClient(cfg, cluster)
		if err != nil {
			return err
		}
		if err = product.ValidateDeliveryEvidence(cmd.Context(), client, product.NewConfigMapStore(client, namespace), r, releases, args[3:], args[2], time.Now()); err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(r.Plan)
	}})
}
