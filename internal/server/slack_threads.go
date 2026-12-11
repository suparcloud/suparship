package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
)

const slackThreadLimit = 512
const slackThreadRetention = 30 * 24 * time.Hour

type slackThread struct {
	Channel, TS, OutboxKey, ContextID string
	UpdatedAt                         time.Time
}

func slackThreadKey(channel, key, contextID string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(channel+"\x00"+key+"\x00"+contextID)))
}

func hasSlackThread(state *cdOutbox, key, contextID string, now time.Time) bool {
	for _, thread := range state.SlackThreads {
		if thread.OutboxKey == key && thread.ContextID == contextID && now.Sub(thread.UpdatedAt) < slackThreadRetention {
			return true
		}
	}
	// The parent may currently be posting, before its timestamp is checkpointed.
	return state.Pending[key].LeaseUntil.After(now)
}

func persistSlackProgress(state *cdOutbox, current *cdOutboxEntry, entry cdOutboxEntry) {
	current.SlackThreadKey = entry.SlackThreadKey
	current.SlackThread = entry.SlackThread
	current.SlackReplyTS = entry.SlackReplyTS
	if entry.SlackThread == nil {
		return
	}
	thread := *entry.SlackThread
	thread.UpdatedAt = time.Now()
	state.SlackThreads[entry.SlackThreadKey] = thread
	for key, old := range state.SlackThreads {
		if key != entry.SlackThreadKey && time.Since(old.UpdatedAt) > slackThreadRetention {
			delete(state.SlackThreads, key)
		}
	}
	for len(state.SlackThreads) > slackThreadLimit {
		oldest := ""
		for key, old := range state.SlackThreads {
			if key != entry.SlackThreadKey && (oldest == "" || old.UpdatedAt.Before(state.SlackThreads[oldest].UpdatedAt)) {
				oldest = key
			}
		}
		delete(state.SlackThreads, oldest)
	}
}

func (ah *appHandler) reserveSlackSend(ctx context.Context, channel string) error {
	var wait time.Duration
	err := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		now := time.Now()
		next := state.SlackNext[channel]
		if next.Before(now) {
			next = now
		}
		wait = time.Until(next)
		state.SlackNext[channel] = next.Add(time.Second)
		return true
	})
	if err != nil {
		return err
	}
	return waitNotification(ctx, wait)
}

// Post a parent once, reply for subsequent meaningful changes, and keep the
// parent's summary current. Checkpoint the reply before updating the parent so
// a failed chat.update retries only the update, not an already-posted reply.
func (ah *appHandler) deliverSlackEntry(ctx context.Context, app *domain.App, token, channel string, entry *cdOutboxEntry) error {
	state, err := loadCDOutbox(ctx, ah.kubeClient)
	if err != nil {
		return err
	}
	if entry.SlackThread == nil {
		entry.SlackThreadKey = slackThreadKey(channel, entry.Key, entry.Event.ContextID)
		if parent, ok := state.SlackThreads[entry.SlackThreadKey]; ok && time.Since(parent.UpdatedAt) < slackThreadRetention {
			entry.SlackThread = &parent
		}
	}
	if entry.SlackThread == nil && entry.Event.SummaryOnly {
		entry.SlackDelivered = true // Quiet completion never creates a new channel post.
		return nil
	}
	if entry.SlackThread == nil {
		if err := ah.reserveSlackSend(ctx, channel); err != nil {
			return err
		}
		reply, err := sendSlackMessage(ctx, ah.cdNotifications.httpClient(), token, "chat.postMessage", slackPayload(app, entry.Event, channel, true))
		if err != nil {
			return err
		}
		if reply.TS == "" || reply.Channel == "" {
			return fmt.Errorf("Slack response missing message identity")
		}
		entry.SlackThread = &slackThread{Channel: reply.Channel, TS: reply.TS, OutboxKey: entry.Key, ContextID: entry.Event.ContextID}
		entry.SlackDelivered = true
		entry.SlackAlertSent = true
		return ah.checkpointCDEntryResult(ctx, *entry)
	}
	parent := entry.SlackThread
	if entry.SlackReplyTS == "" && !entry.Event.SummaryOnly {
		if err := ah.reserveSlackSend(ctx, parent.Channel); err != nil {
			return err
		}
		payload := slackPayload(app, entry.Event, parent.Channel, false)
		payload["thread_ts"] = parent.TS
		payload["reply_broadcast"] = entry.Event.Kind == "failure"
		reply, err := sendSlackMessage(ctx, ah.cdNotifications.httpClient(), token, "chat.postMessage", payload)
		if err != nil {
			return ah.handleSlackThreadError(ctx, entry, err)
		}
		if reply.TS == "" {
			return fmt.Errorf("Slack response missing message identity")
		}
		entry.SlackReplyTS = reply.TS
		entry.SlackAlertSent = true
		if err := ah.checkpointCDEntryResult(ctx, *entry); err != nil {
			return err
		}
	}
	payload := slackPayload(app, entry.Event, parent.Channel, true)
	payload["ts"] = parent.TS
	if err := ah.reserveSlackSend(ctx, parent.Channel); err != nil {
		return err
	}
	_, err = sendSlackMessage(ctx, ah.cdNotifications.httpClient(), token, "chat.update", payload)
	if err != nil {
		return ah.handleSlackThreadError(ctx, entry, err)
	}
	entry.SlackDelivered = true
	return ah.checkpointCDEntryResult(ctx, *entry)
}

func (ah *appHandler) handleSlackThreadError(ctx context.Context, entry *cdOutboxEntry, err error) error {
	var apiErr *slackAPIError
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.code {
	case "message_not_found", "thread_not_found", "invalid_thread_ts":
		parent := entry.SlackThread
		if parent == nil {
			return err
		}
		entry.SlackThread = nil
		entry.SlackReplyTS = ""
		// A deleted parent starts a fresh thread on retry; other errors retain the
		// reply checkpoint so transient API failures cannot duplicate replies.
		if saveErr := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
			current, ok := state.Pending[entry.Key]
			if !ok || current.ID != entry.ID || current.Lease != entry.Lease {
				return false
			}
			if state.SlackThreads[entry.SlackThreadKey].TS == parent.TS {
				delete(state.SlackThreads, entry.SlackThreadKey)
			}
			current.SlackThread = nil
			current.SlackReplyTS = ""
			state.Pending[entry.Key] = current
			return true
		}); saveErr != nil {
			return saveErr
		}
	}
	return err
}
