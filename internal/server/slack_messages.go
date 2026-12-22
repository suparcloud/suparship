package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
)

// Public, immutable copy of the same mark shipped in ui/public/logo-icon.png.
const slackLogoURL = "https://raw.githubusercontent.com/suparcloud/suparship/846c3b1a06f881eafc10ed7536c5b9543f1da052/ui/public/logo-icon.png"

type slackResponse struct {
	OK      bool   `json:"ok"`
	TS      string `json:"ts"`
	Channel string `json:"channel"`
	Error   string `json:"error"`
}

type slackAPIError struct{ code string }

func (e *slackAPIError) Error() string { return "Slack rejected notification" }

func slackText(text string, limit int) map[string]any {
	runes := []rune(text)
	if len(runes) > limit {
		text = string(runes[:limit-1]) + "…"
	}
	if text == "" {
		text = "—"
	}
	return map[string]any{"type": "plain_text", "text": text, "emoji": true}
}

func slackStatus(event cdNotification) string {
	noun := "Deployment"
	if strings.HasPrefix(event.ContextID, "configuration/") || event.Kind == "configuration-requested" {
		noun = "Configuration rollout"
	}
	switch event.Kind {
	case "configuration-requested":
		return "🚀 Configuration update requested"
	case "failure":
		return "⚠️ " + noun + " needs attention"
	case "success":
		return "✅ " + noun + " healthy"
	case "recovery":
		return "✅ " + noun + " recovered"
	default:
		return "🔄 " + noun + " update"
	}
}

func notificationAppLabel(app *domain.App) string {
	if app.TargetProject != "" {
		return app.TargetProject
	}
	return app.ProjectName + "/" + app.Name
}

func slackPayload(app *domain.App, event cdNotification, channel string, summary bool) map[string]any {
	title := slackStatus(event)
	actor := event.Actor
	if actor == "" {
		actor = "System"
	}
	text := fmt.Sprintf("%s\nSuparship: %s · %s\n%s", title, notificationAppLabel(app), event.Environment, event.Message)
	text += "\nInitiated by: " + actor
	blocks := []any{map[string]any{"type": "header", "text": slackText(title, 150)}}
	if summary {
		fields := []any{slackText("Initiated by\n"+actor, 2000), slackText("App\n"+notificationAppLabel(app), 2000), slackText("Environment\n"+event.Environment, 2000)}
		if event.Tag != "" {
			fields = append(fields, slackText("Image tag\n"+event.Tag, 2000))
			text += "\nImage tag: " + event.Tag
		}
		if event.PullRequest > 0 {
			fields = append(fields, slackText(fmt.Sprintf("Pull request\n#%d", event.PullRequest), 2000))
		}
		blocks = append(blocks, map[string]any{"type": "section", "fields": fields, "accessory": map[string]any{"type": "image", "image_url": slackLogoURL, "alt_text": "Suparship logo"}})
	}
	// All runtime/provider content is plain text, so error messages cannot inject
	// Slack mentions, links, or formatting. Keep each section within Slack's limit.
	blocks = append(blocks, map[string]any{"type": "section", "text": slackText(event.Message, 2800)})
	var actions []any
	for _, raw := range event.URLs {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || len(raw) > 3000 {
			continue
		}
		label := "Open link"
		if strings.HasPrefix(event.ContextID, "configuration/") {
			label = "Open app"
		}
		actions = append(actions, map[string]any{"type": "button", "text": slackText(label, 75), "url": raw, "action_id": fmt.Sprintf("notification_link_%d", len(actions))})
		text += "\n" + raw
		if len(actions) == 3 {
			break
		}
	}
	if len(actions) > 0 {
		blocks = append(blocks, map[string]any{"type": "actions", "elements": actions})
	}
	blocks = append(blocks, map[string]any{"type": "context", "elements": []any{slackText("Suparship · Initiated by "+actor+" · Updates stay in this thread", 2000)}})
	return map[string]any{"channel": channel, "text": slackText(text, 12000)["text"], "blocks": blocks, "mrkdwn": false, "parse": "none", "unfurl_links": false, "unfurl_media": false}
}

func sendSlackMessage(ctx context.Context, client *http.Client, token, method string, payload map[string]any) (slackResponse, error) {
	for attempt := 0; attempt < 2; attempt++ {
		body, err := postNotification(ctx, client, "https://slack.com/api/"+method, token, payload)
		if err != nil {
			return slackResponse{}, err
		}
		var reply slackResponse
		if json.Unmarshal(body, &reply) != nil {
			return reply, fmt.Errorf("invalid Slack response")
		}
		if reply.OK {
			return reply, nil
		}
		// Channels may disallow images, and Slack must be able to fetch the logo.
		// A rejected image must not prevent delivery of the operational information.
		if attempt == 0 && (reply.Error == "posting_to_channel_denied" || reply.Error == "invalid_blocks") {
			removed := false
			if blocks, ok := payload["blocks"].([]any); ok {
				for _, item := range blocks {
					if block, ok := item.(map[string]any); ok {
						if _, exists := block["accessory"]; exists {
							delete(block, "accessory")
							removed = true
						}
					}
				}
			}
			if removed {
				continue
			}
		}
		return reply, &slackAPIError{code: reply.Error}
	}
	return slackResponse{}, fmt.Errorf("Slack rejected notification")
}
