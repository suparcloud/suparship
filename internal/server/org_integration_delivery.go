package server

import (
	"net/http"
	"time"
)

// IntegrationDeliveryDTO reports undelivered notifications without exposing
// notification payloads, provider response bodies, or credentials.
type IntegrationDeliveryDTO struct {
	Pending   int    `json:"pending"`
	Failed    int    `json:"failed"`
	LastError string `json:"lastError,omitempty"`
}

func (rh *rbacHandler) handleGetIntegrationDelivery(w http.ResponseWriter, r *http.Request) {
	if rh.kubeClient == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "notification delivery storage unavailable"})
		return
	}
	outbox, err := loadCDOutbox(r.Context(), rh.kubeClient)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "failed to load notification delivery status"})
		return
	}
	var dto IntegrationDeliveryDTO
	for _, entry := range outbox.Pending {
		if entry.Failed {
			dto.Failed++
		} else {
			dto.Pending++
		}
		if entry.LastError != "" {
			dto.LastError = "Notification delivery failed; check provider permissions and Suparship logs."
		}
	}
	writeJSON(w, http.StatusOK, dto)
}

// Retry failed deliveries after repairing credentials or provider permissions.
func (rh *rbacHandler) handleRetryIntegrationDelivery(w http.ResponseWriter, r *http.Request) {
	if rh.kubeClient == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "notification delivery storage unavailable"})
		return
	}
	err := mutateCDOutbox(r.Context(), rh.kubeClient, func(outbox *cdOutbox) bool {
		changed := false
		for key, entry := range outbox.Pending {
			if !entry.Failed {
				continue
			}
			entry.Failed = false
			entry.Attempts = 0
			entry.NextAttempt = time.Time{}
			entry.LastError = ""
			outbox.Pending[key] = entry
			changed = true
		}
		return changed
	})
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "failed to retry notification delivery"})
		return
	}
	rh.handleGetIntegrationDelivery(w, r)
}
