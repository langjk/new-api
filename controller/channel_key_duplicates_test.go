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
	"gorm.io/gorm"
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

	users := []model.User{{Id: 2, Username: "uploader-alice", AffCode: "alice", DisplayName: "Not the username", Email: "private-alice@example.test", Password: "secret-hash"}, {Id: 3, Username: "uploader-bob", AffCode: "bob"}}
	require.NoError(t, db.Create(&users).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&users).Error) })

	tag, otherURL := "duplicate-test", "https://different.example"
	channels := []model.Channel{
		{Name: "own-shared", Key: "duplicate-secret", CreatorId: 2, Type: 1, Tag: &tag},
		{Name: "foreign-private-name", Key: "duplicate-secret", CreatorId: 3, Type: 1, BaseURL: &otherURL, Status: 2},
		{Name: "own-case-sensitive", Key: "Duplicate-secret", CreatorId: 2, Type: 1, Tag: &tag},
		{Name: "empty-one", Key: "", CreatorId: 2},
		{Name: "empty-two", Key: " \r\n ", CreatorId: 2},
		{Name: "own-multi", Key: "legacy-key\nlegacy-key\nlegacy-shared", CreatorId: 2, ChannelInfo: model.ChannelInfo{IsMultiKey: true}},
		{Name: "legacy-match", Key: " legacy-shared\r\n", CreatorId: 3},
		{Name: "self-repeat-only", Key: "only-here\nonly-here", CreatorId: 2, ChannelInfo: model.ChannelInfo{IsMultiKey: true}},
		{Name: "json-single", Key: "{\n  \"private_key\": \"json-secret\"\n}", CreatorId: 2},
		{Name: "json-line-not-key", Key: `"private_key": "json-secret"`, CreatorId: 3},
		{Name: "different-type-same-key", Key: "duplicate-secret", CreatorId: 3, Type: 14},
	}
	require.NoError(t, db.Create(&channels).Error)
	t.Cleanup(func() { require.NoError(t, db.Delete(&channels).Error) })

	for _, tc := range []struct {
		name, query string
		handler     gin.HandlerFunc
		role        int
		count       int
	}{
		{"common user receives no duplicate markers", "?page_size=100", GetAllChannels, common.RoleCommonUser, 7},
		{"admin receives no duplicate markers", "?page_size=100", GetAllChannels, common.RoleAdminUser, 7},
		{"root sees all matching channels", "?page_size=100", GetAllChannels, common.RoleRootUser, 11},
		{"root search checks beyond filtered results", "?keyword=own-shared", SearchChannels, common.RoleRootUser, 1},
		{"admin search receives no duplicate markers", "?keyword=own-shared", SearchChannels, common.RoleAdminUser, 1},
		{"root tag list checks untagged foreign channel", "?tag_mode=true", GetAllChannels, common.RoleRootUser, 2},
		{"root tag search checks untagged foreign channel", "?tag_mode=true", SearchChannels, common.RoleRootUser, 2},
		{"admin tag list receives no duplicate markers", "?tag_mode=true", GetAllChannels, common.RoleAdminUser, 2},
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
						ID              int                            `json:"id"`
						CreatorUsername string                         `json:"creator_username"`
						Key             string                         `json:"key"`
						Duplicate       *bool                          `json:"key_duplicate"`
						DuplicateIDs    []int                          `json:"key_duplicate_ids"`
						Duplicates      []model.ChannelKeyDuplicateRef `json:"key_duplicates"`
					} `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success, recorder.Body.String())
			require.Len(t, response.Data.Items, tc.count)
			for _, item := range response.Data.Items {
				wantUsername := "uploader-alice"
				if item.ID == channels[1].Id || item.ID == channels[6].Id || item.ID == channels[9].Id || item.ID == channels[10].Id {
					wantUsername = "uploader-bob"
				}
				require.Equal(t, wantUsername, item.CreatorUsername)
				require.Empty(t, item.Key)
				require.NotNil(t, item.Duplicate, "duplicate result must be explicit")
				want := tc.role >= common.RoleRootUser && (item.ID == channels[0].Id || item.ID == channels[1].Id || item.ID == channels[5].Id || item.ID == channels[6].Id)
				require.Equal(t, want, *item.Duplicate, "channel %d", item.ID)
				if tc.role < common.RoleRootUser {
					require.Empty(t, item.DuplicateIDs, "non-root callers must not receive duplicate IDs")
					require.Empty(t, item.Duplicates, "non-root callers must not receive duplicate owners")
				} else if item.ID == channels[0].Id {
					require.Equal(t, []int{channels[1].Id}, item.DuplicateIDs)
					require.Equal(t, []model.ChannelKeyDuplicateRef{{Id: channels[1].Id, CreatorUsername: "uploader-bob"}}, item.Duplicates)
				} else if item.ID == channels[1].Id {
					require.Equal(t, []int{channels[0].Id}, item.DuplicateIDs)
					require.Equal(t, []model.ChannelKeyDuplicateRef{{Id: channels[0].Id, CreatorUsername: "uploader-alice"}}, item.Duplicates)
				} else if item.ID == channels[10].Id {
					require.Empty(t, item.DuplicateIDs, "different channel type with same key must not be marked duplicate")
					require.Empty(t, item.Duplicates)
				}
			}
			require.NotContains(t, recorder.Body.String(), "private-alice@example.test")
			require.NotContains(t, recorder.Body.String(), "secret-hash")
			require.NotContains(t, recorder.Body.String(), "Not the username")
			require.NotContains(t, recorder.Body.String(), "duplicate-secret")
			require.NotContains(t, recorder.Body.String(), "legacy-shared")
			if tc.role < common.RoleRootUser {
				require.NotContains(t, recorder.Body.String(), "uploader-bob")
				require.NotContains(t, recorder.Body.String(), "foreign-private-name")
			}
		})
	}

	t.Run("creator username is live read only and absent for missing or deleted users", func(t *testing.T) {
		response := putUpdateChannel(t, 1, common.RoleRootUser,
			fmt.Sprintf(`{"id":%d,"creator_username":"forged","creator_id":3}`, channels[0].Id))
		var body struct {
			Success bool          `json:"success"`
			Data    model.Channel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		require.True(t, body.Success, response.Body.String())
		require.Equal(t, 2, body.Data.CreatorId)
		require.Equal(t, "uploader-alice", body.Data.CreatorUsername)
		require.False(t, db.Migrator().HasColumn(&model.Channel{}, "creator_username"))
		require.NoError(t, db.Model(&users[0]).Update("username", "renamed-uploader").Error)
		defer func() { require.NoError(t, db.Model(&users[0]).Update("username", "uploader-alice").Error) }()
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest("GET", fmt.Sprintf("/api/channel/%d", channels[0].Id), nil)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(channels[0].Id)}}
		ctx.Set("id", 2)
		ctx.Set("role", common.RoleCommonUser)
		GetChannel(ctx)
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
		require.True(t, body.Success)
		require.Equal(t, "renamed-uploader", body.Data.CreatorUsername)
		deleted := model.User{Username: "deleted-uploader", AffCode: "deleted"}
		require.NoError(t, db.Create(&deleted).Error)
		require.NoError(t, db.Delete(&deleted).Error)
		defer func() { require.NoError(t, db.Unscoped().Delete(&deleted).Error) }()
		rows := []*model.Channel{nil, {CreatorId: 0, CreatorUsername: "stale", CreatorParentUsername: "stale-parent"}, {CreatorId: 999999, CreatorUsername: "stale", CreatorParentUsername: "stale-parent"}, {CreatorId: deleted.Id, CreatorUsername: "stale", CreatorParentUsername: "stale-parent"}}
		require.NoError(t, model.AnnotateChannelCreators(rows))
		for _, row := range rows[1:] {
			require.Empty(t, row.CreatorUsername)
			require.Empty(t, row.CreatorParentUsername)
		}
	})

	t.Run("sub-account channels annotate parent vendor and scope creator_parents", func(t *testing.T) {
		subAlice := model.User{Id: 4, Username: "sub-alice", Role: common.RoleAdminUser, ParentId: 2, AffCode: "sub-alice"}
		subBob := model.User{Id: 5, Username: "sub-bob", Role: common.RoleAdminUser, ParentId: 3, AffCode: "sub-bob"}
		require.NoError(t, db.Create(&[]model.User{subAlice, subBob}).Error)
		t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&[]model.User{subAlice, subBob}).Error) })

		subChannels := []model.Channel{
			{Name: "sub-alice-chan", Key: "sub-alice-key", CreatorId: subAlice.Id},
			{Name: "sub-bob-chan", Key: "sub-bob-key", CreatorId: subBob.Id},
		}
		require.NoError(t, db.Create(&subChannels).Error)
		t.Cleanup(func() { require.NoError(t, db.Delete(&subChannels).Error) })

		for _, tc := range []struct {
			name        string
			query       string
			handler     gin.HandlerFunc
			callerID    int
			role        int
			wantParents map[string]string
			wantItems   map[int][2]string
		}{
			{
				name:        "root list includes all parent links",
				query:       "?page_size=100",
				handler:     GetAllChannels,
				callerID:    1,
				role:        common.RoleRootUser,
				wantParents: map[string]string{"sub-alice": "uploader-alice", "sub-bob": "uploader-bob"},
				wantItems: map[int][2]string{
					channels[0].Id:    {"uploader-alice", ""},
					subChannels[0].Id: {"sub-alice", "uploader-alice"},
					subChannels[1].Id: {"sub-bob", "uploader-bob"},
				},
			},
			{
				name:        "parent supplier sees own and sub-account links only",
				query:       "?page_size=100",
				handler:     GetAllChannels,
				callerID:    2,
				role:        common.RoleAdminUser,
				wantParents: map[string]string{"sub-alice": "uploader-alice"},
				wantItems: map[int][2]string{
					channels[0].Id:    {"uploader-alice", ""},
					subChannels[0].Id: {"sub-alice", "uploader-alice"},
				},
			},
			{
				name:        "search filtering only sub-account still resolves parent username",
				query:       "?creator_username=sub-alice&page_size=100",
				handler:     SearchChannels,
				callerID:    4,
				role:        common.RoleAdminUser,
				wantParents: map[string]string{"sub-alice": "uploader-alice"},
				wantItems: map[int][2]string{
					subChannels[0].Id: {"sub-alice", "uploader-alice"},
				},
			},
			{
				name:        "filtering by parent vendor includes sub-account channels",
				query:       "?creator_username=uploader-alice&page_size=100",
				handler:     SearchChannels,
				callerID:    1,
				role:        common.RoleRootUser,
				wantParents: map[string]string{"sub-alice": "uploader-alice", "sub-bob": "uploader-bob"},
				wantItems: map[int][2]string{
					channels[0].Id:    {"uploader-alice", ""},
					subChannels[0].Id: {"sub-alice", "uploader-alice"},
				},
			},
			{
				name:        "filtering by primary vendor returns parent and sub-account channels",
				query:       "?creator_parent_username=uploader-alice&page_size=100",
				handler:     GetAllChannels,
				callerID:    1,
				role:        common.RoleRootUser,
				wantParents: map[string]string{"sub-alice": "uploader-alice", "sub-bob": "uploader-bob"},
				wantItems: map[int][2]string{
					channels[0].Id:    {"uploader-alice", ""},
					subChannels[0].Id: {"sub-alice", "uploader-alice"},
				},
			},
			{
				name:        "combining primary and secondary vendor narrows to that sub-account",
				query:       "?creator_parent_username=uploader-alice&creator_username=sub-alice&page_size=100",
				handler:     SearchChannels,
				callerID:    1,
				role:        common.RoleRootUser,
				wantParents: map[string]string{"sub-alice": "uploader-alice", "sub-bob": "uploader-bob"},
				wantItems: map[int][2]string{
					subChannels[0].Id: {"sub-alice", "uploader-alice"},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(recorder)
				ctx.Request = httptest.NewRequest("GET", "/api/channel/"+tc.query, nil)
				ctx.Set("id", tc.callerID)
				ctx.Set("role", tc.role)
				tc.handler(ctx)
				var response struct {
					Success bool `json:"success"`
					Data    struct {
						Items          []*model.Channel  `json:"items"`
						CreatorParents map[string]string `json:"creator_parents"`
					} `json:"data"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				require.True(t, response.Success, recorder.Body.String())
				require.Equal(t, tc.wantParents, response.Data.CreatorParents)
				byID := make(map[int]*model.Channel, len(response.Data.Items))
				for _, item := range response.Data.Items {
					byID[item.Id] = item
				}
				for id, want := range tc.wantItems {
					require.Contains(t, byID, id)
					require.Equal(t, want[0], byID[id].CreatorUsername)
					require.Equal(t, want[1], byID[id].CreatorParentUsername)
				}
				if tc.role < common.RoleRootUser {
					require.NotContains(t, recorder.Body.String(), "uploader-bob")
					require.NotContains(t, recorder.Body.String(), "sub-bob")
				}
			})
		}

		// Forged creator_parent_username on update is ignored and recomputed live.
		updateResp := putUpdateChannel(t, 1, common.RoleRootUser,
			fmt.Sprintf(`{"id":%d,"creator_parent_username":"forged-parent"}`, subChannels[0].Id))
		var updateBody struct {
			Success bool          `json:"success"`
			Data    model.Channel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(updateResp.Body.Bytes(), &updateBody))
		require.True(t, updateBody.Success, updateResp.Body.String())
		require.Equal(t, "sub-alice", updateBody.Data.CreatorUsername)
		require.Equal(t, "uploader-alice", updateBody.Data.CreatorParentUsername)
		require.False(t, db.Migrator().HasColumn(&model.Channel{}, "creator_parent_username"))
	})

	t.Run("creator username filter is multi-select owner scoped and lists visible creators", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			query        string
			handler      gin.HandlerFunc
			role         int
			wantTotal    int
			wantItems    int
			wantCreators []string
			wantTypes    map[int]int
		}{
			{
				name:         "list returns all visible creators across pages for root",
				query:        "?p=1&page_size=1",
				handler:      GetAllChannels,
				role:         common.RoleRootUser,
				wantTotal:    11,
				wantItems:    1,
				wantCreators: []string{"uploader-alice", "uploader-bob"},
			},
			{
				name:         "list scopes creator options to caller for non-root",
				query:        "?p=1&page_size=1",
				handler:      GetAllChannels,
				role:         common.RoleAdminUser,
				wantTotal:    7,
				wantItems:    1,
				wantCreators: []string{"uploader-alice"},
			},
			{
				name:         "list endpoint honors creator filter and preserves selectable options",
				query:        "?creator_username=uploader-bob&page_size=2&p=1",
				handler:      GetAllChannels,
				role:         common.RoleRootUser,
				wantTotal:    4,
				wantItems:    2,
				wantCreators: []string{"uploader-alice", "uploader-bob"},
				wantTypes:    map[int]int{0: 2, 1: 1, 14: 1},
			},
			{
				name:         "search supports comma separated and repeated creator filters",
				query:        "?creator_username=%20uploader-bob%20,uploader-alice&creator_username=uploader-bob&page_size=100",
				handler:      SearchChannels,
				role:         common.RoleRootUser,
				wantTotal:    11,
				wantItems:    11,
				wantCreators: []string{"uploader-alice", "uploader-bob"},
			},
			{
				name:         "empty creator selection does not filter out rows",
				query:        "?creator_username=,,&page_size=100",
				handler:      SearchChannels,
				role:         common.RoleRootUser,
				wantTotal:    11,
				wantItems:    11,
				wantCreators: []string{"uploader-alice", "uploader-bob"},
			},
			{
				name:         "non-root cannot filter another owner's channels",
				query:        "?creator_username=uploader-bob&page_size=100",
				handler:      SearchChannels,
				role:         common.RoleAdminUser,
				wantTotal:    0,
				wantItems:    0,
				wantCreators: []string{"uploader-alice"},
			},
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
						Items            []*model.Channel `json:"items"`
						Total            int              `json:"total"`
						CreatorUsernames []string         `json:"creator_usernames"`
						TypeCounts       map[int]int      `json:"type_counts"`
					} `json:"data"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				require.True(t, response.Success, recorder.Body.String())
				require.Equal(t, tc.wantTotal, response.Data.Total)
				require.Len(t, response.Data.Items, tc.wantItems)
				require.Equal(t, tc.wantCreators, response.Data.CreatorUsernames)
				if tc.wantTypes != nil {
					require.Equal(t, tc.wantTypes, response.Data.TypeCounts)
				}
				if tc.role < common.RoleRootUser {
					require.NotContains(t, recorder.Body.String(), "uploader-bob")
				}
			})
		}
	})

	readDuplicate := func(t *testing.T, id int) bool {
		t.Helper()
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest("GET", fmt.Sprintf("/api/channel/%d", id), nil)
		ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(id)}}
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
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

	t.Run("duplicate annotations are root only unique ordered and cannot be forged", func(t *testing.T) {
		own := []model.Channel{
			{Name: "own-match-one", Key: "duplicate-secret", CreatorId: 2, Type: 1},
			{Name: "own-match-two", Key: "duplicate-secret\nduplicate-secret", CreatorId: 2, Type: 1, ChannelInfo: model.ChannelInfo{IsMultiKey: true}},
			{Name: "own-diff-type", Key: "duplicate-secret", CreatorId: 2, Type: 24},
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
			if role < common.RoleRootUser {
				require.False(t, body.Data.KeyDuplicate)
				require.Empty(t, body.Data.KeyDuplicateIDs)
				require.Empty(t, body.Data.KeyDuplicates)
			} else {
				require.True(t, body.Data.KeyDuplicate)
				require.Equal(t, []int{channels[1].Id, own[0].Id, own[1].Id}, body.Data.KeyDuplicateIDs)
				require.Equal(t, []model.ChannelKeyDuplicateRef{
					{Id: channels[1].Id, CreatorUsername: "uploader-bob"},
					{Id: own[0].Id, CreatorUsername: "uploader-alice"},
					{Id: own[1].Id, CreatorUsername: "uploader-alice"},
				}, body.Data.KeyDuplicates)
			}
		}
		adminUpdate := putUpdateChannel(t, 2, common.RoleAdminUser,
			fmt.Sprintf(`{"id":%d,"key_duplicate":true,"key_duplicate_ids":[999999],"key_duplicates":[{"id":999999,"creator_username":"forged"}]}`, channels[0].Id))
		var adminBody struct {
			Success bool          `json:"success"`
			Data    model.Channel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(adminUpdate.Body.Bytes(), &adminBody))
		require.True(t, adminBody.Success, adminUpdate.Body.String())
		require.False(t, adminBody.Data.KeyDuplicate)
		require.Empty(t, adminBody.Data.KeyDuplicateIDs)
		require.Empty(t, adminBody.Data.KeyDuplicates)

		response := putUpdateChannel(t, 1, common.RoleRootUser,
			fmt.Sprintf(`{"id":%d,"key_duplicate_ids":[999999],"key_duplicates":[{"id":999999,"creator_username":"forged"}]}`, channels[0].Id))
		var body struct {
			Success bool          `json:"success"`
			Data    model.Channel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		require.True(t, body.Success, response.Body.String())
		require.Equal(t, []int{channels[1].Id, own[0].Id, own[1].Id}, body.Data.KeyDuplicateIDs)
		require.Equal(t, []model.ChannelKeyDuplicateRef{
			{Id: channels[1].Id, CreatorUsername: "uploader-bob"},
			{Id: own[0].Id, CreatorUsername: "uploader-alice"},
			{Id: own[1].Id, CreatorUsername: "uploader-alice"},
		}, body.Data.KeyDuplicates)
		require.NoError(t, db.Model(&own[0]).Update("key", "no-longer-shared").Error)
		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&channels[0]}, true))
		require.True(t, channels[0].KeyDuplicate)
		require.Equal(t, []int{channels[1].Id, own[1].Id}, channels[0].KeyDuplicateIDs)
		require.Equal(t, []model.ChannelKeyDuplicateRef{
			{Id: channels[1].Id, CreatorUsername: "uploader-bob"},
			{Id: own[1].Id, CreatorUsername: "uploader-alice"},
		}, channels[0].KeyDuplicates)
		orphan := model.Channel{Name: "orphan-match", Key: "duplicate-secret", CreatorId: 0, Type: 1}
		require.NoError(t, db.Create(&orphan).Error)
		defer func() { require.NoError(t, db.Delete(&orphan).Error) }()
		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&channels[0], &own[2]}, true))
		require.Equal(t, []model.ChannelKeyDuplicateRef{
			{Id: channels[1].Id, CreatorUsername: "uploader-bob"},
			{Id: own[1].Id, CreatorUsername: "uploader-alice"},
			{Id: orphan.Id, CreatorUsername: ""},
		}, channels[0].KeyDuplicates)
		require.False(t, own[2].KeyDuplicate)
		require.Empty(t, own[2].KeyDuplicateIDs)
		require.Empty(t, own[2].KeyDuplicates)
		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&channels[0]}, false))
		require.False(t, channels[0].KeyDuplicate)
		require.Empty(t, channels[0].KeyDuplicateIDs)
		require.Empty(t, channels[0].KeyDuplicates)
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
		require.False(t, readDuplicate(t, channels[10].Id))
		require.NoError(t, db.Model(&channels[1]).Update("type", 14).Error)
		require.False(t, readDuplicate(t, channels[0].Id))
		require.True(t, readDuplicate(t, channels[1].Id))
		require.True(t, readDuplicate(t, channels[10].Id))
		require.NoError(t, db.Model(&channels[1]).Update("type", 1).Error)
		require.True(t, readDuplicate(t, channels[0].Id))
		require.False(t, readDuplicate(t, channels[10].Id))
		require.NoError(t, db.Model(&channels[1]).Update("key", "different-key").Error)
		require.False(t, readDuplicate(t, channels[0].Id))
		require.NoError(t, db.Model(&channels[1]).Update("key", "duplicate-secret").Error)
		require.True(t, readDuplicate(t, channels[0].Id))
		require.NoError(t, db.Delete(&channels[1]).Error)
		require.False(t, readDuplicate(t, channels[0].Id))
	})
	t.Run("multi-key channels ignore matching keys on different channel types", func(t *testing.T) {
		diffTypeMulti := model.Channel{
			Name:        "diff-type-multi",
			Key:         "legacy-shared\nother-key",
			CreatorId:   2,
			Type:        14,
			ChannelInfo: model.ChannelInfo{IsMultiKey: true},
		}
		require.NoError(t, db.Create(&diffTypeMulti).Error)
		t.Cleanup(func() { require.NoError(t, db.Delete(&diffTypeMulti).Error) })
		require.False(t, readDuplicate(t, diffTypeMulti.Id))
		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&channels[5]}, true))
		require.Equal(t, []int{channels[6].Id}, channels[5].KeyDuplicateIDs)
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
	t.Run("cache reuses fingerprint snapshot across reads and unrelated updates", func(t *testing.T) {
		model.InvalidateChannelKeyDuplicatesCache()
		var fullScans int
		cbName := "test:count_channel_key_dup_scans"
		require.NoError(t, db.Callback().Row().Before("gorm:row").Register(cbName, func(tx *gorm.DB) {
			if tx.Statement != nil && (tx.Statement.Table == "channels" || (tx.Statement.Schema != nil && tx.Statement.Schema.Table == "channels")) {
				fullScans++
			}
		}))
		t.Cleanup(func() {
			_ = db.Callback().Row().Remove(cbName)
		})

		target := model.Channel{Name: "cache-target", Key: "cache-unique-key", CreatorId: 2, Type: 1}
		require.NoError(t, db.Create(&target).Error)
		t.Cleanup(func() { require.NoError(t, db.Delete(&target).Error) })

		for range 5 {
			require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&target}, true))
			require.False(t, target.KeyDuplicate)
		}
		require.Equal(t, 1, fullScans, "repeated reads must reuse cached fingerprint snapshot")

		require.NoError(t, db.Model(&target).Update("response_time", 123).Error)
		require.NoError(t, db.Model(&target).Updates(map[string]any{"status": 1, "used_quota": 50}).Error)
		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&target}, true))
		require.Equal(t, 1, fullScans, "unrelated channel metric/status updates must not invalidate cache")

		peer := model.Channel{Name: "cache-peer", Key: "cache-unique-key", CreatorId: 3, Type: 1}
		require.NoError(t, db.Create(&peer).Error)
		t.Cleanup(func() { require.NoError(t, db.Delete(&peer).Error) })

		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&target}, true))
		require.True(t, target.KeyDuplicate)
		require.Equal(t, []int{peer.Id}, target.KeyDuplicateIDs)
		require.Equal(t, 2, fullScans, "channel create must invalidate cache immediately")

		require.NoError(t, db.Model(&peer).Update("key", "cache-other-key").Error)
		require.NoError(t, model.AnnotateChannelKeyDuplicates([]*model.Channel{&target}, true))
		require.False(t, target.KeyDuplicate)
		require.Equal(t, 3, fullScans, "channel key update must invalidate cache immediately")
	})
}
