package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newTokenAutoGroupsContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	return ctx
}

func TestSetupContextForTokenPreservesCustomAutoGroupsOrder(t *testing.T) {
	ctx := newTokenAutoGroupsContext()
	token := &model.Token{Id: 1, UserId: 2, AutoGroups: `["vip","default"]`}

	require.NoError(t, SetupContextForToken(ctx, token))
	value, ok := common.GetContextKey(ctx, constant.ContextKeyTokenAutoGroups)
	require.True(t, ok)
	assert.Equal(t, []string{"vip", "default"}, value)
}

func TestSetupContextForTokenTreatsStoredEmptyArrayAsInheritance(t *testing.T) {
	ctx := newTokenAutoGroupsContext()
	token := &model.Token{Id: 1, UserId: 2, AutoGroups: `[]`}

	require.NoError(t, SetupContextForToken(ctx, token))
	_, ok := common.GetContextKey(ctx, constant.ContextKeyTokenAutoGroups)
	assert.False(t, ok)
}

func TestSetupContextForTokenMalformedAutoGroupsFailsClosed(t *testing.T) {
	ctx := newTokenAutoGroupsContext()
	token := &model.Token{Id: 1, UserId: 2, AutoGroups: `not-json`}

	require.NoError(t, SetupContextForToken(ctx, token))
	value, ok := common.GetContextKey(ctx, constant.ContextKeyTokenAutoGroups)
	require.True(t, ok)
	assert.Equal(t, []string{}, value)
}

func TestSetupContextForTokenChannelPinRequiresRoot(t *testing.T) {
	originalDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	model.DB = db
	t.Cleanup(func() { model.DB = originalDB })

	commonUser := model.User{Username: "pin-user", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "pin-user"}
	adminUser := model.User{Username: "pin-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AffCode: "pin-admin"}
	rootUser := model.User{Username: "pin-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AffCode: "pin-root"}
	require.NoError(t, db.Create(&commonUser).Error)
	require.NoError(t, db.Create(&adminUser).Error)
	require.NoError(t, db.Create(&rootUser).Error)

	for _, tc := range []struct {
		name    string
		userID  int
		allowed bool
	}{
		{name: "common user forbidden", userID: commonUser.Id, allowed: false},
		{name: "non-root admin forbidden", userID: adminUser.Id, allowed: false},
		{name: "root allowed", userID: rootUser.Id, allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			rec := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(rec)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			err := SetupContextForToken(ctx, &model.Token{Id: 1, UserId: tc.userID}, "tokenkey", "42")
			if tc.allowed {
				require.NoError(t, err)
				pin, pinned, _ := service.GetChannelConstraints(ctx).ResolvedPin()
				require.True(t, pinned)
				assert.Equal(t, 42, pin.ChannelId)
			} else {
				require.Error(t, err)
				assert.Equal(t, http.StatusForbidden, rec.Code)
				_, pinned, _ := service.GetChannelConstraints(ctx).ResolvedPin()
				assert.False(t, pinned)
			}
		})
	}
}
