package model

import "gorm.io/gorm"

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

// WhereChannelOwnedBy restricts a channel query to channels created by
// userID and, when includeSubAccounts is set, to channels created by
// userID's sub-accounts as well. A top-level supplier may read and
// enable/disable its sub-accounts' channels but not edit them, so callers
// pass includeSubAccounts only for those actions.
func WhereChannelOwnedBy(query *gorm.DB, userID int, includeSubAccounts bool) *gorm.DB {
	if !includeSubAccounts {
		return query.Where("creator_id = ?", userID)
	}
	return query.Where("(creator_id = ? OR creator_id IN (?))", userID, subAccountIDsQuery(userID))
}
