package product

import (
	"errors"
	"fmt"
)

// PlanRollback compensates the changed services at every destination, even
// after a partial rollout. The current desired snapshot must still be the
// published result. A rollback is a new plan and needs its own approval.
func PlanRollback(original DeliveryRequest, current ProjectRelease) (ReleasePlan, error) {
	if err := original.validate(); err != nil {
		return ReleasePlan{}, err
	}
	if original.Base == nil || current.Validate() != nil || current.ID != original.Plan.Result.ID {
		return ReleasePlan{}, errors.New("rollback requires the original base and unchanged published result")
	}
	for _, id := range original.Plan.Changed {
		if original.Base.Members[id] == "" {
			return ReleasePlan{}, fmt.Errorf("new service %q requires explicit removal review", id)
		}
	}
	return PlanRelease(&current, *original.Base, original.Plan.Changed)
}
