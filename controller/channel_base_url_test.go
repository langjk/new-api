package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Run against a temporary SQLite file, or a disposable MySQL/PostgreSQL
// database supplied through TEST_CHANNEL_SQL_DSN.
func TestChannelBaseURLImmutableDatabase(t *testing.T) {
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldMaster, oldPath, oldRedis := common.IsMasterNode, common.SQLitePath, common.RedisEnabled
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.IsMasterNode, common.SQLitePath, common.RedisEnabled = oldMaster, oldPath, oldRedis
	})
	t.Setenv("SQL_DSN", os.Getenv("TEST_CHANNEL_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode, common.RedisEnabled = false, false
	common.SQLitePath = filepath.Join(t.TempDir(), "base-url.db")
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.AuditLog{}, &model.Log{}, &model.User{}))
	versionQuery := "SELECT VERSION()"
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database=%s version=%s", common.MainDatabaseType(), version)

	const original = "https://saved.example/path/"
	for _, tc := range []struct {
		name, field string
		role, owner int
		allowed     bool
	}{
		{"root cannot replace", `,"base_url":"https://changed.example"`, common.RoleRootUser, 2, false},
		{"admin cannot replace", `,"base_url":"https://changed.example"`, common.RoleAdminUser, 2, false},
		{"user cannot replace", `,"base_url":"https://changed.example"`, common.RoleCommonUser, 2, false},
		{"cannot clear", `,"base_url":""`, common.RoleRootUser, 2, false},
		{"cannot clear with null", `,"base_url":null`, common.RoleRootUser, 2, false},
		{"cannot normalize trailing slash", `,"base_url":"https://saved.example/path"`, common.RoleRootUser, 2, false},
		{"mixed case JSON cannot bypass", `,"BASE_URL":"https://changed.example"`, common.RoleRootUser, 2, false},
		{"mixed case null cannot bypass", `,"BASE_URL":null`, common.RoleRootUser, 2, false},
		{"omitted keeps address", "", common.RoleCommonUser, 2, true},
		{"same address permits other edits", `,"base_url":"https://saved.example/path/"`, common.RoleAdminUser, 2, true},
		{"another owner remains inaccessible", `,"base_url":"https://changed.example"`, common.RoleAdminUser, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channel := model.Channel{Name: "before", CreatorId: tc.owner, Type: 1, Status: 2, Models: "model", Group: "default", Key: "test-only", BaseURL: common.GetPointer(original)}
			require.NoError(t, channel.Insert())
			t.Cleanup(func() { require.NoError(t, channel.Delete()) })
			body := fmt.Sprintf(`{"id":%d,"name":"after"%s}`, channel.Id, tc.field)
			response := updateBaseURLTestChannel(t, tc.role, body)
			assert.Equal(t, tc.allowed, response["success"])
			if !tc.allowed {
				message := "Base URL cannot be changed after channel creation"
				if tc.owner != 2 {
					message = "Channel does not exist"
				}
				assert.Equal(t, message, response["message"])
			}
			stored, err := model.GetChannelById(channel.Id, true)
			require.NoError(t, err)
			assert.Equal(t, original, *stored.BaseURL)
			expectedName := "before"
			if tc.allowed {
				expectedName = "after"
			}
			assert.Equal(t, expectedName, stored.Name, "rejected edits must not partially save")
			assert.Equal(t, 2, stored.Status)
		})
	}

	t.Run("legacy empty and null addresses remain locked", func(t *testing.T) {
		for _, empty := range []*string{common.GetPointer(""), nil} {
			channel := model.Channel{Name: "legacy", CreatorId: 2, Type: 1, Models: "model", Group: "default", BaseURL: empty}
			require.NoError(t, channel.Insert())
			t.Cleanup(func() { require.NoError(t, channel.Delete()) })
			if empty == nil {
				// A historical NULL cannot be produced by the current create default.
				require.NoError(t, db.Table("channels").Where("id = ?", channel.Id).Update("base_url", nil).Error)
			}
			body := fmt.Sprintf(`{"id":%d,"base_url":"https://changed.example"}`, channel.Id)
			assert.Equal(t, false, updateBaseURLTestChannel(t, common.RoleRootUser, body)["success"])
			body = fmt.Sprintf(`{"id":%d,"name":"renamed"}`, channel.Id)
			assert.Equal(t, true, updateBaseURLTestChannel(t, common.RoleRootUser, body)["success"])
			stored, err := model.GetChannelById(channel.Id, true)
			require.NoError(t, err)
			assert.Equal(t, empty, stored.BaseURL)
		}
	})

	t.Run("single and batch creation still accept addresses", func(t *testing.T) {
		for _, mode := range []string{"single", "batch"} {
			body := fmt.Sprintf(`{"mode":%q,"channel":{"type":1,"name":%q,"key":"test-key-a\ntest-key-b","models":"model","base_url":%q}}`, mode, mode, original)
			response := postAddChannel(t, 2, common.RoleRootUser, body)
			var result map[string]any
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.Equal(t, true, result["success"], response.Body.String())
			var rows []model.Channel
			require.NoError(t, db.Where("name = ?", mode).Find(&rows).Error)
			t.Cleanup(func() {
				for _, row := range rows {
					require.NoError(t, row.Delete())
				}
			})
			count := 1
			if mode == "batch" {
				count = 2
			}
			require.Len(t, rows, count)
			for _, row := range rows {
				assert.Equal(t, original, *row.BaseURL)
				assert.Equal(t, "default", row.Group)
			}
		}
	})

	t.Run("generic saves and repeated migration preserve the original address", func(t *testing.T) {
		channel := model.Channel{Name: "model", CreatorId: 2, Type: 14, Models: "model", Group: "default", BaseURL: common.GetPointer(original)}
		require.NoError(t, channel.Insert())
		t.Cleanup(func() { require.NoError(t, channel.Delete()) })
		for _, operation := range []func() error{
			channel.Update,
			func() error { return db.Save(&channel).Error },
			func() error {
				return db.Model(&channel).Updates(map[string]any{"base_url": "https://changed.example", "name": "after"}).Error
			},
		} {
			channel.BaseURL = common.GetPointer("https://changed.example")
			require.NoError(t, operation())
			stored, err := model.GetChannelById(channel.Id, true)
			require.NoError(t, err)
			assert.Equal(t, original, *stored.BaseURL)
		}
		for range 2 {
			require.NoError(t, db.AutoMigrate(&model.Channel{}))
			stored, err := model.GetChannelById(channel.Id, true)
			require.NoError(t, err)
			assert.Equal(t, original, *stored.BaseURL)
			assert.Equal(t, "after", stored.Name)
		}
	})
}

func updateBaseURLTestChannel(t *testing.T, role int, body string) map[string]any {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Set("id", 2)
	context.Set("role", role)
	context.Request = httptest.NewRequest(http.MethodPut, "/api/channel", strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	UpdateChannel(context)
	require.Equal(t, http.StatusOK, recorder.Code)
	var result map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
	return result
}
