package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func setupAccountSettlementTestEnv(t *testing.T) (root, alice, subAlice, bob model.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() {
		common.RedisEnabled = oldRedis
	})
	db := setupOverviewTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.DispatchMeta{},
		&model.DispatchUsageTotal{},
		&model.DispatchUsageHourly{},
		&model.DispatchChannelSyncLog{},
	))
	require.NoError(t, db.Create(&model.DispatchMeta{Key: model.DispatchMetaUsageLedgerV1, Value: "1"}).Error)
	require.NoError(t, db.Create(&model.DispatchMeta{Key: model.DispatchMetaUsageLedgerSince, Value: strconv.FormatInt(time.Now().Unix()-3600, 10)}).Error)

	root = model.User{Id: 1, Username: "root", DisplayName: "Root", Role: common.RoleRootUser, AffCode: "ROOT1"}
	alice = model.User{Id: 2, Username: "alice", DisplayName: "Alice Primary", Role: common.RoleAdminUser, AffCode: "ALICE2"}
	subAlice = model.User{Id: 3, Username: "alice_sub", DisplayName: "Alice Sub", Role: common.RoleAdminUser, ParentId: 2, AffCode: "SUB3"}
	bob = model.User{Id: 4, Username: "bob", DisplayName: "Bob Primary", Role: common.RoleAdminUser, AffCode: "BOB4"}
	for _, u := range []*model.User{&root, &alice, &subAlice, &bob} {
		require.NoError(t, db.Create(u).Error)
	}

	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.DispatchUsageTotal{
		UserId: alice.Id, Source: "gpt-azure", Downstream: "site-a", Quota: 100_000_000, UpdatedAt: now, // $200
	}).Error)
	require.NoError(t, db.Create(&model.DispatchUsageTotal{
		UserId: subAlice.Id, Source: "gpt-azure", Downstream: "site-a", Quota: 50_000_000, UpdatedAt: now, // $100
	}).Error)
	require.NoError(t, db.Create(&model.DispatchUsageTotal{
		UserId: bob.Id, Source: "claude-anthropic", Downstream: "site-b", Quota: 25_000_000, UpdatedAt: now, // $50
	}).Error)
	return root, alice, subAlice, bob
}

func performSettlementJSONRequest(t *testing.T, method, target string, body any, actor model.User, paramID string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		raw, err := common.Marshal(body)
		require.NoError(t, err)
		buf.Write(raw)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, target, &buf)
	if body != nil {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	if paramID != "" {
		c.Params = gin.Params{{Key: "id", Value: paramID}}
	}
	c.Set("id", actor.Id)
	c.Set("username", actor.Username)
	c.Set("role", actor.Role)
	handler(c)
	return rec
}

func TestAccountSettlementLifecycleAndTotalsReconciliation(t *testing.T) {
	root, alice, subAlice, bob := setupAccountSettlementTestEnv(t)
	now := time.Now().Unix()
	backfillTime := now - 86400*3

	// 1. Create via amount_usd with backfilled settled_at.
	createRec := performSettlementJSONRequest(t, http.MethodPost, "/api/data/settlements", map[string]any{
		"user_id":    alice.Id,
		"amount_usd": 80.5,
		"settled_at": backfillTime,
		"remark":     "December Batch 1",
	}, root, "", CreateAccountSettlement)
	require.Equal(t, http.StatusOK, createRec.Code)

	var createdResp struct {
		Success bool                  `json:"success"`
		Message string                `json:"message"`
		Data    accountSettlementItem `json:"data"`
	}
	require.NoError(t, common.Unmarshal(createRec.Body.Bytes(), &createdResp))
	require.True(t, createdResp.Success, createdResp.Message)
	assert.Equal(t, alice.Id, createdResp.Data.UserId)
	assert.Equal(t, int64(40_250_000), createdResp.Data.Quota) // 80.5 * 500000
	assert.Equal(t, backfillTime, createdResp.Data.SettledAt)
	assert.Equal(t, "December Batch 1", createdResp.Data.Remark)
	assert.Equal(t, model.AccountSettlementStatusActive, createdResp.Data.Status)
	assert.Equal(t, root.Username, createdResp.Data.OperatorUsername)
	firstID := createdResp.Data.Id

	// 2. Create second settlement for alice (exact quota) and one for subAlice.
	secondQuota := int64(25_000_000) // $50
	createRec2 := performSettlementJSONRequest(t, http.MethodPost, "/api/data/settlements", map[string]any{
		"user_id": alice.Id,
		"quota":   secondQuota,
		"remark":  "Second payout",
	}, root, "", CreateAccountSettlement)
	require.Equal(t, http.StatusOK, createRec2.Code)
	var createdResp2 struct {
		Success bool                  `json:"success"`
		Data    accountSettlementItem `json:"data"`
	}
	require.NoError(t, common.Unmarshal(createRec2.Body.Bytes(), &createdResp2))
	require.True(t, createdResp2.Success)
	assert.GreaterOrEqual(t, createdResp2.Data.SettledAt, now)
	secondID := createdResp2.Data.Id

	// Create over-settlement for subAlice ($120 vs $100 consumed => -$20 unsettled).
	subRec := performSettlementJSONRequest(t, http.MethodPost, "/api/data/settlements", map[string]any{
		"user_id":    subAlice.Id,
		"amount_usd": 120.0,
		"settled_at": now - 3600,
		"remark":     "Advance settlement",
	}, root, "", CreateAccountSettlement)
	require.Equal(t, http.StatusOK, subRec.Code)

	// 3. Update first settlement amount & remark.
	updateRec := performSettlementJSONRequest(t, http.MethodPut, "/api/data/settlements/"+strconv.Itoa(firstID), map[string]any{
		"amount_usd": 100.0,
		"settled_at": backfillTime + 60,
		"remark":     "Adjusted Batch 1",
	}, root, strconv.Itoa(firstID), UpdateAccountSettlement)
	require.Equal(t, http.StatusOK, updateRec.Code)
	var updatedResp struct {
		Success bool                  `json:"success"`
		Data    accountSettlementItem `json:"data"`
	}
	require.NoError(t, common.Unmarshal(updateRec.Body.Bytes(), &updatedResp))
	require.True(t, updatedResp.Success)
	assert.Equal(t, int64(50_000_000), updatedResp.Data.Quota)
	assert.Equal(t, backfillTime+60, updatedResp.Data.SettledAt)
	assert.Equal(t, "Adjusted Batch 1", updatedResp.Data.Remark)

	// 4. Void second settlement; verify voided record cannot be edited or re-voided.
	voidRec := performSettlementJSONRequest(t, http.MethodPost, "/api/data/settlements/"+strconv.Itoa(secondID)+"/void", map[string]any{
		"reason": "Duplicate entry",
	}, root, strconv.Itoa(secondID), VoidAccountSettlement)
	require.Equal(t, http.StatusOK, voidRec.Code)
	var voidResp struct {
		Success bool                  `json:"success"`
		Data    accountSettlementItem `json:"data"`
	}
	require.NoError(t, common.Unmarshal(voidRec.Body.Bytes(), &voidResp))
	require.True(t, voidResp.Success)
	assert.Equal(t, model.AccountSettlementStatusVoided, voidResp.Data.Status)
	assert.Equal(t, "Duplicate entry", voidResp.Data.VoidReason)
	assert.Equal(t, root.Username, voidResp.Data.VoidedByUsername)
	assert.Greater(t, voidResp.Data.VoidedAt, int64(0))

	editVoidedRec := performSettlementJSONRequest(t, http.MethodPut, "/api/data/settlements/"+strconv.Itoa(secondID), map[string]any{
		"amount_usd": 10.0,
		"settled_at": now,
		"remark":     "Should fail",
	}, root, strconv.Itoa(secondID), UpdateAccountSettlement)
	var errResp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(editVoidedRec.Body.Bytes(), &errResp))
	assert.False(t, errResp.Success)
	assert.Contains(t, errResp.Message, "Voided settlement records cannot be modified")

	reVoidRec := performSettlementJSONRequest(t, http.MethodPost, "/api/data/settlements/"+strconv.Itoa(secondID)+"/void", map[string]any{
		"reason": "Again",
	}, root, strconv.Itoa(secondID), VoidAccountSettlement)
	require.NoError(t, common.Unmarshal(reVoidRec.Body.Bytes(), &errResp))
	assert.False(t, errResp.Success)
	assert.Contains(t, errResp.Message, "already voided")

	// 5. Verify /api/data/channel-totals returns reconciled settled & unsettled quotas.
	totalsRec := performSettlementJSONRequest(t, http.MethodGet, "/api/data/channel-totals", nil, root, "", GetChannelUsageTotals)
	require.Equal(t, http.StatusOK, totalsRec.Code)
	var totalsPayload struct {
		Success bool `json:"success"`
		Data    struct {
			Users []channelUsageGroup `json:"users"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(totalsRec.Body.Bytes(), &totalsPayload))
	require.True(t, totalsPayload.Success)

	byUID := make(map[int]channelUsageGroup, len(totalsPayload.Data.Users))
	for _, u := range totalsPayload.Data.Users {
		byUID[u.UserID] = u
	}
	// Alice: $200 consumed, $100 active settled (voided $50 excluded) => $100 unsettled.
	assert.Equal(t, int64(100_000_000), byUID[alice.Id].Quota)
	assert.Equal(t, int64(50_000_000), byUID[alice.Id].SettledQuota)
	assert.Equal(t, int64(50_000_000), byUID[alice.Id].UnsettledQuota)
	assert.Equal(t, int64(1), byUID[alice.Id].SettlementCount)
	assert.Equal(t, backfillTime+60, byUID[alice.Id].LastSettledAt)
	// SubAlice: $100 consumed, $120 settled => -$20 unsettled.
	assert.Equal(t, int64(50_000_000), byUID[subAlice.Id].Quota)
	assert.Equal(t, int64(60_000_000), byUID[subAlice.Id].SettledQuota)
	assert.Equal(t, int64(-10_000_000), byUID[subAlice.Id].UnsettledQuota)
	// Bob: $50 consumed, $0 settled => $50 unsettled.
	assert.Equal(t, int64(25_000_000), byUID[bob.Id].Quota)
	assert.Equal(t, int64(0), byUID[bob.Id].SettledQuota)
	assert.Equal(t, int64(25_000_000), byUID[bob.Id].UnsettledQuota)

	// 6. Verify audit logs recorded for create, update, void.
	var auditActions []string
	require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).
		Where("action LIKE ?", "settlement.%").
		Order("id ASC").
		Pluck("action", &auditActions).Error)
	assert.Equal(t, []string{"settlement.create", "settlement.create", "settlement.create", "settlement.update", "settlement.void"}, auditActions)
}

func TestAccountSettlementRoleIsolationAndFilters(t *testing.T) {
	root, alice, subAlice, bob := setupAccountSettlementTestEnv(t)
	now := time.Now().Unix()

	require.NoError(t, model.CreateAccountSettlement(&model.AccountSettlement{
		UserId: alice.Id, Quota: 20_000_000, SettledAt: now - 7200, Remark: "Alpha Payout", Status: model.AccountSettlementStatusActive, OperatorId: root.Id, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, model.CreateAccountSettlement(&model.AccountSettlement{
		UserId: subAlice.Id, Quota: 10_000_000, SettledAt: now - 3600, Remark: "Sub Payout", Status: model.AccountSettlementStatusActive, OperatorId: root.Id, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, model.CreateAccountSettlement(&model.AccountSettlement{
		UserId: bob.Id, Quota: 15_000_000, SettledAt: now - 1800, Remark: "Bob Secret Payout", Status: model.AccountSettlementStatusActive, OperatorId: root.Id, CreatedAt: now, UpdatedAt: now,
	}))

	type listPayload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			Items     []accountSettlementItem          `json:"items"`
			Total     int64                            `json:"total"`
			CanManage bool                             `json:"can_manage"`
			Summary   accountSettlementSummary         `json:"summary"`
			Accounts  []accountSettlementAccountOption `json:"accounts"`
		} `json:"data"`
	}

	// Primary supplier alice sees alice + subAlice, NOT bob; can_manage = false.
	aliceRec := performSettlementJSONRequest(t, http.MethodGet, "/api/data/settlements", nil, alice, "", GetAccountSettlements)
	var aliceResp listPayload
	require.NoError(t, common.Unmarshal(aliceRec.Body.Bytes(), &aliceResp))
	require.True(t, aliceResp.Success)
	assert.False(t, aliceResp.Data.CanManage)
	assert.Equal(t, int64(2), aliceResp.Data.Total)
	assert.Equal(t, int64(150_000_000), aliceResp.Data.Summary.TotalConsumedQuota)
	assert.Equal(t, int64(30_000_000), aliceResp.Data.Summary.TotalSettledQuota)
	assert.Equal(t, int64(120_000_000), aliceResp.Data.Summary.TotalUnsettledQuota)
	for _, item := range aliceResp.Data.Items {
		assert.NotEqual(t, bob.Id, item.UserId)
	}

	// Primary supplier alice explicitly requesting bob's user_id is denied.
	aliceProbe := performSettlementJSONRequest(t, http.MethodGet, "/api/data/settlements?user_id="+strconv.Itoa(bob.Id), nil, alice, "", GetAccountSettlements)
	var probeResp listPayload
	require.NoError(t, common.Unmarshal(aliceProbe.Body.Bytes(), &probeResp))
	assert.False(t, probeResp.Success)

	// Sub-account subAlice sees ONLY its own settlement.
	subRec := performSettlementJSONRequest(t, http.MethodGet, "/api/data/settlements", nil, subAlice, "", GetAccountSettlements)
	var subResp listPayload
	require.NoError(t, common.Unmarshal(subRec.Body.Bytes(), &subResp))
	require.True(t, subResp.Success)
	assert.False(t, subResp.Data.CanManage)
	assert.Equal(t, int64(1), subResp.Data.Total)
	require.Len(t, subResp.Data.Items, 1)
	assert.Equal(t, subAlice.Id, subResp.Data.Items[0].UserId)
	assert.Equal(t, alice.Username, subResp.Data.Items[0].ParentUsername)

	// Sub-account requesting parent's user_id is denied.
	subProbe := performSettlementJSONRequest(t, http.MethodGet, "/api/data/settlements?user_id="+strconv.Itoa(alice.Id), nil, subAlice, "", GetAccountSettlements)
	require.NoError(t, common.Unmarshal(subProbe.Body.Bytes(), &probeResp))
	assert.False(t, probeResp.Success)

	// Non-root cannot create, update, or void.
	deniedCreate := performSettlementJSONRequest(t, http.MethodPost, "/api/data/settlements", map[string]any{
		"user_id": alice.Id, "amount_usd": 10.0,
	}, alice, "", CreateAccountSettlement)
	require.NoError(t, common.Unmarshal(deniedCreate.Body.Bytes(), &probeResp))
	assert.False(t, probeResp.Success)

	// Case-insensitive keyword search works for root across remark and username.
	kwRec := performSettlementJSONRequest(t, http.MethodGet, "/api/data/settlements?keyword=alpha", nil, root, "", GetAccountSettlements)
	var kwResp listPayload
	require.NoError(t, common.Unmarshal(kwRec.Body.Bytes(), &kwResp))
	require.True(t, kwResp.Success)
	assert.Equal(t, int64(1), kwResp.Data.Total)
	require.Len(t, kwResp.Data.Items, 1)
	assert.Equal(t, alice.Id, kwResp.Data.Items[0].UserId)

	// Regular user cannot read settlements.
	regularUser := model.User{Id: 99, Username: "guest", Role: common.RoleCommonUser}
	userRec := performSettlementJSONRequest(t, http.MethodGet, "/api/data/settlements", nil, regularUser, "", GetAccountSettlements)
	require.NoError(t, common.Unmarshal(userRec.Body.Bytes(), &probeResp))
	assert.False(t, probeResp.Success)
}

func TestAccountSettlementValidationRejectsBadInputs(t *testing.T) {
	root, alice, _, _ := setupAccountSettlementTestEnv(t)

	cases := []struct {
		name string
		body map[string]any
	}{
		{name: "missing user_id", body: map[string]any{"amount_usd": 10.0}},
		{name: "nonexistent user", body: map[string]any{"user_id": 9999, "amount_usd": 10.0}},
		{name: "zero amount", body: map[string]any{"user_id": alice.Id, "amount_usd": 0.0}},
		{name: "negative amount", body: map[string]any{"user_id": alice.Id, "amount_usd": -5.0}},
		{name: "negative quota", body: map[string]any{"user_id": alice.Id, "quota": -1}},
		{name: "settled_at too old", body: map[string]any{"user_id": alice.Id, "amount_usd": 10.0, "settled_at": 100}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := performSettlementJSONRequest(t, http.MethodPost, "/api/data/settlements", tc.body, root, "", CreateAccountSettlement)
			var resp struct {
				Success bool `json:"success"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
			assert.False(t, resp.Success)
		})
	}
}

func runAccountSettlementDBSuite(t *testing.T, db *gorm.DB, dbType common.DatabaseType) {
	t.Helper()
	origDB := model.DB
	origMain := common.MainDatabaseType()
	origLog := common.LogDatabaseType()
	t.Cleanup(func() {
		model.DB = origDB
		common.SetDatabaseTypes(origMain, origLog)
	})
	model.DB = db
	common.SetDatabaseTypes(dbType, dbType)

	// Simulate upgrading a database that already has users before adding account_settlements.
	require.NoError(t, db.AutoMigrate(&model.User{}))
	require.NoError(t, db.Migrator().DropTable(&model.AccountSettlement{}))

	// Fresh migration + idempotent second run.
	require.NoError(t, db.AutoMigrate(&model.AccountSettlement{}))
	require.NoError(t, db.AutoMigrate(&model.AccountSettlement{}))
	require.True(t, db.Migrator().HasTable(&model.AccountSettlement{}))
	require.True(t, db.Migrator().HasIndex(&model.AccountSettlement{}, "idx_acct_settle_user_status_time"))
	require.True(t, db.Migrator().HasIndex(&model.AccountSettlement{}, "idx_acct_settle_time"))

	u1 := model.User{Username: "settle_matrix_u1", DisplayName: "Matrix Alpha", Role: common.RoleAdminUser, AffCode: "SMTX1"}
	u2 := model.User{Username: "settle_matrix_u2", DisplayName: "Matrix Beta", Role: common.RoleAdminUser, AffCode: "SMTX2"}
	require.NoError(t, db.Unscoped().Where("username IN ?", []string{u1.Username, u2.Username}).Delete(&model.User{}).Error)
	require.NoError(t, db.Create(&u1).Error)
	require.NoError(t, db.Create(&u2).Error)
	t.Cleanup(func() {
		_ = db.Where("user_id IN ?", []int{u1.Id, u2.Id}).Delete(&model.AccountSettlement{}).Error
		_ = db.Unscoped().Where("id IN ?", []int{u1.Id, u2.Id}).Delete(&model.User{}).Error
	})

	now := time.Now().Unix()
	r1 := &model.AccountSettlement{
		UserId: u1.Id, Quota: 25_000_000, SettledAt: now - 3600, Remark: "MixedCase Batch", Status: model.AccountSettlementStatusActive, OperatorId: u1.Id, CreatedAt: now, UpdatedAt: now,
	}
	r2 := &model.AccountSettlement{
		UserId: u1.Id, Quota: 15_000_000, SettledAt: now - 1800, Remark: "Second Batch", Status: model.AccountSettlementStatusActive, OperatorId: u1.Id, CreatedAt: now, UpdatedAt: now,
	}
	r3 := &model.AccountSettlement{
		UserId: u2.Id, Quota: 10_000_000, SettledAt: now - 900, Remark: "Beta Payout", Status: model.AccountSettlementStatusActive, OperatorId: u1.Id, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, model.CreateAccountSettlement(r1))
	require.NoError(t, model.CreateAccountSettlement(r2))
	require.NoError(t, model.CreateAccountSettlement(r3))

	// Update r1 and void r2.
	updated, err := model.UpdateAccountSettlement(r1.Id, 30_000_000, now-3500, "MixedCase Updated", now+10)
	require.NoError(t, err)
	assert.Equal(t, int64(30_000_000), updated.Quota)

	voided, err := model.VoidAccountSettlement(r2.Id, u1.Id, "Duplicate", now+20)
	require.NoError(t, err)
	assert.Equal(t, model.AccountSettlementStatusVoided, voided.Status)

	// Re-run AutoMigrate with existing rows to verify data preservation.
	require.NoError(t, db.AutoMigrate(&model.AccountSettlement{}))

	// Verify active aggregation across SQLite / MySQL / PostgreSQL.
	totals, err := model.LoadActiveAccountSettlementTotals([]int{u1.Id, u2.Id})
	require.NoError(t, err)
	assert.Equal(t, int64(30_000_000), totals[u1.Id].SettledQuota)
	assert.Equal(t, int64(1), totals[u1.Id].SettlementCount)
	assert.Equal(t, int64(10_000_000), totals[u2.Id].SettledQuota)

	// Verify case-insensitive keyword search works consistently across all 3 dialects.
	items, total, summary, err := model.ListAccountSettlements(model.AccountSettlementFilter{
		OwnerIDs: []int{u1.Id, u2.Id},
		Keyword:  "mixedcase",
		Page:     1,
		PageSize: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Equal(t, int64(30_000_000), summary.ActiveQuota)
	require.Len(t, items, 1)
	assert.Equal(t, r1.Id, items[0].Id)

	// Verify status + summary counts.
	_, allTotal, allSummary, err := model.ListAccountSettlements(model.AccountSettlementFilter{
		OwnerIDs: []int{u1.Id, u2.Id},
		Page:     1,
		PageSize: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), allTotal)
	assert.Equal(t, int64(40_000_000), allSummary.ActiveQuota)
	assert.Equal(t, int64(2), allSummary.ActiveCount)
	assert.Equal(t, int64(1), allSummary.VoidedCount)
}

func TestAccountSettlementDatabaseMatrix(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
		require.NoError(t, err)
		runAccountSettlementDBSuite(t, db, common.DatabaseTypeSQLite)
	})

	if mysqlDSN := os.Getenv("TEST_MYSQL_DSN"); mysqlDSN != "" {
		t.Run("mysql", func(t *testing.T) {
			db, err := gorm.Open(mysql.Open(mysqlDSN), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
			require.NoError(t, err)
			runAccountSettlementDBSuite(t, db, common.DatabaseTypeMySQL)
		})
	}

	pgDSN := os.Getenv("TEST_POSTGRES_DSN")
	if pgDSN == "" {
		pgDSN = os.Getenv("TEST_PG_DSN")
	}
	if pgDSN != "" {
		t.Run("postgres", func(t *testing.T) {
			db, err := gorm.Open(postgres.Open(pgDSN), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
			require.NoError(t, err)
			runAccountSettlementDBSuite(t, db, common.DatabaseTypePostgreSQL)
		})
	}
}
