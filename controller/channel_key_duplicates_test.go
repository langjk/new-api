package controller

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TEST_CHANNEL_SQL_DSN runs the same API contract against an isolated MySQL or
// PostgreSQL database; the default is a real temporary SQLite database.
func TestChannelKeyDuplicatesDatabase(t *testing.T) {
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
	common.IsMasterNode = false
	common.RedisEnabled = false
	common.SQLitePath = filepath.Join(t.TempDir(), "key-duplicates.db")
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

	tag, otherURL := "duplicate-test", "https://different.example"
	channels := []model.Channel{
		{Name: "own-shared", Key: "duplicate-secret", CreatorId: 2, Type: 1, Tag: &tag},
		{Name: "foreign-private-name", Key: "duplicate-secret", CreatorId: 3, Type: 14, BaseURL: &otherURL, Status: 2},
		{Name: "own-case-sensitive", Key: "Duplicate-secret", CreatorId: 2, Tag: &tag},
		{Name: "empty-one", Key: "", CreatorId: 2},
		{Name: "empty-two", Key: " \r\n ", CreatorId: 2},
		{Name: "own-multi", Key: "legacy-key\nlegacy-key\nlegacy-shared", CreatorId: 2, ChannelInfo: model.ChannelInfo{IsMultiKey: true}},
		{Name: "legacy-match", Key: " legacy-shared\r\n", CreatorId: 3},
		{Name: "self-repeat-only", Key: "only-here\nonly-here", CreatorId: 2, ChannelInfo: model.ChannelInfo{IsMultiKey: true}},
		{Name: "json-single", Key: "{\n  \"private_key\": \"json-secret\"\n}", CreatorId: 2},
		{Name: "json-line-not-key", Key: `"private_key": "json-secret"`, CreatorId: 3},
	}
	require.NoError(t, db.Create(&channels).Error)
	t.Cleanup(func() { require.NoError(t, db.Delete(&channels).Error) })

	for _, tc := range []struct {
		name, query string
		handler     gin.HandlerFunc
		role        int
		count       int
	}{
		{"list finds disabled foreign match without exposing owner", "?page_size=100", GetAllChannels, common.RoleCommonUser, 7},
		{"admin remains owner restricted", "?page_size=100", GetAllChannels, common.RoleAdminUser, 7},
		{"root sees both matching channels", "?page_size=100", GetAllChannels, common.RoleRootUser, 10},
		{"search checks beyond filtered results", "?keyword=own-shared", SearchChannels, common.RoleCommonUser, 1},
		{"tag list checks untagged foreign channel", "?tag_mode=true", GetAllChannels, common.RoleCommonUser, 2},
		{"tag search checks untagged foreign channel", "?tag_mode=true", SearchChannels, common.RoleCommonUser, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest("GET", "/api/channel/"+tc.query, nil)
			ctx.Set("id", 2)
			ctx.Set("role", tc.role)
			tc.handler(ctx)
			var response struct {
				Success bool `json:"success"`
				Data    struct {
					Items []struct {
						ID           int    `json:"id"`
						Key          string `json:"key"`
						Duplicate    *bool  `json:"key_duplicate"`
						DuplicateIDs []int  `json:"key_duplicate_ids"`
					} `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success, recorder.Body.String())
			require.Len(t, response.Data.Items, tc.count)
			for _, item := range response.Data.Items {
				require.Empty(t, item.Key)
				require.NotNil(t, item.Duplicate, "duplicate result must be explicit")
				want := item.ID == channels[0].Id || item.ID == channels[1].Id || item.ID == channels[5].Id || item.ID == channels[6].Id
				require.Equal(t, want, *item.Duplicate, "channel %d", item.ID)
				if tc.role < common.RoleRootUser {
					require.Empty(t, item.DuplicateIDs, "foreign matching IDs must remain hidden")
				} else if item.ID == channels[0].Id {
					require.Equal(t, []int{channels[1].Id}, item.DuplicateIDs)
				} else if item.ID == channels[1].Id {
					require.Equal(t, []int{channels[0].Id}, item.DuplicateIDs)
				}
			}
			require.NotContains(t, recorder.Body.String(), "duplicate-secret")
			require.NotContains(t, recorder.Body.String(), "legacy-shared")
			if tc.role < common.RoleRootUser {
				require.NotContains(t, recorder.Body.String(), "foreign-private-name")
			}
		})
	}

	readDuplicate := func(t *testing.T, id int) bool {
		t.Helper()
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest("GET", fmt.Sprintf("/api/channel/%d", id), nil)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(id)}}
		ctx.Set("id", 2)
		ctx.Set("role", common.RoleCommonUser)
		GetChannel(ctx)
		var response struct {
			Success bool `json:"success"`
			Data    struct {
				Duplicate *bool `json:"key_duplicate"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		require.True(t, response.Success, recorder.Body.String())
		require.NotNil(t, response.Data.Duplicate)
		require.NotContains(t, recorder.Body.String(), "duplicate-secret")
		return *response.Data.Duplicate
	}

	t.Run("matching IDs are unique ordered owner scoped and cannot be forged", func(t *testing.T) {
		own := []model.Channel{
			{Name: "own-match-one", Key: "duplicate-secret", CreatorId: 2},
			{Name: "own-match-two", Key: "duplicate-secret\nduplicate-secret", CreatorId: 2, ChannelInfo: model.ChannelInfo{IsMultiKey: true}},
		}
		require.NoError(t, db.Create(&own).Error)
		defer func() { require.NoError(t, db.Delete(&own).Error) }()
		for _, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest("GET", fmt.Sprintf("/api/channel/%d", channels[0].Id), nil)
			ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channels[0].Id)}}
			ctx.Set("id", 2)
			ctx.Set("role", role)
			GetChannel(ctx)
			var body struct {
				Success bool          `json:"success"`
				Data    model.Channel `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			require.True(t, body.Success)
			want := []int{own[0].Id, own[1].Id}
			if role == common.RoleRootUser {
				want = append([]int{channels[1].Id}, want...)
			}
			require.Equal(t, want, body.Data.KeyDuplicateIDs)
		}
		response := putUpdateChannel(t, 1, common.RoleRootUser,
			fmt.Sprintf(`{"id":%d,"key_duplicate_ids":[999999]}`, channels[0].Id))
		var body struct {
			Success bool          `json:"success"`
			Data    model.Channel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		require.True(t, body.Success, response.Body.String())
		require.Equal(t, []int{channels[1].Id, own[0].Id, own[1].Id}, body.Data.KeyDuplicateIDs)
		require.NoError(t, db.Model(&own[0]).Update("key", "no-longer-shared").Error)
		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&channels[0]}, 2, false))
		require.Equal(t, []int{own[1].Id}, channels[0].KeyDuplicateIDs)
	})

	t.Run("legacy JSON array members match whole single credentials", func(t *testing.T) {
		legacy := model.Channel{Name: "legacy-json-array", Key: "[" + channels[8].Key + "]", CreatorId: 3, ChannelInfo: model.ChannelInfo{IsMultiKey: true}}
		require.NoError(t, db.Create(&legacy).Error)
		t.Cleanup(func() { require.NoError(t, db.Delete(&legacy).Error) })
		require.True(t, readDuplicate(t, channels[8].Id))
		require.NoError(t, db.Delete(&legacy).Error)
		require.False(t, readDuplicate(t, channels[8].Id))
	})
	t.Run("submitted duplicate flags cannot override the database comparison", func(t *testing.T) {
		for _, tc := range []struct {
			id   int
			sent bool
			want bool
		}{{channels[0].Id, false, true}, {channels[2].Id, true, false}} {
			response := putUpdateChannel(t, 1, common.RoleRootUser, fmt.Sprintf(`{"id":%d,"key_duplicate":%t}`, tc.id, tc.sent))
			var body struct {
				Success bool `json:"success"`
				Data    struct {
					Duplicate *bool `json:"key_duplicate"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			require.True(t, body.Success, response.Body.String())
			require.NotNil(t, body.Data.Duplicate)
			require.Equal(t, tc.want, *body.Data.Duplicate)
			require.Equal(t, tc.want, readDuplicate(t, tc.id))
		}
	})
	t.Run("edits and deletes remove obsolete duplicate markers", func(t *testing.T) {
		require.True(t, readDuplicate(t, channels[0].Id))
		require.NoError(t, db.Model(&channels[1]).Update("key", "different-key").Error)
		require.False(t, readDuplicate(t, channels[0].Id))
		require.NoError(t, db.Model(&channels[1]).Update("key", "duplicate-secret").Error)
		require.True(t, readDuplicate(t, channels[0].Id))
		require.NoError(t, db.Delete(&channels[1]).Error)
		require.False(t, readDuplicate(t, channels[0].Id))
	})
	t.Run("batch inserts mark both newly saved duplicates", func(t *testing.T) {
		batch := []model.Channel{
			{Name: "batch-one", Key: "batch-duplicate", CreatorId: 2, Models: "gpt-test"},
			{Name: "batch-two", Key: "batch-duplicate", CreatorId: 2, Models: "gpt-test"},
		}
		require.NoError(t, model.BatchInsertChannels(batch))
		t.Cleanup(func() {
			require.NoError(t, db.Where("name IN ?", []string{"batch-one", "batch-two"}).Delete(&model.Channel{}).Error)
		})
		var saved []model.Channel
		require.NoError(t, db.Where("name IN ?", []string{"batch-one", "batch-two"}).Find(&saved).Error)
		require.Len(t, saved, 2)
		for _, channel := range saved {
			require.True(t, readDuplicate(t, channel.Id))
			require.Equal(t, "default", channel.Group)
		}
	})
}
