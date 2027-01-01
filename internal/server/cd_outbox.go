package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const cdOutboxConfigMap = "suparship-cd-notifications"
const cdOutboxLimit = 128

// Allow ArgoCD to reconcile manifests and workloads before escalating.
const cdDeploymentGracePeriod = 10 * time.Minute

type cdObservation struct {
	LastHealthyPreview string `json:",omitempty"`
	LastHealthyFreight string `json:",omitempty"`
	Promotion          string
	ContextID          string
	Actor              string
	State              string
	Failed             bool
	UnhealthySince     time.Time
	Release            string
	FailureNotified    bool
	FailureQueued      bool
}

type cdOutboxEntry struct {
	SlackThreadKey, SlackReplyTS       string
	SlackThread                        *slackThread
	SlackAlertSent                     bool
	Successor                          *cdOutboxEntry
	ID, Project, App, Key              string
	Event                              cdNotification
	CreatedAt, NextAttempt, LeaseUntil time.Time
	Lease                              string
	Attempts                           int
	Failed                             bool
	LastError                          string
	SlackDelivered, GitHubDelivered    bool
}

type cdOutbox struct {
	Actors        map[string]deploymentActor
	SlackThreads  map[string]slackThread
	Configuration map[string]configRollout
	Observed      map[string]cdObservation
	Pending       map[string]cdOutboxEntry
	SlackNext     map[string]time.Time
}

func newCDOutbox() *cdOutbox {
	return &cdOutbox{Actors: map[string]deploymentActor{}, SlackThreads: map[string]slackThread{}, Configuration: map[string]configRollout{}, Observed: map[string]cdObservation{}, Pending: map[string]cdOutboxEntry{}, SlackNext: map[string]time.Time{}}
}

func decodeCDOutbox(cm *corev1.ConfigMap) (*cdOutbox, error) {
	state := newCDOutbox()
	if cm != nil && cm.Data["state.json"] != "" {
		if err := json.Unmarshal([]byte(cm.Data["state.json"]), state); err != nil {
			return nil, fmt.Errorf("invalid notification state")
		}
	}
	if state.Actors == nil {
		state.Actors = map[string]deploymentActor{}
	}
	if state.SlackThreads == nil {
		state.SlackThreads = map[string]slackThread{}
	}
	if state.Configuration == nil {
		state.Configuration = map[string]configRollout{}
	}
	if state.Observed == nil {
		state.Observed = map[string]cdObservation{}
	}
	if state.Pending == nil {
		state.Pending = map[string]cdOutboxEntry{}
	}
	if state.SlackNext == nil {
		state.SlackNext = map[string]time.Time{}
	}
	return state, nil
}

func loadCDOutbox(ctx context.Context, client kubernetes.Interface) (*cdOutbox, error) {
	if client == nil {
		return newCDOutbox(), nil
	}
	cm, err := client.CoreV1().ConfigMaps(integrationNamespace).Get(ctx, cdOutboxConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return newCDOutbox(), nil
	}
	if err != nil {
		return nil, err
	}
	return decodeCDOutbox(cm)
}

// The observation and pending event are committed atomically. Resource-version
// retries protect against both API requests and other server replicas.
func mutateCDOutbox(ctx context.Context, client kubernetes.Interface, mutate func(*cdOutbox) bool) error {
	if client == nil {
		return nil
	}
	return retry.OnError(retry.DefaultRetry, func(err error) bool { return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) }, func() error {
		cms := client.CoreV1().ConfigMaps(integrationNamespace)
		cm, err := cms.Get(ctx, cdOutboxConfigMap, metav1.GetOptions{})
		create := apierrors.IsNotFound(err)
		if err != nil && !create {
			return err
		}
		if create {
			cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: cdOutboxConfigMap, Namespace: integrationNamespace}}
		}
		state, err := decodeCDOutbox(cm)
		if err != nil {
			return err
		}
		if !mutate(state) {
			return nil
		}
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if len(data) > 900000 {
			return fmt.Errorf("notification state capacity exceeded")
		}
		cm.Data = map[string]string{"state.json": string(data)}
		if create {
			_, err = cms.Create(ctx, cm, metav1.CreateOptions{})
		} else {
			_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
		}
		return err
	})
}

func notificationKey(app *domain.App, event cdNotification) string {
	if event.Kind == "preview-warning" {
		return app.ProjectName + "/" + app.Name + "/warning/" + event.Environment
	}
	kind := "stage"
	if event.PullRequest > 0 || strings.HasPrefix(event.Kind, "preview") {
		kind = "preview"
		if event.PreviewCreatedAt != nil {
			return app.ProjectName + "/" + app.Name + "/preview/" + event.Environment + "/" + event.PreviewCreatedAt.UTC().Format(time.RFC3339Nano)
		}
	}
	return app.ProjectName + "/" + app.Name + "/" + kind + "/" + event.Environment
}

func queueCD(state *cdOutbox, key string, app *domain.App, event cdNotification) bool {
	if _, exists := state.Pending[key]; !exists && len(state.Pending) >= cdOutboxLimit {
		return false
	}
	// Removal needs its own channel post, independent of the deployment thread.
	if event.Kind == "preview-deleted" {
		event.ContextID = "removal/" + string(uuid.NewUUID())
	} else if event.ContextID == "" {
		event.ContextID = state.Observed[key].ContextID
		if event.ContextID == "" {
			event.ContextID = "deployment/" + string(uuid.NewUUID())
		}
	}
	if event.Timeline != nil {
		now := time.Now().UTC()
		event.ObservedAt = &now
	}
	entry := cdOutboxEntry{ID: string(uuid.NewUUID()), Project: app.ProjectName, App: app.Name, Key: key, Event: event, CreatedAt: time.Now()}
	if current, ok := state.Pending[key]; ok && current.LeaseUntil.After(time.Now()) {
		current.Successor = &entry
		state.Pending[key] = current
	} else {
		state.Pending[key] = entry
	}
	return true
}

func (ah *appHandler) enqueueCD(ctx context.Context, app *domain.App, event cdNotification) error {
	org, err := ah.orgProvider.GetOrg(ctx)
	if err != nil {
		return fmt.Errorf("load notification settings")
	}
	if org == nil || (!shouldNotifySlack(org.Integrations.Slack, event) && !(org.Integrations.GitHub.Enabled && event.PullRequest > 0)) {
		return nil
	}
	queued := false
	err = mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		queued = queueCD(state, notificationKey(app, event), app, event)
		return queued
	})
	if err == nil && !queued {
		return fmt.Errorf("notification queue capacity exceeded")
	}
	return err
}

type cdLiveObservation struct {
	kargoStage                      bool
	app                             *domain.App
	key, state, release             string
	promotion                       string
	event                           cdNotification
	failed, healthy, terminal, idle bool
	successEnabled                  bool
	configurationRollout            bool
	alertDelay                      time.Duration
}

func applyCDObservation(state *cdOutbox, observation cdLiveObservation) bool {
	return applyCDObservationAt(state, observation, time.Now())
}

func applyCDObservationAt(state *cdOutbox, observation cdLiveObservation, now time.Time) bool {
	alertDelay := observation.alertDelay
	if alertDelay <= 0 {
		alertDelay = cdDeploymentGracePeriod
	}
	previous, exists := state.Observed[observation.key]
	next := previous
	next.State = observation.state
	next.Failed = observation.failed
	// A newly observed release gets its own grace period. Changes to health or
	// issue text within one rollout must not keep restarting the clock.
	newRelease := observation.release != "" && previous.Release != "" && observation.release != previous.Release
	newPromotion := observation.promotion != "" && observation.promotion != previous.Promotion
	next.Promotion = observation.promotion
	if next.ContextID == "" || newRelease || newPromotion || (observation.failed && !previous.Failed && !previous.FailureNotified && exists) {
		next.ContextID = "deployment/" + string(uuid.NewUUID())
		next.Actor = ""
	}
	if observation.release != "" {
		next.Release = observation.release
	}
	if newRelease {
		next.FailureQueued = false
		next.UnhealthySince = time.Time{}
	}
	if observation.idle {
		// An idle stage has no deployment to recover. Start the next run independently.
		next.FailureNotified = false
	}
	if observation.healthy || observation.idle {
		next.FailureQueued = false
		next.UnhealthySince = time.Time{}
	} else if observation.failed && next.UnhealthySince.IsZero() {
		next.UnhealthySince = now
	}
	if !exists && len(state.Observed) >= 2048 {
		return false
	}
	identity := "release/" + observation.release
	if observation.promotion != "" {
		identity = "promotion/" + observation.promotion
	}
	if actor, ok := state.Actors[observation.key+"/"+identity]; ok && now.Sub(actor.At) < 30*24*time.Hour {
		next.Actor = actor.Name
	}
	// A stage can briefly lose readiness during reconciliation. Only a new
	// healthy Freight merits a success. Delivered failures recover independently.
	successChanged := previous.State != observation.state
	if observation.event.Kind == "preview-status" && observation.healthy {
		// A readiness dip or refreshed LastDeployed timestamp isn't a new attempt.
		// Legacy leases lack an attempt timestamp, so use the release within the lease.
		attempt := "release/" + observation.release
		if t := observation.event.Timeline; t != nil {
			attempt = "request/" + t.RequestedAt.UTC().Format(time.RFC3339Nano)
		}
		successChanged = attempt != previous.LastHealthyPreview
		if previous.LastHealthyPreview == "" && strings.HasPrefix(previous.State, domain.StatusHealthy+"/") && previous.Release == observation.release && observation.event.Timeline == nil {
			successChanged = false
		}
		next.LastHealthyPreview = attempt
	}
	if observation.kargoStage {
		// Seed pre-upgrade records even if the first poll catches a transient dip.
		if next.LastHealthyFreight == "" && previous.Release != "" && previous.State == "Steady/Healthy/"+previous.Release+"/false" {
			next.LastHealthyFreight = previous.Release
		}
		successChanged = observation.release != "" && observation.release != next.LastHealthyFreight
		if observation.healthy && observation.release != "" {
			next.LastHealthyFreight = observation.release
		}
	}
	changed := !exists || previous != next
	// A retry for an older release must not break the new rollout's grace
	// period. In-flight sends retain their lease; already delivered alerts
	// retain their recovery latch.
	if newRelease {
		if pending, ok := state.Pending[observation.key]; ok && pending.Event.Kind == "failure" && !pending.SlackAlertSent && !pending.LeaseUntil.After(now) {
			delete(state.Pending, observation.key)
			changed = true
		}
	}
	event := observation.event
	if pending, ok := state.Pending[observation.key]; ok && (pending.Event.Kind == "preview-deleted" || pending.Successor != nil && pending.Successor.Event.Kind == "preview-deleted") {
		return false
	}
	event.Actor = next.Actor
	event.ContextID = next.ContextID
	shouldQueue := false
	// Configuration tracking owns Slack health messages for the same runtime
	// release, but must not block preview comments or recovery of earlier alerts.
	suppressSlack := observation.configurationRollout && !newRelease && !observation.terminal && !previous.FailureNotified
	if !suppressSlack && observation.failed && (observation.terminal || (!next.UnhealthySince.IsZero() && now.Sub(next.UnhealthySince) >= alertDelay)) {
		// A stable failure alerts once. Retry is owned by its persisted outbox entry.
		if !next.FailureQueued && !previous.FailureNotified && !pendingFailure(state.Pending[observation.key]) {
			event.Kind = "failure"
			if observation.terminal {
				event.Message = "Deployment failed. " + event.Message
			} else {
				if event.SlackDetail != "" {
					event.SlackDetail = fmt.Sprintf("Waiting %dm · %s", int(now.Sub(next.UnhealthySince)/time.Minute), event.SlackDetail)
				}
				event.Message = fmt.Sprintf("Deployment has not become healthy for %d minutes. %s", int(now.Sub(next.UnhealthySince)/time.Minute), event.Message)
			}
			shouldQueue = true
		}
	} else if observation.healthy && previous.FailureNotified {
		event.Kind = "recovery"
		if previous.ContextID != "" {
			event.ContextID = previous.ContextID
			event.Actor = previous.Actor
		}
		event.Message = "Deployment recovered. " + event.Message
		shouldQueue = true
		next.FailureNotified = false
	} else if (exists || event.Timeline != nil && event.Timeline.ReadyAt != nil) && successChanged && observation.healthy && observation.successEnabled && !suppressSlack {
		event.Kind = "success"
		shouldQueue = true
	} else if (!exists || previous.State != observation.state) && event.PullRequest > 0 && !pendingFailure(state.Pending[observation.key]) {
		event.Kind = "preview-status"
		shouldQueue = true
	}
	if observation.healthy || observation.idle {
		if pending, ok := state.Pending[observation.key]; ok && pending.Event.Kind == "failure" && pending.LeaseUntil.Before(now) {
			delete(state.Pending, observation.key)
			changed = true
		}
	}
	if shouldQueue {
		if !queueCD(state, observation.key, observation.app, event) {
			return false
		} // don't advance observation: retry next scan
		if event.Kind == "failure" {
			next.FailureQueued = true
		}
		changed = true
	}
	state.Observed[observation.key] = next
	return changed
}

func pendingFailure(entry cdOutboxEntry) bool {
	return entry.Event.Kind == "failure" || (entry.Successor != nil && entry.Successor.Event.Kind == "failure")
}

func (ah *appHandler) runCDNotificationsOnce(ctx context.Context) {
	if ah.orgProvider == nil || ah.kubeClient == nil || ah.projectStore == nil {
		return
	}
	org, err := ah.orgProvider.GetOrg(ctx)
	if err != nil || org == nil {
		return
	}
	notify := org.Integrations.Slack.Enabled || org.Integrations.GitHub.Enabled
	var configurationActive map[string]configRollout
	if notify {
		configurationActive = ah.observeConfigurationRollouts(ctx, org)
	}
	projects, err := ah.projectStore.List(ctx)
	if err != nil {
		ah.flushCDOutbox(ctx)
		return
	}
	var observations []cdLiveObservation
	seen := map[string]bool{}
	complete := map[string]bool{}
	presentApps := map[string]bool{}
	completeProjects := map[string]bool{}
	knownProjects := map[string]bool{}
	for _, project := range projects {
		knownProjects[project.Metadata.Name] = true
	}
	for _, project := range projects {
		apps, err := ah.appStore.ListApps(ctx, project.Metadata.Name)
		if err != nil {
			continue
		}
		completeProjects[project.Metadata.Name] = true
		for _, app := range apps {
			if ctx.Err() != nil {
				return
			}
			appPrefix := app.ProjectName + "/" + app.Name + "/"
			presentApps[appPrefix] = true
			if ah.kargoPipelineReader != nil && org.Integrations.Slack.Enabled && !app.Spec.IsDirect() {
				stages, err := ah.kargoPipelineReader.ListAppStageStatuses(ctx, app.ProjectName, app.Name)
				if err == nil {
					complete[appPrefix+"stage/"] = true
					for _, stage := range stages {
						observation := stageCDObservation(app, stage)
						seen[observation.key] = true
						observations = append(observations, observation)
					}
				}
			}
			if ah.runtimeProvider == nil && ah.clusterPool == nil {
				continue
			}
			envs, err := ah.appStore.ListAppEnvironments(ctx, app.ProjectName, app.Name)
			if err != nil {
				continue
			}
			complete[appPrefix+"preview/"] = true
			if app.Spec.IsDirect() {
				complete[appPrefix+"stage/"] = true
			}
			for _, stored := range envs {
				if stored.EnvType != domain.AppEnvPreview && !app.Spec.IsDirect() {
					continue
				}
				env := *stored
				t := previewTimeline(&env)
				if !notify && (t == nil || t.PublishedAt == nil || t.ReadyAt != nil) {
					continue
				}
				key := notificationKey(app, cdNotification{Kind: "preview-status", Environment: env.EnvName, PreviewCreatedAt: previewCreatedAt(&env)})
				if t != nil {
					seen[key] = true
					if t.PublishedAt == nil {
						continue
					}
				}
				ah.enrichEnvBounded(ctx, app.Name, &env)
				if t != nil {
					if err := ah.observePreviewTimeline(ctx, app, &env); err != nil {
						slog.Warn("preview observation skipped", "preview", env.EnvName, "error", err)
						continue
					}
				}
				if !notify {
					continue
				}
				observation := runtimeCDObservation(app, &env)
				rollout, active := configurationActive[configRolloutKey(app.ProjectName, app.Name, env.EnvName)]
				observation.configurationRollout = active && rollout.Release == observation.release
				seen[observation.key] = true
				observations = append(observations, observation)
			}
		}
	}
	if !notify {
		return
	}
	if err := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		changed := false
		// Prune only beneath successfully enumerated projects/apps/environments.
		// A temporary read failure must retain failure/recovery history.
		for key := range state.Observed {
			parts := strings.SplitN(key, "/", 4)
			if len(parts) != 4 {
				continue
			}
			prefix := parts[0] + "/" + parts[1] + "/"
			removedApp := !knownProjects[parts[0]] || (completeProjects[parts[0]] && !presentApps[prefix])
			removedEnv := complete[prefix+parts[2]+"/"] && !seen[key]
			if removedApp || removedEnv {
				delete(state.Observed, key)
				changed = true
				if entry, ok := state.Pending[key]; ok && entry.Event.Kind != "preview-deleted" && !entry.LeaseUntil.After(time.Now()) {
					delete(state.Pending, key)
				}
			}
		}
		for key, rollout := range state.Configuration {
			prefix := rollout.Project + "/" + rollout.App + "/"
			if !knownProjects[rollout.Project] || (completeProjects[rollout.Project] && !presentApps[prefix]) {
				clearConfigurationRollout(state, key, time.Now())
				changed = true
			}
		}
		for channel, next := range state.SlackNext {
			if next.Before(time.Now()) {
				delete(state.SlackNext, channel)
				changed = true
			}
		}
		for _, observation := range observations {
			observation.successEnabled = org.Integrations.Slack.NotifyOnSuccess
			observation.alertDelay = deploymentAlertDelay(observation.app, org.Integrations.Slack)
			if applyCDObservation(state, observation) {
				changed = true
			}
		}
		return changed
	}); err != nil {
		slog.Warn("CD notification observations could not be saved")
	}
	ah.flushCDOutbox(ctx)
}

// Claims are persisted before provider calls, preventing concurrent replicas
// from sending the same entry. A crash releases the claim after 45 seconds.
func (ah *appHandler) claimCDEntry(ctx context.Context) (*cdOutboxEntry, error) {
	var claimed *cdOutboxEntry
	err := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		claimed = nil
		now := time.Now()
		var keys []string
		for key, e := range state.Pending {
			if !e.Failed && !e.NextAttempt.After(now) && !e.LeaseUntil.After(now) {
				keys = append(keys, key)
			}
		}
		sort.Slice(keys, func(i, j int) bool { return state.Pending[keys[i]].CreatedAt.Before(state.Pending[keys[j]].CreatedAt) })
		if len(keys) == 0 {
			return false
		}
		entry := state.Pending[keys[0]]
		if entry.Successor != nil {
			entry = *entry.Successor
		}
		entry.Lease = string(uuid.NewUUID())
		entry.LeaseUntil = now.Add(45 * time.Second)
		state.Pending[entry.Key] = entry
		claimed = &entry
		return true
	})
	return claimed, err
}

func (ah *appHandler) flushCDOutbox(ctx context.Context) {
	if !ah.cdNotifications.pumpMu.TryLock() {
		return
	}
	defer ah.cdNotifications.pumpMu.Unlock()
	for i := 0; i < 4; i++ {
		entry, err := ah.claimCDEntry(ctx)
		if err != nil || entry == nil {
			return
		}
		ah.deliverCDEntry(ctx, *entry)
	}
}

func (ah *appHandler) deliverCDEntry(ctx context.Context, entry cdOutboxEntry) {
	deliveryCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	org, err := ah.orgProvider.GetOrg(deliveryCtx)
	if err != nil || org == nil {
		ah.finishCDEntry(ctx, entry, fmt.Errorf("notification settings unavailable"))
		return
	}
	app, err := ah.appStore.GetApp(deliveryCtx, entry.Project, entry.App)
	if err != nil {
		ah.finishCDEntry(ctx, entry, fmt.Errorf("notification app unavailable"))
		return
	}
	// Discard queued reports from deleted or superseded preview attempts.
	published := entry.Event.Timeline != nil && entry.Event.Timeline.PublishedAt != nil
	parts := strings.SplitN(entry.Key, "/", 4)
	runtimeReport := len(parts) == 4 && parts[2] == "preview" && (entry.Event.Kind == "success" || entry.Event.Kind == "recovery" || entry.Event.Kind == "preview-status" || entry.Event.Kind == "failure" && entry.Event.Timeline == nil)
	if entry.Event.Kind != "preview-deleted" && (published || runtimeReport) {
		env, err := ah.appStore.GetAppEnvironment(deliveryCtx, entry.Project, entry.App, entry.Event.Environment)
		var missing *domain.NotFoundError
		if err != nil && !errors.As(err, &missing) {
			ah.finishCDEntry(ctx, entry, err)
			return
		}
		stale := env == nil
		if !stale && entry.Event.PreviewCreatedAt != nil {
			created := previewCreatedAt(env)
			stale = created == nil || !created.Equal(*entry.Event.PreviewCreatedAt)
		}
		if !stale && published {
			timeline := previewTimeline(env)
			stale = timeline == nil || !timeline.RequestedAt.Equal(entry.Event.Timeline.RequestedAt)
		}
		if stale {
			entry.SlackDelivered, entry.GitHubDelivered = true, true
			ah.finishCDEntry(ctx, entry, nil)
			return
		}
	}
	if entry.Event.Kind == "preview-warning" {
		env, readErr := ah.appStore.GetAppEnvironment(deliveryCtx, entry.Project, entry.App, entry.Event.Environment)
		if readErr != nil {
			var missing *domain.NotFoundError
			if errors.As(readErr, &missing) {
				readErr = nil
			}
			ah.finishCDEntry(ctx, entry, readErr)
			return
		}
		l := env.PreviewLease
		if l == nil || !l.ExpiresAt.After(time.Now()) || l.ExpiresAt.UTC().Format(time.RFC3339Nano) != entry.Event.ContextID {
			ah.finishCDEntry(ctx, entry, nil)
			return
		}
	}
	cfg := org.Integrations
	app = notificationApp(app, cfg.GitHub.DefaultRepository)
	var deliveryErr error
	if !entry.SlackDelivered {
		if shouldNotifySlack(cfg.Slack, entry.Event) {
			token, credentialErr := loadIntegrationCredential(deliveryCtx, ah.kubeClient, ah.platformCredentials, cfg, "slackBotToken")
			channel := app.Spec.SlackChannel
			if channel == "" {
				channel = cfg.Slack.DefaultChannel
			}
			if credentialErr != nil || channel == "" || len(token) == 0 {
				deliveryErr = fmt.Errorf("Slack credentials or channel missing")
			} else if err := ah.deliverSlackEntry(deliveryCtx, app, string(token), channel, &entry); err != nil {
				deliveryErr = err
			}
		} else {
			entry.SlackDelivered = true
		}
		ah.checkpointCDEntry(ctx, entry)
	}
	if !entry.GitHubDelivered {
		if cfg.GitHub.Enabled && entry.Event.PullRequest > 0 {
			token, credentialErr := loadIntegrationCredential(deliveryCtx, ah.kubeClient, ah.platformCredentials, cfg, "githubToken")
			creds := map[string][]byte{"githubToken": token}
			repository := app.Spec.GitHubRepository
			if credentialErr != nil || repository == "" || len(token) == 0 {
				deliveryErr = fmt.Errorf("GitHub credentials or repository missing")
			} else {
				githubCfg := cfg
				githubCfg.Slack.Enabled = false
				if err := deliverCDProviders(deliveryCtx, ah.cdNotifications.httpClient(), githubCfg, creds, app, entry.Event); err != nil {
					deliveryErr = err
				} else {
					entry.GitHubDelivered = true
				}
			}
		} else {
			entry.GitHubDelivered = true
		}
		ah.checkpointCDEntry(ctx, entry)
	}
	ah.finishCDEntry(ctx, entry, deliveryErr)
}

func (ah *appHandler) checkpointCDEntry(ctx context.Context, entry cdOutboxEntry) {
	_ = ah.checkpointCDEntryResult(ctx, entry)
}

func (ah *appHandler) checkpointCDEntryResult(ctx context.Context, entry cdOutboxEntry) error {
	matched := false
	err := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		matched = false
		current, ok := state.Pending[entry.Key]
		if !ok || current.ID != entry.ID || current.Lease != entry.Lease {
			return false
		}
		matched = true
		persistSlackProgress(state, &current, entry)
		current.SlackAlertSent = entry.SlackAlertSent
		current.SlackDelivered = entry.SlackDelivered
		current.GitHubDelivered = entry.GitHubDelivered
		state.Pending[entry.Key] = current
		_, configTracked := state.Configuration[entry.Key]
		if entry.Event.Kind == "failure" && entry.SlackAlertSent && (configTracked || !isConfigurationKey(entry.Key)) {
			observation := state.Observed[entry.Key]
			observation.FailureNotified = true
			state.Observed[entry.Key] = observation
		}
		return true
	})
	if err != nil {
		return err
	}
	if !matched {
		return fmt.Errorf("notification delivery lease changed")
	}
	return nil
}

func (ah *appHandler) finishCDEntry(ctx context.Context, entry cdOutboxEntry, deliveryErr error) {
	if err := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		current, ok := state.Pending[entry.Key]
		if !ok || current.ID != entry.ID || current.Lease != entry.Lease {
			return false
		}
		persistSlackProgress(state, &current, entry)
		if current.Successor != nil {
			state.Pending[entry.Key] = *current.Successor
			return true
		}
		// Cancellation cannot unsend a leased request, but it must stop its retries.
		// Completion/recovery entries deliberately outlive the tracking record.
		_, tracked := state.Configuration[entry.Key]
		cancelled := isConfigurationKey(entry.Key) && !tracked && (entry.Event.Kind == "failure" || entry.Event.Kind == "configuration-requested")
		if cancelled || (entry.SlackDelivered && entry.GitHubDelivered) {
			delete(state.Pending, entry.Key)
			return true
		}

		current.SlackAlertSent = entry.SlackAlertSent
		current.SlackDelivered = entry.SlackDelivered
		current.GitHubDelivered = entry.GitHubDelivered
		current.Lease = ""
		current.LeaseUntil = time.Time{}
		current.Attempts++
		current.Failed = current.Attempts >= 5
		current.LastError = "Notification delivery failed; verify integration credentials, permissions, and destination"
		delay := time.Duration(1<<min(current.Attempts, 8)) * time.Second
		var rateLimit *notificationRetryError
		if errors.As(deliveryErr, &rateLimit) && rateLimit.after > delay {
			delay = rateLimit.after
		}
		current.NextAttempt = time.Now().Add(delay)
		state.Pending[entry.Key] = current
		return true
	}); err != nil {
		slog.Warn("CD notification delivery checkpoint failed")
	}
}

// Resolve app override > organization default > built-in fallback.
func deploymentAlertDelay(app *domain.App, cfg rbac.SlackIntegration) time.Duration {
	minutes := cfg.DeploymentAlertDelayMinutes
	if app != nil && app.Spec.DeploymentAlertDelayMinutes > 0 {
		minutes = app.Spec.DeploymentAlertDelayMinutes
	}
	if minutes <= 0 {
		return cdDeploymentGracePeriod
	}
	return time.Duration(minutes) * time.Minute
}
