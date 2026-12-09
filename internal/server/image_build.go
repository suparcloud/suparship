package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// KargoImageBuildNotifier is implemented by the Kargo adapter. A true result
// means a matching Warehouse discovery request was successfully submitted.
type KargoImageBuildNotifier interface {
	NotifyImageBuild(context.Context, string, string, string, string) (bool, error)
}

type ImageBuildRequest struct {
	Repository string `json:"repository"`
	Tag        string `json:"tag"`
}

type ImageBuildResponse struct {
	Matched          bool   `json:"matched"`
	RefreshRequested bool   `json:"refreshRequested"`
	Reason           string `json:"reason,omitempty"`
}

var imageBuildTag = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

func (ah *appHandler) handleImageBuild(w http.ResponseWriter, r *http.Request) {
	var req ImageBuildRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid image build request"})
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "expected one JSON object"})
		return
	}
	if req.Repository == "" || len(req.Repository) > 512 || strings.ContainsAny(req.Repository, " \t\r\n@") || strings.Contains(req.Repository, "://") || !imageBuildTag.MatchString(req.Tag) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "repository (without scheme, tag or digest) and a valid image tag are required"})
		return
	}
	// A registry port is allowed, but the final path component must not carry a tag.
	last := req.Repository[strings.LastIndex(req.Repository, "/")+1:]
	if strings.Contains(last, ":") {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "repository must not include a tag"})
		return
	}
	project, appName := r.PathValue("project"), r.PathValue("app")
	app, err := ah.appStore.GetApp(r.Context(), project, appName)
	if err != nil {
		var notFound *domain.NotFoundError
		if errors.As(err, &notFound) || apierrors.IsNotFound(err) {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "app not found"})
		} else {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to load app"})
		}
		return
	}
	if app.Spec.IsDirect() || !app.Spec.CD.Managed {
		writeJSON(w, http.StatusOK, ImageBuildResponse{Reason: "CD is not enabled for this app"})
		return
	}
	notifier, ok := ah.kargoPromoter.(KargoImageBuildNotifier)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "Kargo image discovery is not configured"})
		return
	}
	matched, err := notifier.NotifyImageBuild(r.Context(), project, appName, req.Repository, req.Tag)
	if err != nil {
		slog.Error("image build discovery request failed", "project", project, "app", appName, "error", err)
		if apierrors.IsNotFound(err) {
			writeJSON(w, http.StatusConflict, errorResponse{Error: "app Warehouse is not ready; retry after GitOps synchronization"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "failed to request image discovery; retry later"})
		}
		return
	}
	if !matched {
		writeJSON(w, http.StatusOK, ImageBuildResponse{Reason: "image does not match a published Warehouse subscription"})
		return
	}
	writeJSON(w, http.StatusAccepted, ImageBuildResponse{Matched: true, RefreshRequested: true})
}
