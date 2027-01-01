package server

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
)

type notificationLink struct{ label, href string }

func notificationLinks(event cdNotification) []notificationLink {
	var links []notificationLink
	seen := map[string]bool{}
	for _, raw := range event.URLs {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || len(raw) > 3000 || strings.ContainsAny(raw, "<>\\ \t\r\n") || seen[raw] {
			continue
		}
		seen[raw] = true
		label := "Open app"
		if event.PullRequest > 0 || strings.HasPrefix(event.Kind, "preview-") {
			label = "Open preview"
		}
		links = append(links, notificationLink{label + " · " + u.Host, raw})
	}
	return links
}

// Keep diagnostic and user-provided text literal. Only validated destinations
// below become Markdown links.
func githubLiteral(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	if value == "" {
		return "—"
	}
	return "`" + strings.ReplaceAll(value, "`", "'") + "`"
}

func githubNotification(app *domain.App, event cdNotification) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n\n**Suparship** · %s", notificationStatus(event), githubLiteral(notificationAppLabel(app)))
	if event.Environment != "" {
		fmt.Fprintf(&b, " · %s", githubLiteral(event.Environment))
	}
	for _, link := range notificationLinks(event) {
		fmt.Fprintf(&b, "\n\n🔗 [%s](<%s>)", strings.NewReplacer("[", "\\[", "]", "\\]", "_", "\\_", "*", "\\*", "`", "\\`").Replace(link.label), link.href)
	}
	if event.Tag != "" {
		fmt.Fprintf(&b, "\n\n📦 **Image tag** %s", githubLiteral(event.Tag))
	}
	if steps := previewSteps(event); len(steps) > 0 {
		b.WriteString("\n\n| Step | Duration |\n| --- | ---: |")
		for _, step := range steps {
			fmt.Fprintf(&b, "\n| %s | %s |", step.label, step.duration)
		}
	}
	if r := event.Removal; r != nil {
		fmt.Fprintf(&b, "\n\n👤 **Removed by** %s · %s", githubLiteral(event.Actor), r.Finished.UTC().Format(time.RFC1123))
		if len(r.Services) > 0 {
			fmt.Fprintf(&b, "\n\n🧩 **Services** %s", githubLiteral(strings.Join(r.Services, ", ")))
		}
	}
	for _, line := range strings.Split(event.Message, "\n") {
		if line == "" {
			continue
		}
		prefix := ""
		for _, field := range []struct{ key, label string }{
			{"Services: ", "🧩 **Services** "}, {"Expires: ", "⏳ **Expires** "}, {"Workload status: ", "📊 **Workload** "}, {"Next: ", "👉 **Next step** "}, {"Suggested action: ", "💡 **Suggested action** "},
		} {
			if value, ok := strings.CutPrefix(line, field.key); ok {
				prefix = field.label
				line = value
				break
			}
		}
		fmt.Fprintf(&b, "\n\n%s%s", prefix, githubLiteral(line))
	}
	if created := event.PreviewCreatedAt; created != nil {
		fmt.Fprintf(&b, "\n\n---\n\n🕒 Preview created %s", created.UTC().Format(time.RFC1123))
	}
	return b.String()
}

func notificationApp(app *domain.App, defaultRepo string) *domain.App {
	if app.Spec.GitHubRepository != "" || defaultRepo == "" {
		return app
	}
	copy := *app
	copy.Spec.GitHubRepository = defaultRepo
	return &copy
}

func notificationStatus(event cdNotification) string {
	noun := "Deployment"
	if strings.HasPrefix(event.ContextID, "configuration/") || event.Kind == "configuration-requested" {
		noun = "Configuration rollout"
	}
	switch event.Kind {
	case "preview-warning":
		return "⏳ Preview expires within one hour"
	case "preview-requested":
		return "🚀 Preview requested"
	case "preview-published":
		return "📦 Preview published"
	case "preview-deleted":
		return "🗑️ Preview removed"
	case "preview-extended":
		return "🕒 Preview lease extended"
	case "preview-status":
		if event.Timeline != nil && event.Timeline.FailedAt != nil {
			return "❌ Preview deployment failed"
		}
		if strings.HasPrefix(event.Message, "Deployment is healthy.") {
			return "✅ Preview ready"
		}
		return "🔄 Preview deploying"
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
