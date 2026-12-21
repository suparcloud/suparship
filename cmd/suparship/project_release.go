package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/k8s"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/projectrelease"
	"github.com/suparcloud/suparship/internal/releaseops"
	"gopkg.in/yaml.v3"
)

func readReleaseFile(name string, value any) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err = d.Decode(value); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func init() {
	release := &cobra.Command{Use: "project-release", Aliases: []string{"release"}, Short: "Compose and operate an approved project release"}
	var selected []string
	compose := &cobra.Command{Use: "compose OWNER.json CURRENT.json CANDIDATE.json", Short: "Write an immutable release manifest to stdout", Args: cobra.ExactArgs(3), RunE: func(c *cobra.Command, args []string) error {
		var owner projectrelease.Ownership
		var base, next projectrelease.Snapshot
		for i, dst := range []any{&owner, &base, &next} {
			if err := readReleaseFile(args[i], dst); err != nil {
				return err
			}
		}
		if owner.Project != base.Project || len(owner.Destination.Bindings) != len(base.Services) {
			return errors.New("baseline and owner differ")
		}
		for id := range base.Services {
			if len(owner.Destination.Bindings[id]) == 0 {
				return fmt.Errorf("missing binding for %s", id)
			}
		}
		change, err := owner.Destination.Plan(base, next, selected)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.ErrOrStderr(), "Release %s, changed services %v\n", change.ID, change.Changed)
		enc := json.NewEncoder(c.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(change.Release)
	}}
	compose.Flags().StringSliceVar(&selected, "service", nil, "select service ID (repeatable, default all)")
	render := &cobra.Command{Use: "render PIPELINE.json", Short: "Render the Kargo Warehouse and Stage", Args: cobra.ExactArgs(1), RunE: func(c *cobra.Command, args []string) error {
		var spec gitops.ProjectReleasePipeline
		if err := readReleaseFile(args[0], &spec); err != nil {
			return err
		}
		w, s, err := gitops.BuildProjectReleasePipeline(spec)
		if err != nil {
			return err
		}
		out := yaml.NewEncoder(c.OutOrStdout())
		if err = out.Encode(w); err != nil {
			return err
		}
		if err = out.Encode(s); err != nil {
			return err
		}
		return out.Close()
	}}
	var address, cert, key, tokenFile, approvals string
	var automatic bool
	runner := &cobra.Command{Use: "runner", Short: "Serve the authenticated Kargo publication callback over TLS", Args: cobra.NoArgs, RunE: func(c *cobra.Command, _ []string) error {
		raw, err := os.ReadFile(tokenFile)
		if err != nil {
			return err
		}
		token := strings.TrimSpace(string(raw))
		if len(token) < 32 {
			return errors.New("runner token must be at least 32 bytes")
		}
		if _, err = os.ReadDir(approvals); err != nil {
			return err
		}
		config, _ := c.Root().PersistentFlags().GetString("kubeconfig")
		name, _ := c.Root().PersistentFlags().GetString("context")
		dyn, err := k8s.NewDynamicClient(config, name, k8s.WithRateLimit(50, 100))
		if err != nil {
			return err
		}
		if automatic {
			go releaseops.RunApproved(c.Context(), dyn, approvals)
		}
		srv := &http.Server{Addr: address, Handler: releaseops.Handler(dyn, approvals, token), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 100 * time.Second, IdleTimeout: 30 * time.Second}
		done := make(chan struct{})
		go func() {
			defer close(done)
			<-c.Context().Done()
			ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
		}()
		err = srv.ListenAndServeTLS(cert, key)
		if errors.Is(err, http.ErrServerClosed) {
			<-done
			return nil
		}
		return err
	}}
	runner.Flags().BoolVar(&automatic, "auto-submit", false, "reconcile active operations explicitly authorized for automatic submission")
	runner.Flags().StringVar(&address, "listen", ":8443", "HTTPS listen address")
	runner.Flags().StringVar(&cert, "tls-cert", "", "TLS certificate chain")
	runner.Flags().StringVar(&key, "tls-key", "", "TLS private key")
	runner.Flags().StringVar(&tokenFile, "token-file", "", "file containing the Kargo bearer secret")
	runner.Flags().StringVar(&approvals, "approvals", "", "trusted read-only operation approval directory")
	for _, f := range []string{"tls-cert", "tls-key", "token-file", "approvals"} {
		_ = runner.MarkFlagRequired(f)
	}
	var baseCommit, operation string
	var record bool
	var subset []string
	prepare := &cobra.Command{Use: "prepare OWNER.json CANDIDATE.json", Short: "Plan against an adopted Git base and optionally record the immutable release", Args: cobra.ExactArgs(2), RunE: func(c *cobra.Command, args []string) error {
		var owner projectrelease.Ownership
		var candidate projectrelease.Snapshot
		if err := readReleaseFile(args[0], &owner); err != nil {
			return err
		}
		if err := readReleaseFile(args[1], &candidate); err != nil {
			return err
		}
		q, change, err := projectrelease.Prepare(c.Context(), owner, baseCommit, operation, candidate, subset, record)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(c.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"request": q, "change": change})
	}}
	prepare.Flags().StringVar(&baseCommit, "base", "", "reviewed deployment commit SHA")
	prepare.Flags().StringVar(&operation, "operation", "", "unique operation ID")
	prepare.Flags().BoolVar(&record, "record", false, "push only the manifest to the existing protected release branch")
	prepare.Flags().StringSliceVar(&subset, "service", nil, "service ID to promote (repeatable, default all)")
	for _, flag := range []string{"base", "operation"} {
		_ = prepare.MarkFlagRequired(flag)
	}
	var approvalDir string
	submit := &cobra.Command{Use: "submit PROJECT OPERATION", Short: "Submit an approved operation with operator Kargo credentials", Args: cobra.ExactArgs(2), RunE: func(c *cobra.Command, args []string) error {
		config, _ := c.Root().PersistentFlags().GetString("kubeconfig")
		name, _ := c.Root().PersistentFlags().GetString("context")
		if name == "" {
			return errors.New("set an explicit target --context")
		}
		client, err := k8s.NewDynamicClient(config, name, k8s.WithRateLimit(50, 100))
		if err != nil {
			return err
		}
		promotion, err := releaseops.Submit(c.Context(), client, approvalDir, args[0], args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(c.OutOrStdout()).Encode(map[string]string{"promotion": promotion})
	}}
	submit.Flags().StringVar(&approvalDir, "approvals", "", "same approved documents mounted by the runner")
	_ = submit.MarkFlagRequired("approvals")
	status := &cobra.Command{Use: "status PROJECT OPERATION", Short: "Inspect the durable runner binding and live Kargo Promotion for a workspace or CLI operation", Args: cobra.ExactArgs(2), RunE: func(c *cobra.Command, args []string) error {
		config, _ := c.Root().PersistentFlags().GetString("kubeconfig")
		name, _ := c.Root().PersistentFlags().GetString("context")
		client, err := k8s.NewDynamicClient(config, name)
		if err != nil {
			return err
		}
		entries, err := kube.NewKargoStore(client).ReleaseOperation(c.Context(), args[0], args[1])
		if err != nil {
			return err
		}
		if len(entries) != 1 || args[1] == "" {
			return errors.New("expected one submitted operation; check project, operation ID and runner eligibility")
		}
		entry := entries[0]
		b := entry.Binding
		return json.NewEncoder(c.OutOrStdout()).Encode(map[string]any{"project": b.Project, "operation": b.OperationID, "promotion": b.Promotion, "stage": b.Stage, "phase": entry.Phase, "freight": b.Freight, "revision": b.ReleaseCommit, "releaseId": b.ReleaseID, "rollback": b.Rollback, "services": b.Selected})
	}}
	release.AddCommand(prepare, submit, status)
	release.AddCommand(compose, render, runner)
	rootCmd.AddCommand(release)
}
