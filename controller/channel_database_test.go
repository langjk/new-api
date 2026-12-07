package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestChannelOwnershipDatabaseMatrix(t *testing.T) {
	drivers := map[string]gorm.Dialector{"sqlite": sqlite.Open(filepath.Join(t.TempDir(), "test.db"))}
	if dsn := os.Getenv("TEST_MYSQL_DSN"); dsn != "" {
		drivers["mysql"] = mysql.Open(dsn)
	}
	if dsn := os.Getenv("TEST_POSTGRES_DSN"); dsn != "" {
		drivers["postgres"] = postgres.Open(dsn)
	}
	oldDB, oldLogDB := model.DB, model.LOG_DB
	defer func() { model.DB, model.LOG_DB = oldDB, oldLogDB }()
	for name, driver := range drivers {
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			defer sqlDB.Close()
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.AuditLog{}))
			model.DB, model.LOG_DB = db, db
			supplier := "matrix-supplier"
			require.NoError(t, db.Where("username = ?", supplier).Delete(&model.AuditLog{}).Error)
			defer db.Where("username = ?", supplier).Delete(&model.AuditLog{})
			own := model.Channel{Name: "matrix-own", CreatorId: 2, Key: "hidden"}
			foreign := model.Channel{Name: "matrix-foreign", CreatorId: 3, Key: "hidden"}
			require.NoError(t, db.Create(&own).Error)
			require.NoError(t, db.Create(&foreign).Error)
			defer db.Delete(&own)
			defer db.Delete(&foreign)
			var found []model.Channel
			require.NoError(t, applyChannelOwnerFilter(db.Model(&model.Channel{}), common.RoleAdminUser, 2).Find(&found).Error)
			require.Len(t, found, 1)
			assert.Equal(t, own.Id, found[0].Id)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/1", nil)
			ctx.Set("id", 2)
			ctx.Set("username", supplier)
			ctx.Set("role", common.RoleAdminUser)
			assert.True(t, callerOwnsChannels(ctx, own.Id))
			assert.False(t, callerOwnsChannels(ctx, foreign.Id))

			// The probe of another supplier's channel is a security event that
			// root finds through the supplier-role audit filter.
			filter := model.AuditLogFilter{Username: supplier, ActorRole: common.RoleAdminUser}
			logs, total, err := model.GetAuditLogs(filter, 0, 10, common.RoleRootUser)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			assert.Equal(t, "authz.denied", logs[0].Action)
			assert.False(t, logs[0].Success)
			require.NotNil(t, logs[0].Other.Op)
			reason, err := common.Marshal(logs[0].Other.Op.Params["reason"])
			require.NoError(t, err)
			assert.JSONEq(t, `"channel_not_owned"`, string(reason))
			filter.ActorRole = common.RoleRootUser
			_, total, err = model.GetAuditLogs(filter, 0, 10, common.RoleRootUser)
			require.NoError(t, err)
			assert.Zero(t, total)

			// Sub-accounts: parent owns sub and the soft-deleted removed;
			// other owns sibling. Users get generated ids, so the checks are
			// confined to the channels created here.
			names := []string{"matrix-parent", "matrix-other", "matrix-sub", "matrix-sibling", "matrix-removed"}
			require.NoError(t, db.Unscoped().Where("username IN ?", names).Delete(&model.User{}).Error)
			defer db.Unscoped().Where("username IN ?", names).Delete(&model.User{})
			require.NoError(t, db.Where("username IN ?", names).Delete(&model.AuditLog{}).Error)
			defer db.Where("username IN ?", names).Delete(&model.AuditLog{})
			parent := model.User{Username: "matrix-parent", Role: common.RoleAdminUser, AffCode: "MXPAR1"}
			other := model.User{Username: "matrix-other", Role: common.RoleAdminUser, AffCode: "MXOTH1"}
			require.NoError(t, db.Create(&parent).Error)
			require.NoError(t, db.Create(&other).Error)
			sub := model.User{Username: "matrix-sub", Role: common.RoleAdminUser, ParentId: parent.Id, AffCode: "MXSUB1"}
			sibling := model.User{Username: "matrix-sibling", Role: common.RoleAdminUser, ParentId: other.Id, AffCode: "MXSIB1"}
			removed := model.User{Username: "matrix-removed", Role: common.RoleAdminUser, ParentId: parent.Id, AffCode: "MXDEL1"}
			require.NoError(t, db.Create(&sub).Error)
			require.NoError(t, db.Create(&sibling).Error)
			require.NoError(t, db.Create(&removed).Error)
			require.NoError(t, db.Delete(&removed).Error)
			parentChannel := model.Channel{Name: "matrix-parent-channel", CreatorId: parent.Id, Key: "hidden"}
			subChannel := model.Channel{Name: "matrix-sub-channel", CreatorId: sub.Id, Key: "hidden"}
			siblingChannel := model.Channel{Name: "matrix-sibling-channel", CreatorId: sibling.Id, Key: "hidden"}
			removedChannel := model.Channel{Name: "matrix-removed-channel", CreatorId: removed.Id, Key: "hidden"}
			for _, channel := range []*model.Channel{&parentChannel, &subChannel, &siblingChannel, &removedChannel} {
				require.NoError(t, db.Create(channel).Error)
				defer db.Delete(channel)
			}
			created := []int{parentChannel.Id, subChannel.Id, siblingChannel.Id, removedChannel.Id}

			var visible []int
			require.NoError(t, applyChannelOwnerFilter(db.Model(&model.Channel{}).Where("id IN ?", created), common.RoleAdminUser, parent.Id).Order("id").Pluck("id", &visible).Error)
			assert.Equal(t, []int{parentChannel.Id, subChannel.Id, removedChannel.Id}, visible)
			visible = nil
			require.NoError(t, applyChannelOwnerFilter(db.Model(&model.Channel{}).Where("id IN ?", created), common.RoleAdminUser, sub.Id).Pluck("id", &visible).Error)
			assert.Equal(t, []int{subChannel.Id}, visible)
			owners, err := model.SupervisedUserIDs(parent.Id)
			require.NoError(t, err)
			assert.ElementsMatch(t, []int{parent.Id, sub.Id, removed.Id}, owners)
			owners, err = model.SupervisedUserIDs(sub.Id)
			require.NoError(t, err)
			assert.Equal(t, []int{sub.Id}, owners)

			// The parent reads and toggles its sub-accounts' channels but
			// cannot edit them, and never reaches another supplier's
			// sub-account; a sub-account reaches only its own channels.
			parentCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
			parentCtx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/1", nil)
			parentCtx.Set("id", parent.Id)
			parentCtx.Set("username", parent.Username)
			parentCtx.Set("role", common.RoleAdminUser)
			assert.True(t, callerSupervisesChannels(parentCtx, parentChannel.Id, subChannel.Id, removedChannel.Id))
			assert.False(t, callerOwnsChannels(parentCtx, subChannel.Id))
			assert.False(t, callerSupervisesChannels(parentCtx, siblingChannel.Id))
			subCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
			subCtx.Request = httptest.NewRequest(http.MethodGet, "/api/channel/1", nil)
			subCtx.Set("id", sub.Id)
			subCtx.Set("username", sub.Username)
			subCtx.Set("role", common.RoleAdminUser)
			assert.True(t, callerOwnsChannels(subCtx, subChannel.Id))
			assert.False(t, callerSupervisesChannels(subCtx, parentChannel.Id))
			assert.False(t, callerSupervisesChannels(subCtx, removedChannel.Id))
		})
	}
}
