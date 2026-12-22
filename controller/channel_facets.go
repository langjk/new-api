package controller

import (
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

// channelFacetTTL bounds how long a new region or downstream may be missing from
// the channel list's filter options.
const channelFacetTTL = time.Minute

type channelFacetScope struct {
	db *gorm.DB
	// ownerId is 0 for root, which sees every channel.
	ownerId int
}

type channelFacets struct {
	azureRegions        []string
	dispatchDownstreams []string
	expiresAt           time.Time
}

var (
	channelFacetCache sync.Map // channelFacetScope -> channelFacets
	channelFacetGroup singleflight.Group
)

// visibleChannelFacets returns the filter options taken from every channel the
// caller may read. Computing them reads two text columns of the whole table, so
// they are cached per caller scope. The returned slices are shared: do not modify.
func visibleChannelFacets(callerRole int, callerId int) (channelFacets, error) {
	scope := channelFacetScope{db: model.DB, ownerId: callerId}
	if callerRole >= common.RoleRootUser {
		scope.ownerId = 0
	}
	if cached, ok := channelFacetCache.Load(scope); ok && time.Now().Before(cached.(channelFacets).expiresAt) {
		return cached.(channelFacets), nil
	}
	loaded, err, _ := channelFacetGroup.Do(fmt.Sprintf("%p:%d", scope.db, scope.ownerId), func() (any, error) {
		var channels []*model.Channel
		if err := applyChannelOwnerFilter(scope.db.Model(&model.Channel{}), callerRole, callerId).
			Select("azure_meta", "dispatch_info").
			Where("(azure_meta IS NOT NULL AND azure_meta <> ?) OR (dispatch_info IS NOT NULL AND dispatch_info <> ?)", "", "").
			Find(&channels).Error; err != nil {
			return nil, err
		}
		facets := channelFacets{
			azureRegions:        channelAzureRegions(channels),
			dispatchDownstreams: channelDispatchDownstreams(channels),
			expiresAt:           time.Now().Add(channelFacetTTL),
		}
		channelFacetCache.Store(scope, facets)
		return facets, nil
	})
	if err != nil {
		return channelFacets{}, err
	}
	return loaded.(channelFacets), nil
}
