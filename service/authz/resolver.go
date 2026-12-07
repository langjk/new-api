package authz

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/casbin/casbin/v2"
)

// Can reports whether the subject may perform the permission. A superuser role
// short-circuits to allow. Otherwise a per-user override wins, then the union of
// the subject's role baselines applies. A supplier sub-account additionally
// never holds a permission its top-level supplier lacks.
func Can(userID int, systemRole int, permission Permission) bool {
	if !subjectCan(userID, systemRole, permission) {
		return false
	}
	if systemRole >= common.RoleRootUser {
		return true
	}
	parentID, err := subAccountParentID(userID)
	if err != nil {
		// An unreadable parent link denies rather than risk exceeding the
		// parent's permissions.
		return false
	}
	return parentID == 0 || subjectCan(parentID, common.RoleAdminUser, permission)
}

// subAccountParentID returns the top-level supplier userID belongs to, or 0
// when userID has no parent or no user row (synthetic subjects in tests).
func subAccountParentID(userID int) (int, error) {
	db := currentSubjectDB()
	if db == nil {
		return 0, errAuthzNotInitialized
	}
	var parentIDs []int
	if err := db.Model(&model.User{}).Unscoped().Where("id = ?", userID).Pluck("parent_id", &parentIDs).Error; err != nil {
		return 0, err
	}
	if len(parentIDs) == 0 {
		return 0, nil
	}
	return parentIDs[0], nil
}

func subjectCan(userID int, systemRole int, permission Permission) bool {
	roles := resolveSubjectRoles(userID, systemRole)
	if len(roles) == 0 {
		return false
	}
	if slices.ContainsFunc(roles, isSuperuserRole) {
		return true
	}
	if !isKnownPermission(permission) {
		return false
	}

	e := currentEnforcer()
	if e == nil {
		return false
	}
	if effect, ok := explicitSubjectEffect(e, UserSubject(userID), permission); ok {
		return effect == EffectAllow
	}
	for _, role := range roles {
		if roleBaselineAllows(e, role, permission) {
			return true
		}
	}
	return false
}

// Capabilities returns the full resource/action matrix the subject is allowed.
func Capabilities(userID int, systemRole int) PermissionsMap {
	result := make(PermissionsMap, len(registry))
	for _, resource := range registry {
		actions := make(map[string]bool, len(resource.Actions))
		for _, action := range resource.Actions {
			actions[action.Action] = Can(userID, systemRole, Permission{
				Resource: resource.Resource,
				Action:   action.Action,
			})
		}
		result[resource.Resource] = actions
	}
	return result
}

func roleBaselineAllows(e *casbin.SyncedEnforcer, roleKey string, permission Permission) bool {
	effect, ok := explicitSubjectEffect(e, RoleSubject(roleKey), permission)
	return ok && effect == EffectAllow
}

func explicitSubjectEffect(e *casbin.SyncedEnforcer, subject string, permission Permission) (string, bool) {
	policies, err := e.GetFilteredPolicy(0, subject, permission.Resource, permission.Action)
	if err != nil {
		return "", false
	}
	hasAllow := false
	for _, policy := range policies {
		switch policyEffect(policy) {
		case EffectDeny:
			return EffectDeny, true
		case EffectAllow:
			hasAllow = true
		}
	}
	if hasAllow {
		return EffectAllow, true
	}
	return "", false
}

func policyEffect(policy []string) string {
	if len(policy) < 4 || policy[3] == "" {
		return EffectAllow
	}
	return policy[3]
}
