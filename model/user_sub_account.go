package model

import (
	"errors"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	// ErrSubAccountParentInvalid means the would-be parent is not an enabled,
	// top-level (parentless) non-root supplier admin.
	ErrSubAccountParentInvalid = errors.New("only top-level supplier administrators can own sub-accounts")
	ErrSubAccountLimitReached  = errors.New("sub-account limit reached")
)

// SubAccountSummary is the view of a sub-account its top-level supplier gets.
type SubAccountSummary struct {
	Id                 int    `json:"id"`
	Username           string `json:"username"`
	DisplayName        string `json:"display_name"`
	Remark             string `json:"remark"`
	Status             int    `json:"status"`
	CreatedAt          int64  `json:"created_at"`
	LastLoginAt        int64  `json:"last_login_at"`
	MustChangePassword bool   `json:"must_change_password"`
	ChannelCount       int64  `json:"channel_count"`
}

// subAccountIDsQuery selects the ids of userID's sub-accounts, soft-deleted
// ones included so a removed sub-account's channels stay visible to its
// top-level supplier. parent_id 0 marks a user without a parent, so a
// non-positive userID never matches anything.
func subAccountIDsQuery(userID int) *gorm.DB {
	return DB.Model(&User{}).Unscoped().Select("id").Where("parent_id = ? AND parent_id > ?", userID, 0)
}

// SupervisedUserIDs returns userID followed by the ids of its supplier
// sub-accounts (soft-deleted ones included): the creators whose channels and
// usage userID may read.
func SupervisedUserIDs(userID int) ([]int, error) {
	if userID <= 0 {
		return []int{}, nil
	}
	ids := make([]int, 0)
	if err := subAccountIDsQuery(userID).Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return append([]int{userID}, ids...), nil
}

// SupervisedUser is the basic view of an account in a supplier's user list. It
// leaves out contact, login binding, balance, setting and remark fields.
type SupervisedUser struct {
	Id          int    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        int    `json:"role"`
	Status      int    `json:"status"`
	Group       string `json:"group"`
	ParentId    int    `json:"parent_id"`
	CreatedAt   int64  `json:"created_at"`
	LastLoginAt int64  `json:"last_login_at"`
}

// ListSupervisedUsers returns one page of userID's own account and its live
// sub-accounts, newest first, with the total number of them.
func ListSupervisedUsers(userID int, startIdx int, num int) ([]SupervisedUser, int64, error) {
	users := make([]SupervisedUser, 0)
	if userID <= 0 {
		return users, 0, nil
	}
	query := DB.Model(&User{}).Where("id = ? OR parent_id = ?", userID, userID)
	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Session(&gorm.Session{}).Order("id desc").Limit(num).Offset(startIdx).Find(&users).Error
	return users, total, err
}

// SubAccountParentIDs maps every supplier sub-account id, soft-deleted ones
// included, to the id of its top-level supplier.
func SubAccountParentIDs() (map[int]int, error) {
	var rows []struct {
		Id       int
		ParentId int
	}
	if err := DB.Model(&User{}).Unscoped().Select("id", "parent_id").Where("parent_id > ?", 0).Find(&rows).Error; err != nil {
		return nil, err
	}
	parents := make(map[int]int, len(rows))
	for _, row := range rows {
		parents[row.Id] = row.ParentId
	}
	return parents, nil
}

// FillSubAccountRelations shows who belongs to whom in a page of the user
// list: each sub-account gets its top-level supplier's username, soft-deleted
// suppliers included, and each top-level supplier gets the number of its live
// sub-accounts.
func FillSubAccountRelations(users []*User) error {
	if len(users) == 0 {
		return nil
	}
	userIDs := make([]int, 0, len(users))
	parentIDs := make([]int, 0)
	for _, user := range users {
		userIDs = append(userIDs, user.Id)
		if user.ParentId > 0 {
			parentIDs = append(parentIDs, user.ParentId)
		}
	}
	if len(parentIDs) > 0 {
		var parents []User
		if err := DB.Unscoped().Select("id", "username").Where("id IN ?", parentIDs).Find(&parents).Error; err != nil {
			return err
		}
		usernames := make(map[int]string, len(parents))
		for _, parent := range parents {
			usernames[parent.Id] = parent.Username
		}
		for _, user := range users {
			user.ParentUsername = usernames[user.ParentId]
		}
	}
	var counts []struct {
		ParentId        int
		SubAccountCount int64
	}
	if err := DB.Model(&User{}).Select("parent_id, COUNT(*) AS sub_account_count").Where("parent_id IN ?", userIDs).Group("parent_id").Find(&counts).Error; err != nil {
		return err
	}
	byParent := make(map[int]int64, len(counts))
	for _, row := range counts {
		byParent[row.ParentId] = row.SubAccountCount
	}
	for _, user := range users {
		user.SubAccountCount = byParent[user.Id]
		if user.Role == common.RoleAdminUser && user.ParentId == 0 {
			if override := user.GetSetting().MaxSubAccounts; override != nil {
				limit := max(*override, 0)
				user.MaxSubAccounts = &limit
			}
		}
	}
	return nil
}

// ResolveSubAccountLimit returns a top-level supplier's effective sub-account
// limit: its per-user override when set, otherwise defaultLimit.
func ResolveSubAccountLimit(user *User, defaultLimit int) int {
	limit := defaultLimit
	if user != nil {
		if override := user.GetSetting().MaxSubAccounts; override != nil {
			limit = *override
		}
	}
	return max(limit, 0)
}

// SetUserMaxSubAccountsWithTx sets or clears a top-level supplier's per-user
// sub-account limit override inside tx, preserving every other field in Setting.
func SetUserMaxSubAccountsWithTx(tx *gorm.DB, userID int, limit *int) error {
	var user User
	if err := lockForUpdate(tx).Select("id", "setting").First(&user, userID).Error; err != nil {
		return err
	}
	settings := user.GetSetting()
	if limit == nil {
		settings.MaxSubAccounts = nil
	} else {
		v := max(*limit, 0)
		settings.MaxSubAccounts = &v
	}
	settingBytes, err := common.Marshal(settings)
	if err != nil {
		return err
	}
	return tx.Model(&User{}).Where("id = ?", userID).Update("setting", string(settingBytes)).Error
}

// UserParentSummary holds a user's username and, if it is a supplier
// sub-account, its top-level supplier's id and username (including soft-deleted
// records so historical logs and alerts still resolve).
type UserParentSummary struct {
	Username       string
	ParentId       int
	ParentUsername string
}

// ResolveUserParents resolves username and parent supplier info for userIDs in
// at most two batched queries.
func ResolveUserParents(userIDs []int) (map[int]UserParentSummary, error) {
	result := make(map[int]UserParentSummary)
	if DB == nil || len(userIDs) == 0 {
		return result, nil
	}
	uniqueIDs := make([]int, 0, len(userIDs))
	seen := make(map[int]bool, len(userIDs))
	for _, id := range userIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			uniqueIDs = append(uniqueIDs, id)
		}
	}
	if len(uniqueIDs) == 0 {
		return result, nil
	}

	var users []User
	if err := DB.Unscoped().Select("id", "username", "parent_id").Where("id IN ?", uniqueIDs).Find(&users).Error; err != nil {
		return nil, err
	}
	names := make(map[int]string, len(users))
	missingParentIDs := make([]int, 0)
	seenParents := make(map[int]bool)
	for _, user := range users {
		names[user.Id] = user.Username
		if user.ParentId > 0 && !seen[user.ParentId] && !seenParents[user.ParentId] {
			seenParents[user.ParentId] = true
			missingParentIDs = append(missingParentIDs, user.ParentId)
		}
	}
	if len(missingParentIDs) > 0 {
		var parents []User
		if err := DB.Unscoped().Select("id", "username").Where("id IN ?", missingParentIDs).Find(&parents).Error; err != nil {
			return nil, err
		}
		for _, parent := range parents {
			names[parent.Id] = parent.Username
		}
	}
	for _, user := range users {
		summary := UserParentSummary{
			Username: user.Username,
			ParentId: user.ParentId,
		}
		if user.ParentId > 0 {
			summary.ParentUsername = names[user.ParentId]
		}
		result[user.Id] = summary
	}
	return result, nil
}

// ResolveChannelOwners resolves creator username and parent supplier username
// for channelIDs in batched queries.
func ResolveChannelOwners(channelIDs []int) (map[int]UserParentSummary, error) {
	result := make(map[int]UserParentSummary)
	if DB == nil || len(channelIDs) == 0 {
		return result, nil
	}
	uniqueIDs := make([]int, 0, len(channelIDs))
	seen := make(map[int]bool, len(channelIDs))
	for _, id := range channelIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			uniqueIDs = append(uniqueIDs, id)
		}
	}
	if len(uniqueIDs) == 0 {
		return result, nil
	}

	var rows []struct {
		Id        int
		CreatorId int
	}
	if err := DB.Model(&Channel{}).Select("id", "creator_id").Where("id IN ?", uniqueIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	creatorIDs := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.CreatorId > 0 {
			creatorIDs = append(creatorIDs, row.CreatorId)
		}
	}
	owners, err := ResolveUserParents(creatorIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if summary, ok := owners[row.CreatorId]; ok {
			result[row.Id] = summary
		}
	}
	return result, nil
}

// ResolveVendorFilterUserIDs resolves the user IDs matched by optional primary
// vendor (top-level account + its sub-accounts) and secondary vendor
// (sub-account) usernames. active is false when neither filter is set. When
// active is true and the returned slice is empty, no records can match.
func ResolveVendorFilterUserIDs(primaryVendor string, secondaryVendor string) ([]int, bool, error) {
	primaryVendor = strings.TrimSpace(primaryVendor)
	secondaryVendor = strings.TrimSpace(secondaryVendor)
	if primaryVendor == "" && secondaryVendor == "" {
		return nil, false, nil
	}
	if DB == nil {
		return []int{}, true, nil
	}

	var primaryUser User
	if primaryVendor != "" {
		err := DB.Unscoped().Select("id").Where("username = ? AND parent_id = ?", primaryVendor, 0).First(&primaryUser).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return []int{}, true, nil
		}
		if err != nil {
			return nil, true, err
		}
	}

	if secondaryVendor != "" {
		var subUser User
		err := DB.Unscoped().Select("id", "parent_id").Where("username = ? AND parent_id > ?", secondaryVendor, 0).First(&subUser).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return []int{}, true, nil
		}
		if err != nil {
			return nil, true, err
		}
		if primaryUser.Id > 0 && subUser.ParentId != primaryUser.Id {
			return []int{}, true, nil
		}
		return []int{subUser.Id}, true, nil
	}

	ids, err := SupervisedUserIDs(primaryUser.Id)
	if err != nil {
		return nil, true, err
	}
	return ids, true, nil
}

// ResolveVendorFilterChannelIDs resolves channel IDs created by users matched
// by optional primary/secondary vendor filters.
func ResolveVendorFilterChannelIDs(primaryVendor string, secondaryVendor string) ([]int, bool, error) {
	userIDs, active, err := ResolveVendorFilterUserIDs(primaryVendor, secondaryVendor)
	if err != nil || !active || len(userIDs) == 0 {
		return []int{}, active, err
	}
	channelIDs := make([]int, 0)
	if err := DB.Model(&Channel{}).Where("creator_id IN ?", userIDs).Pluck("id", &channelIDs).Error; err != nil {
		return nil, true, err
	}
	return channelIDs, true, nil
}

// ListVendorOptions returns sorted vendor usernames and sub-account-to-parent
// mappings for filter dropdowns. When ownerId > 0, results stay within that
// supplier and its sub-accounts; when ownerId == 0, all channel creators and
// admin/sub-account vendors are included.
func ListVendorOptions(ownerId int) ([]string, map[string]string, error) {
	usernames := make([]string, 0)
	parents := make(map[string]string)
	if DB == nil {
		return usernames, parents, nil
	}

	var userIDs []int
	if ownerId > 0 {
		var err error
		userIDs, err = SupervisedUserIDs(ownerId)
		if err != nil {
			return nil, nil, err
		}
	} else {
		var creatorIDs []int
		if err := DB.Model(&Channel{}).Distinct("creator_id").Where("creator_id > ?", 0).Pluck("creator_id", &creatorIDs).Error; err != nil {
			return nil, nil, err
		}
		var supplierIDs []int
		if err := DB.Model(&User{}).Where("role = ? OR parent_id > ?", common.RoleAdminUser, 0).Pluck("id", &supplierIDs).Error; err != nil {
			return nil, nil, err
		}
		userIDs = append(creatorIDs, supplierIDs...)
	}

	resolved, err := ResolveUserParents(userIDs)
	if err != nil {
		return nil, nil, err
	}
	for _, summary := range resolved {
		if summary.Username == "" {
			continue
		}
		usernames = append(usernames, summary.Username)
		if summary.ParentUsername != "" {
			parents[summary.Username] = summary.ParentUsername
		}
	}
	slices.Sort(usernames)
	usernames = slices.Compact(usernames)
	return usernames, parents, nil
}

// WhereChannelOwnedBy restricts a channel query to channels created by
// userID and, when includeSubAccounts is set, to channels created by
// userID's sub-accounts as well. A top-level supplier may read, test, fetch
// upstream models, enable/disable, and edit the model list of its
// sub-accounts' channels, so callers pass includeSubAccounts only for those
// actions.
func WhereChannelOwnedBy(query *gorm.DB, userID int, includeSubAccounts bool) *gorm.DB {
	if !includeSubAccounts {
		return query.Where("creator_id = ?", userID)
	}
	return query.Where("(creator_id = ? OR creator_id IN (?))", userID, subAccountIDsQuery(userID))
}

// SubAccountParentActive reports whether userID's parent link allows it to
// use the dashboard: a user without a parent always may; a sub-account only
// while its top-level supplier exists, is enabled and is still an admin.
func SubAccountParentActive(userID int) (bool, error) {
	if DB == nil || userID <= 0 {
		return true, nil
	}
	var parentIDs []int
	if err := DB.Model(&User{}).Unscoped().Where("id = ?", userID).Pluck("parent_id", &parentIDs).Error; err != nil {
		return false, err
	}
	if len(parentIDs) == 0 || parentIDs[0] == 0 {
		return true, nil
	}
	parent, err := GetUserCache(parentIDs[0])
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return parent.Status == common.UserStatusEnabled && parent.Role >= common.RoleAdminUser, nil
}

// SubAccountActiveForRole skips the parent lookup for non-admin accounts and
// otherwise enforces SubAccountParentActive.
func SubAccountActiveForRole(userID int, role int) (bool, error) {
	if role != common.RoleAdminUser {
		return true, nil
	}
	return SubAccountParentActive(userID)
}

// RevokeSubAccountSessions revokes active login sessions and clears relay token
// caches for every sub-account belonging to parentID.
func RevokeSubAccountSessions(parentID int, reason string) {
	if DB == nil || parentID <= 0 {
		return
	}
	var subIDs []int
	if err := DB.Model(&User{}).Where("parent_id = ? AND parent_id > ?", parentID, 0).Pluck("id", &subIDs).Error; err != nil {
		common.SysLog(common.LogText("failed to list sub-accounts for parent %d: %s", parentID, err.Error()))
		return
	}
	for _, subID := range subIDs {
		if _, err := RevokeAllUserSessions(subID, reason); err != nil {
			common.SysLog(common.LogText("failed to revoke sessions for sub-account %d: %s", subID, err.Error()))
		}
		if err := InvalidateUserTokensCache(subID); err != nil {
			common.SysLog(common.LogText("failed to invalidate tokens cache for sub-account %d: %s", subID, err.Error()))
		}
	}
}

// RevokeSubAccountAccessTokens revokes every scoped personal access token and
// any legacy access token belonging to userID.
func RevokeSubAccountAccessTokens(userID int) (int64, error) {
	if userID <= 0 {
		return 0, nil
	}
	var revoked int64
	if err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		revoked, err = DeleteUserAccessTokensWithTx(tx, userID)
		if err != nil {
			return err
		}
		return tx.Model(&User{}).Where("id = ?", userID).Updates(map[string]any{
			"access_token":            nil,
			"access_token_created_at": nil,
		}).Error
	}); err != nil {
		return 0, err
	}
	return revoked, nil
}

// ResetSubAccountCredentials revokes every non-password login and token
// credential on a sub-account (PATs, legacy access token, pending auth flows,
// passkeys, OAuth bindings, external identity claims, and recovery email) so a
// previous operator cannot regain access after the parent resets the password.
// Two-factor authentication is intentionally preserved so a parent cannot
// bypass a sub-account's enrolled second factor.
func ResetSubAccountCredentials(userID int) (int64, error) {
	if userID <= 0 {
		return 0, nil
	}
	var revokedAccessTokens int64
	if err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		revokedAccessTokens, err = DeleteUserAccessTokensWithTx(tx, userID)
		if err != nil {
			return err
		}
		if err := releaseAllExternalIdentitiesWithTx(tx, userID); err != nil {
			return err
		}
		if err := deleteUserOAuthBindingsByUserId(tx, userID); err != nil {
			return err
		}
		for _, table := range []any{&AuthFlow{}, &PasskeyCredential{}} {
			if err := tx.Unscoped().Where("user_id = ?", userID).Delete(table).Error; err != nil {
				return err
			}
		}
		return tx.Model(&User{}).Where("id = ?", userID).Updates(map[string]any{
			"access_token":            nil,
			"access_token_created_at": nil,
			"email":                   "",
			"github_id":               "",
			"discord_id":              "",
			"oidc_id":                 "",
			"wechat_id":               "",
			"telegram_id":             "",
			"linux_do_id":             "",
		}).Error
	}); err != nil {
		return 0, err
	}
	if err := PublishUserAuthCache(userID); err != nil {
		return revokedAccessTokens, err
	}
	return revokedAccessTokens, nil
}

// transferSubAccountChannelsWithTx hands subID's channels to parentID while
// marking them as transferred in other_info so credential-bearing fields stay
// redacted from non-root callers even after creator_id changes.
func transferSubAccountChannelsWithTx(tx *gorm.DB, subID int, parentID int) error {
	var channels []Channel
	if err := tx.Select("id", "other_info").Where("creator_id = ?", subID).Find(&channels).Error; err != nil {
		return err
	}
	for i := range channels {
		info := channels[i].GetOtherInfo()
		info["transferred_from_sub_account"] = true
		channels[i].SetOtherInfo(info)
		if err := tx.Model(&Channel{}).Where("id = ?", channels[i].Id).Updates(map[string]any{
			"creator_id": parentID,
			"other_info": channels[i].OtherInfo,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// CreateSubAccount inserts sub as a supplier sub-account of parentID. The
// parent row is locked so concurrent creations cannot exceed the effective
// limit (the parent's per-user override if set, otherwise defaultLimit), and
// the parent must be an enabled, top-level non-root supplier admin. The caller
// supplies Username, DisplayName, Remark and the plaintext Password; the
// role, parent and forced password change are set here.
func CreateSubAccount(parentID int, sub *User, defaultLimit int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var parent User
		if err := lockForUpdate(tx).Select("id", "role", "status", "parent_id", "setting").First(&parent, parentID).Error; err != nil {
			return err
		}
		if parent.Role != common.RoleAdminUser || parent.Status != common.UserStatusEnabled || parent.ParentId != 0 {
			return ErrSubAccountParentInvalid
		}
		limit := ResolveSubAccountLimit(&parent, defaultLimit)
		var count int64
		if err := tx.Model(&User{}).Where("parent_id = ?", parentID).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(limit) {
			return ErrSubAccountLimitReached
		}
		sub.ParentId = parentID
		sub.Role = common.RoleAdminUser
		sub.Status = common.UserStatusEnabled
		sub.MustChangePassword = true
		return sub.InsertWithTx(tx, 0)
	})
}

// ListSubAccounts returns parentID's live sub-accounts with the number of
// channels each one created.
func ListSubAccounts(parentID int) ([]SubAccountSummary, error) {
	summaries := make([]SubAccountSummary, 0)
	if parentID <= 0 {
		return summaries, nil
	}
	err := DB.Model(&User{}).
		Select("id", "username", "display_name", "remark", "status", "created_at", "last_login_at", "must_change_password").
		Where("parent_id = ?", parentID).
		Order("id").
		Find(&summaries).Error
	if err != nil || len(summaries) == 0 {
		return summaries, err
	}
	ids := make([]int, len(summaries))
	for i := range summaries {
		ids[i] = summaries[i].Id
	}
	var counts []struct {
		CreatorId int
		Total     int64
	}
	if err := DB.Model(&Channel{}).Select("creator_id, count(*) as total").Where("creator_id IN ?", ids).Group("creator_id").Find(&counts).Error; err != nil {
		return nil, err
	}
	byCreator := make(map[int]int64, len(counts))
	for _, row := range counts {
		byCreator[row.CreatorId] = row.Total
	}
	for i := range summaries {
		summaries[i].ChannelCount = byCreator[summaries[i].Id]
	}
	return summaries, nil
}

// GetSubAccount loads the live sub-account subID only if it belongs to
// parentID; any other id yields gorm.ErrRecordNotFound.
func GetSubAccount(parentID int, subID int) (*User, error) {
	var user User
	if parentID <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := DB.Where("id = ? AND parent_id = ?", subID, parentID).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// DeleteSubAccount deletes a supplier sub-account like Delete and, in the
// same transaction, hands its channels to the top-level supplier so they keep
// a living owner who can edit them without exposing the sub-account's stored
// proxy or override credentials.
func (user *User) DeleteSubAccount() (int64, error) {
	if user.Id <= 0 || user.ParentId <= 0 {
		return 0, ErrSubAccountParentInvalid
	}
	return user.delete(nil, func(tx *gorm.DB) error {
		return transferSubAccountChannelsWithTx(tx, user.Id, user.ParentId)
	})
}
