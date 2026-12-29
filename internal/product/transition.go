package product

import (
	"encoding/json"
	"slices"
)

// AccessProof contains counts only. Compare both sides of the import, including
// newly introduced principals that could otherwise escape a source-only check.
type AccessProof struct {
	Identities  int `json:"identities"`
	Tokens      int `json:"tokens"`
	Differences int `json:"differences"`
}

func (p ImportPlan) CompareAccess(source LegacyImportInput, scope, projectID string) AccessProof {
	var result AccessProof
	var target Project
	for _, candidate := range p.Projects {
		if candidate.ID == projectID {
			target = candidate
		}
	}
	if target.ID == "" || source.Organization == nil {
		result.Differences++
		return result
	}
	users := map[string]bool{"": true}
	groups := map[string]bool{}
	for _, team := range source.Organization.Teams {
		for _, member := range team.Members {
			users[member] = true
		}
	}
	for _, team := range p.Teams {
		for _, member := range team.Members {
			users[member] = true
		}
	}
	for _, grant := range source.Organization.RoleBindings {
		if grant.Group != "" {
			groups[grant.Group] = true
		}
	}
	for _, grant := range p.AccessBindings {
		switch grant.PrincipalType {
		case PrincipalUser:
			users[grant.PrincipalID] = true
		case PrincipalGroup:
			groups[grant.PrincipalID] = true
		}
	}
	check := func(user string, claims []string) {
		result.Identities++
		want, allowed := source.Organization.EffectiveRoleForIdentity(user, claims, scope)
		got, ok := EffectiveRole(target, p.Teams, p.AccessBindings, user, claims)
		if got != want || ok != allowed {
			result.Differences++
		}
	}
	for user := range users {
		check(user, nil)
	}
	for group := range groups {
		check("", []string{group})
	}
	expected := map[string]string{}
	for _, meta := range source.Tokens {
		if meta.Project == scope {
			raw, _ := json.Marshal(meta)
			expected[meta.ID] = string(raw)
			result.Tokens++
		}
	}
	for _, grant := range p.TokenScopes {
		if !slices.Contains(grant.ProjectIDs, projectID) {
			continue
		}
		raw, _ := json.Marshal(grant.Metadata)
		if expected[grant.Metadata.ID] != string(raw) {
			result.Differences++
		}
		delete(expected, grant.Metadata.ID)
	}
	result.Differences += len(expected)
	return result
}
