package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"strings"

	"github.com/suparcloud/suparship/internal/domain"
)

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

func notificationAppLabel(app *domain.App) string {
	if app.TargetProject != "" {
		return app.TargetProject
	}
	return app.ProjectName + "/" + app.Name
}

// Native rich text keeps provider diagnostics and user names literal, even
// when they contain Slack mention syntax. Build the accessible preview alongside it.
type slackLine struct {
	preview  strings.Builder
	elements []any
}

func (line *slackLine) add(value, style string) {
	if value == "" {
		return
	}
	line.preview.WriteString(value)
	element := map[string]any{"type": "text", "text": value}
	if style != "" {
		element["style"] = map[string]bool{style: true}
	}
	line.elements = append(line.elements, element)
}

func slackPayload(app *domain.App, event cdNotification, channel string) map[string]any {
	var line slackLine
	line.add(notificationStatus(event), "bold")
	line.add(" · ", "")
	line.add(notificationAppLabel(app), "bold")
	if event.Environment != "" {
		line.add(" · ", "")
		line.add(event.Environment, "code")
	}
	if event.Tag != "" {
		line.add(" · ", "")
		line.add(event.Tag, "code")
	}
	if event.PullRequest > 0 {
		line.add(" · ", "")
		label := fmt.Sprintf("PR #%d", event.PullRequest)
		if repo := app.Spec.GitHubRepository; repo != "" && validateIntegrationDestinations("", repo) == nil {
			href := fmt.Sprintf("https://github.com/%s/pull/%d", repo, event.PullRequest)
			line.elements = append(line.elements, map[string]any{"type": "link", "url": href, "text": label})
			line.preview.WriteString(label + " (" + href + ")")
		} else {
			line.add(label, "")
		}
	}
	if event.Actor != "" && event.Actor != "System" && event.Removal == nil {
		line.add(" · Initiated by: ", "")
		line.add(event.Actor, "italic")
	}
	detail := event.SlackDetail
	if detail == "" && event.Kind != "configuration-requested" {
		detail = event.Message
	}
	if detail = strings.Join(strings.Fields(detail), " "); detail != "" {
		line.add("\n", "")
		detail = slackText(detail, 180)["text"].(string)
		for i, part := range strings.Split(detail, " · ") {
			if i > 0 {
				line.add(" · ", "")
			}
			if id, ok := strings.CutPrefix(part, "Freight "); ok {
				line.add("Freight ", "")
				line.add(id, "code")
			} else if strings.HasPrefix(part, "Waiting ") || strings.HasPrefix(part, "Unconfirmed after ") {
				line.add(part, "bold")
			} else {
				line.add(part, "")
			}
		}
	}
	for _, step := range previewSteps(event) {
		line.add("\n"+step.label+" · ", "")
		line.add(step.duration, "bold")
	}
	if r := event.Removal; r != nil {
		line.add("\nRemoved by "+event.Actor+" · "+r.Finished.UTC().Format("02 Jan 2006 15:04 UTC"), "")
		if len(r.Services) > 0 {
			line.add("\nServices · "+strings.Join(r.Services, ", "), "")
		}
	}
	text := line.preview.String()
	blocks := []any{map[string]any{"type": "rich_text", "elements": []any{map[string]any{"type": "rich_text_section", "elements": line.elements}}}}
	var actions []any
	for _, link := range notificationLinks(event) {
		label, raw := link.label, link.href
		actions = append(actions, map[string]any{"type": "button", "text": slackText(label, 75), "url": raw, "action_id": fmt.Sprintf("notification_link_%d", len(actions))})
		text += "\n" + raw
		if len(actions) == 3 {
			break
		}
	}
	if len(actions) > 0 {
		blocks = append(blocks, map[string]any{"type": "actions", "elements": actions})
	}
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
		// Slack can reject a block or action even when the fallback text is valid.
		if attempt == 0 && reply.Error == "invalid_blocks" && payload["blocks"] != nil {
			delete(payload, "blocks")
			continue
		}
		return reply, &slackAPIError{code: reply.Error}
	}
	return slackResponse{}, fmt.Errorf("Slack rejected notification")
}
