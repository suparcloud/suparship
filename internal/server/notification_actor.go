package server

import (
	"context"
	"log/slog"
	"strings"
	"time"
)

type asyncActorKey struct{}

func notificationActor(ctx context.Context) string {
	if s := sessionFromContext(ctx); s != nil && strings.TrimSpace(s.Username) != "" {
		return s.Username
	}
	if actor, ok := ctx.Value(asyncActorKey{}).(string); ok {
		return actor
	}
	return "System"
}

type deploymentActor struct {
	Name string
	At   time.Time
}

// Bind attribution to the actual promotion, including failures before its
// freight becomes current. Store-only deployments use the target release.
func (ah *appHandler) recordPromotionActor(ctx context.Context, project, app string, response *AppPromoteResponse) {
	if ah.kubeClient == nil || response == nil {
		return
	}
	release := ""
	identity := ""
	if response.KargoPromotion != nil {
		release = response.KargoPromotion.Freight
		identity = "promotion/" + response.KargoPromotion.Name
	} else if response.Release != nil {
		release = response.Release.Tag
		identity = "release/" + release
	}
	if release == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		now := time.Now()
		for key, actor := range state.Actors {
			if now.Sub(actor.At) >= 30*24*time.Hour {
				delete(state.Actors, key)
			}
		}
		key := project + "/" + app + "/stage/" + response.Destination + "/" + identity
		if len(state.Actors) >= 512 {
			oldest := ""
			var at time.Time
			for k, actor := range state.Actors {
				if oldest == "" || actor.At.Before(at) {
					oldest, at = k, actor.At
				}
			}
			delete(state.Actors, oldest)
		}
		state.Actors[key] = deploymentActor{Name: notificationActor(ctx), At: now}
		return true
	})
	if err != nil {
		slog.Warn("Promotion notification actor could not be saved", "project", project, "app", app)
	}
}
