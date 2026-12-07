package authz

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newAuthzTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() {
		common.IsMasterNode = wasMaster
	})
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}, &model.User{}))
	return db
}

func TestInitSeedsBuiltInRolesAndPoliciesOnce(t *testing.T) {
	db := newAuthzTestDB(t)

	require.NoError(t, Init(db))
	require.NoError(t, Init(db))

	// root is a superuser role and is granted everything implicitly, so only the
	// admin baseline is written as explicit policy rows.
	var count int64
	require.NoError(t, db.Model(&model.CasbinRule{}).Count(&count).Error)
	assert.Equal(t, int64(len(PermissionsForRole(BuiltInRoleAdmin))), count)

	var roles []model.AuthzRole
	require.NoError(t, db.Order("sort asc").Find(&roles).Error)
	require.Len(t, roles, 2)
	assert.Equal(t, BuiltInRoleRoot, roles[0].Key)
	assert.Equal(t, BuiltInRoleAdmin, roles[1].Key)

	assert.True(t, Can(1, common.RoleRootUser, ChannelSensitiveWrite))
	assert.True(t, Can(2, common.RoleAdminUser, ChannelRead))
	assert.True(t, Can(2, common.RoleAdminUser, ChannelOperate))
	assert.True(t, Can(2, common.RoleAdminUser, ChannelWrite))
	assert.False(t, Can(2, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(3, common.RoleCommonUser, ChannelRead))
}

func TestInitOnSlaveOnlyLoadsPolicies(t *testing.T) {
	wasMaster := common.IsMasterNode
	common.IsMasterNode = false
	t.Cleanup(func() {
		common.IsMasterNode = wasMaster
	})
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))

	require.NoError(t, Init(db))

	var roleCount int64
	require.NoError(t, db.Model(&model.AuthzRole{}).Count(&roleCount).Error)
	assert.Equal(t, int64(0), roleCount)
	var policyCount int64
	require.NoError(t, db.Model(&model.CasbinRule{}).Count(&policyCount).Error)
	assert.Equal(t, int64(0), policyCount)
	assert.False(t, Can(2, common.RoleAdminUser, ChannelRead))
}

func TestLegacyScopedPoliciesDoNotExpandPermissions(t *testing.T) {
	for _, master := range []bool{true, false} {
		name := "master"
		if !master {
			name = "slave"
		}
		t.Run(name, func(t *testing.T) {
			db := newAuthzTestDB(t)
			common.IsMasterNode = master
			rules := []model.CasbinRule{
				{Ptype: "p", V0: "role:vendor", V1: "channel", V2: "read", V3: "allow", V4: "own"},
				{Ptype: "p", V0: UserSubject(42), V1: "channel", V2: "read", V3: "allow", V4: "own"},
				{Ptype: "p", V0: UserSubject(43), V1: "channel", V2: "sensitive_write", V3: "allow", V4: "all"},
				{Ptype: "p", V0: UserSubject(44), V1: "channel", V2: "secret_view", V3: "deny", V4: "all"},
				{Ptype: "p", V0: UserSubject(45), V1: "channel", V2: "read"},
				{Ptype: "p", V0: UserSubject(46), V1: "channel", V2: "read", V3: "allow", V4: "unknown-scope"},
				{Ptype: "p", V0: UserSubject(47), V1: "channel", V2: "read", V3: "allow", V5: "own"},
				{Ptype: "p", V0: UserSubject(48), V1: "channel", V2: "read", V3: "allow", V4: "own"},
				{Ptype: "p", V0: UserSubject(48), V1: "channel", V2: "read", V3: "allow", V4: "all"},
				{Ptype: "p", V0: RoleSubject(BuiltInRoleAdmin), V1: "channel", V2: "operate", V3: "allow", V4: "own"},
				{Ptype: "p", V0: UserSubject(50), V1: "channel", V2: "sensitive_write", V3: "allow"},
				{Ptype: "g", V0: UserSubject(99), V1: RoleSubject(BuiltInRoleAdmin)},
			}
			require.NoError(t, db.Create(&rules).Error)
			ids := make([]uint, len(rules))
			for i := range rules {
				ids[i] = rules[i].Id
			}
			for range 2 {
				require.NoError(t, Init(db))
				require.NoError(t, ReloadPolicy())
				assert.False(t, Can(42, common.RoleAdminUser, ChannelRead), "own must not fall back to the admin allow baseline")
				assert.True(t, Can(43, common.RoleAdminUser, ChannelSensitiveWrite))
				assert.False(t, Can(44, common.RoleAdminUser, ChannelSecretView))
				assert.True(t, Can(45, common.RoleAdminUser, ChannelRead))
				for _, userID := range []int{46, 47, 48} {
					assert.False(t, Can(userID, common.RoleAdminUser, ChannelRead))
				}
				assert.False(t, Can(51, common.RoleAdminUser, ChannelOperate), "reseed must not erase a scoped role restriction")
				assert.True(t, Can(50, common.RoleAdminUser, ChannelSensitiveWrite))
				assert.False(t, Can(99, common.RoleCommonUser, ChannelRead))
				var stored []model.CasbinRule
				require.NoError(t, db.Where("id IN ?", ids).Order("id").Find(&stored).Error)
				assert.Equal(t, rules, stored, "legacy rows must remain available for administrator review")
			}
		})
	}
}

func TestSetUserPermissionsStoresOnlyOverrides(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))

	require.NoError(t, SetUserPermissions(42, PermissionsMap{
		ResourceChannel: {
			ActionRead:           true,
			ActionOperate:        true,
			ActionWrite:          false,
			ActionSensitiveWrite: true,
			ActionSecretView:     false,
			"unknown":            true,
		},
		"unknown": {
			ActionRead: true,
		},
	}))

	assert.True(t, Can(42, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(42, common.RoleAdminUser, ChannelWrite))
	assert.Equal(t, PermissionsMap{
		ResourceChannel: {
			ActionRead:           true,
			ActionOperate:        true,
			ActionWrite:          false,
			ActionSensitiveWrite: true,
			ActionSecretView:     false,
		},
		ResourceTaskPlugin: {
			ActionBind: false,
		},
		ResourceAudit:      {ActionRead: false},
		ResourceSubAccount: {ActionManage: false},
	}, ExplicitUserPermissions(42))
	assert.Equal(t, PermissionsMap{
		ResourceChannel: {
			ActionSensitiveWrite: true,
			ActionWrite:          false,
		},
	}, ExplicitUserOverrides(42))

	var userPolicyCount int64
	require.NoError(t, db.Model(&model.CasbinRule{}).Where("v0 = ?", UserSubject(42)).Count(&userPolicyCount).Error)
	assert.Equal(t, int64(2), userPolicyCount)

	require.NoError(t, SetUserPermissions(42, PermissionsMap{ResourceChannel: {
		ActionRead:           true,
		ActionOperate:        true,
		ActionWrite:          true,
		ActionSensitiveWrite: false,
		ActionSecretView:     false,
	}}))
	assert.False(t, Can(42, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.Equal(t, PermissionsMap{
		ResourceChannel: {
			ActionRead:           true,
			ActionOperate:        true,
			ActionWrite:          true,
			ActionSensitiveWrite: false,
			ActionSecretView:     false,
		},
		ResourceTaskPlugin: {
			ActionBind: false,
		},
		ResourceAudit:      {ActionRead: false},
		ResourceSubAccount: {ActionManage: false},
	}, ExplicitUserPermissions(42))
	assert.Empty(t, ExplicitUserOverrides(42))
}

func TestClearUserAuthorizationRemovesOverrides(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))

	require.NoError(t, SetUserPermissions(90, PermissionsMap{ResourceChannel: {
		ActionWrite:          false,
		ActionSensitiveWrite: true,
	}}))

	assert.True(t, Can(90, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(90, common.RoleAdminUser, ChannelWrite))

	require.NoError(t, ClearUserAuthorization(90))

	assert.Empty(t, ExplicitUserOverrides(90))
	assert.True(t, Can(90, common.RoleAdminUser, ChannelRead))
	assert.True(t, Can(90, common.RoleAdminUser, ChannelWrite))
	assert.False(t, Can(90, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(90, common.RoleCommonUser, ChannelRead))
}

func TestSetUserPermissionsInTxDoesNotMutateEnforcerBeforeReload(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))

	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return SetUserPermissionsInTx(tx, 42, PermissionsMap{ResourceChannel: {
			ActionRead:           true,
			ActionOperate:        true,
			ActionWrite:          true,
			ActionSensitiveWrite: true,
			ActionSecretView:     false,
		}})
	}))

	assert.False(t, Can(42, common.RoleAdminUser, ChannelSensitiveWrite))
	require.NoError(t, ReloadPolicy())
	assert.True(t, Can(42, common.RoleAdminUser, ChannelSensitiveWrite))
}

func TestSetUserPermissionsInTxRollbackLeavesNoPolicy(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))

	tx := db.Begin()
	require.NoError(t, tx.Error)
	require.NoError(t, SetUserPermissionsInTx(tx, 43, PermissionsMap{ResourceChannel: {
		ActionSensitiveWrite: true,
	}}))
	require.NoError(t, tx.Rollback().Error)
	require.NoError(t, ReloadPolicy())

	assert.False(t, Can(43, common.RoleAdminUser, ChannelSensitiveWrite))
	var count int64
	require.NoError(t, db.Model(&model.CasbinRule{}).Where("v0 = ?", UserSubject(43)).Count(&count).Error)
	assert.Equal(t, int64(0), count)
}

func TestAdapterAddPolicyIsIdempotent(t *testing.T) {
	db := newAuthzTestDB(t)
	adapter := newGormAdapter(db)
	rule := []string{UserSubject(55), ResourceChannel, ActionSensitiveWrite, EffectAllow}

	require.NoError(t, adapter.AddPolicy("p", "p", rule))
	require.NoError(t, adapter.AddPolicy("p", "p", rule))

	var count int64
	require.NoError(t, db.Model(&model.CasbinRule{}).Where(
		"ptype = ? AND v0 = ? AND v1 = ? AND v2 = ? AND v3 = ?",
		"p",
		UserSubject(55),
		ResourceChannel,
		ActionSensitiveWrite,
		EffectAllow,
	).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestCapabilitiesUseCatalogShape(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))

	capabilities := Capabilities(7, common.RoleAdminUser)

	assert.True(t, capabilities[ResourceChannel][ActionRead])
	assert.True(t, capabilities[ResourceChannel][ActionOperate])
	assert.True(t, capabilities[ResourceChannel][ActionWrite])
	assert.False(t, capabilities[ResourceChannel][ActionSensitiveWrite])
	assert.False(t, capabilities[ResourceChannel][ActionSecretView])
	assert.False(t, capabilities[ResourceTaskPlugin][ActionBind])
}

func TestSubAccountPermissionsAreCappedByParent(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))
	require.NoError(t, db.Create(&model.User{Id: 10, Username: "parent", Role: common.RoleAdminUser, AffCode: "P10"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 11, Username: "sub", Role: common.RoleAdminUser, ParentId: 10, AffCode: "S11"}).Error)

	// Forbidden sub-account permissions (sub_account:manage, audit:read,
	// channel:secret_view) can never be granted to a sub-account, nor can
	// dormant ALLOW overrides be written when the parent lacks a permission.
	require.NoError(t, SetUserPermissions(11, PermissionsMap{
		ResourceSubAccount: {ActionManage: true},
		ResourceAudit:      {ActionRead: true},
		ResourceChannel:    {ActionSecretView: true, ActionSensitiveWrite: true},
	}))
	assert.Empty(t, ExplicitUserOverrides(11))
	assert.False(t, Can(11, common.RoleAdminUser, SubAccountManage))
	assert.False(t, Can(11, common.RoleAdminUser, AuditRead))
	assert.False(t, Can(11, common.RoleAdminUser, ChannelSecretView))
	assert.False(t, Can(11, common.RoleAdminUser, ChannelSensitiveWrite))

	require.NoError(t, SetUserPermissions(10, PermissionsMap{
		ResourceSubAccount: {ActionManage: true},
		ResourceAudit:      {ActionRead: true},
		ResourceChannel:    {ActionRead: true, ActionOperate: true, ActionWrite: true, ActionSecretView: true},
	}))
	assert.True(t, Can(10, common.RoleAdminUser, SubAccountManage))
	assert.False(t, Can(11, common.RoleAdminUser, SubAccountManage))
	assert.False(t, Can(11, common.RoleAdminUser, AuditRead))
	assert.False(t, Can(11, common.RoleAdminUser, ChannelSecretView))

	assert.True(t, Can(11, common.RoleAdminUser, ChannelWrite))
	require.NoError(t, SetUserPermissions(10, PermissionsMap{ResourceChannel: {ActionRead: true, ActionOperate: true, ActionWrite: false}}))
	assert.False(t, Can(11, common.RoleAdminUser, ChannelWrite))
	assert.False(t, Capabilities(11, common.RoleAdminUser)[ResourceChannel][ActionWrite])
	assert.True(t, Can(11, common.RoleAdminUser, ChannelRead))

	// Without a readable parent link the check fails closed.
	require.NoError(t, db.Migrator().DropTable(&model.User{}))
	assert.False(t, Can(11, common.RoleAdminUser, ChannelRead))
	assert.True(t, Can(1, common.RoleRootUser, ChannelRead))
}

func TestSubAccountInheritsChannelSupplyPermissionsFromParent(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))
	require.NoError(t, db.Create(&model.User{Id: 10, Username: "parent", Role: common.RoleAdminUser, AffCode: "P10"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 11, Username: "sub-1", Role: common.RoleAdminUser, ParentId: 10, AffCode: "S11"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 12, Username: "sub-2", Role: common.RoleAdminUser, ParentId: 10, AffCode: "S12"}).Error)

	// Without parent grants, sub-accounts lack sensitive_write and task_plugin:bind.
	assert.False(t, Can(11, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(11, common.RoleAdminUser, TaskPluginBind))

	// Granting channel-supply and non-inherited permissions to the parent lets
	// sub-accounts inherit only the allowlisted channel-supply permissions.
	require.NoError(t, SetUserPermissions(10, PermissionsMap{
		ResourceChannel: {
			ActionRead:           true,
			ActionOperate:        true,
			ActionWrite:          true,
			ActionSensitiveWrite: true,
			ActionSecretView:     true,
		},
		ResourceTaskPlugin: {ActionBind: true},
		ResourceAudit:      {ActionRead: true},
		ResourceSubAccount: {ActionManage: true},
	}))

	assert.True(t, Can(11, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.True(t, Can(11, common.RoleAdminUser, TaskPluginBind))
	assert.True(t, Capabilities(11, common.RoleAdminUser)[ResourceChannel][ActionSensitiveWrite])
	assert.True(t, Capabilities(11, common.RoleAdminUser)[ResourceTaskPlugin][ActionBind])

	assert.False(t, Can(11, common.RoleAdminUser, ChannelSecretView))
	assert.False(t, Can(11, common.RoleAdminUser, AuditRead))
	assert.False(t, Can(11, common.RoleAdminUser, SubAccountManage))
	assert.False(t, Can(11, common.RoleCommonUser, ChannelSensitiveWrite))
	assert.Empty(t, ExplicitUserOverrides(11))

	// Root can explicitly deny an inherited permission on one sub-account via
	// SetUserPermissionsInTx without affecting its parent or sibling.
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return SetUserPermissionsInTx(tx, 11, PermissionsMap{
			ResourceChannel: {
				ActionRead:           true,
				ActionOperate:        true,
				ActionWrite:          true,
				ActionSensitiveWrite: false,
				ActionSecretView:     false,
			},
			ResourceTaskPlugin: {ActionBind: false},
		})
	}))
	require.NoError(t, ReloadPolicy())
	assert.False(t, Can(11, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(11, common.RoleAdminUser, TaskPluginBind))
	assert.Equal(t, PermissionsMap{
		ResourceChannel:    {ActionSensitiveWrite: false},
		ResourceTaskPlugin: {ActionBind: false},
	}, ExplicitUserOverrides(11))
	assert.True(t, Can(10, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.True(t, Can(12, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.True(t, Can(12, common.RoleAdminUser, TaskPluginBind))

	// Re-enabling the inherited permissions clears the explicit deny overrides.
	require.NoError(t, SetUserPermissions(11, PermissionsMap{
		ResourceChannel: {
			ActionRead:           true,
			ActionOperate:        true,
			ActionWrite:          true,
			ActionSensitiveWrite: true,
			ActionSecretView:     false,
		},
		ResourceTaskPlugin: {ActionBind: true},
	}))
	assert.True(t, Can(11, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.True(t, Can(11, common.RoleAdminUser, TaskPluginBind))
	assert.Empty(t, ExplicitUserOverrides(11))

	// Revoking the permission from the parent immediately revokes it from all
	// sub-accounts as well.
	require.NoError(t, SetUserPermissions(10, PermissionsMap{
		ResourceChannel: {
			ActionRead:           true,
			ActionOperate:        true,
			ActionWrite:          true,
			ActionSensitiveWrite: false,
			ActionSecretView:     false,
		},
		ResourceTaskPlugin: {ActionBind: false},
	}))
	assert.False(t, Can(11, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(12, common.RoleAdminUser, ChannelSensitiveWrite))
	assert.False(t, Can(11, common.RoleAdminUser, TaskPluginBind))
}

func TestTaskPluginBindIsRootOnlyUntilGranted(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))

	var bindAction *ActionDefinition
	for _, resource := range Catalog() {
		if resource.Resource != ResourceTaskPlugin {
			continue
		}
		assert.Equal(t, "Task Plugin", resource.LabelKey)
		for i := range resource.Actions {
			if resource.Actions[i].Action == ActionBind {
				bindAction = &resource.Actions[i]
			}
		}
	}
	require.NotNil(t, bindAction)
	assert.Equal(t, "Bind task plugins", bindAction.LabelKey)
	assert.Equal(t, "List registered task plugins and bind them when creating or editing task plugin channels.", bindAction.DescriptionKey)
	assert.Empty(t, bindAction.DefaultRoles)

	assert.False(t, Can(2, common.RoleAdminUser, TaskPluginBind))
	assert.True(t, Can(1, common.RoleRootUser, TaskPluginBind))

	enforcer := currentEnforcer()
	require.NotNil(t, enforcer)
	_, err := enforcer.AddPolicy(RoleSubject(BuiltInRoleAdmin), ResourceTaskPlugin, ActionBind, EffectAllow)
	require.NoError(t, err)
	assert.True(t, Can(2, common.RoleAdminUser, TaskPluginBind))

	_, err = enforcer.RemovePolicy(RoleSubject(BuiltInRoleAdmin), ResourceTaskPlugin, ActionBind, EffectAllow)
	require.NoError(t, err)
	assert.False(t, Can(2, common.RoleAdminUser, TaskPluginBind))
}
