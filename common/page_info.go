package common

import (
	"math"
	"strconv"

	"github.com/gin-gonic/gin"
)

type PageInfo struct {
	Page     int `json:"page"`      // page num 页码
	PageSize int `json:"page_size"` // page size 页大小

	Total int `json:"total"` // 总条数，后设置
	Items any `json:"items"` // 数据，后设置
}

func (p *PageInfo) GetStartIdx() int {
	page := max(p.Page, 1)
	pageSize := max(p.PageSize, 1)
	if page-1 > math.MaxInt/pageSize {
		return math.MaxInt
	}
	return (page - 1) * pageSize
}

func (p *PageInfo) GetEndIdx() int {
	page := max(p.Page, 1)
	pageSize := max(p.PageSize, 1)
	if page > math.MaxInt/pageSize {
		return math.MaxInt
	}
	return page * pageSize
}

func (p *PageInfo) GetPageSize() int {
	return p.PageSize
}

func (p *PageInfo) GetPage() int {
	return p.Page
}

func (p *PageInfo) SetTotal(total int) {
	p.Total = total
}

func (p *PageInfo) SetItems(items any) {
	p.Items = items
}

func GetPageQuery(c *gin.Context) *PageInfo {
	pageInfo := &PageInfo{}
	// 手动获取并处理每个参数
	if page, err := strconv.Atoi(c.Query("p")); err == nil && page >= 1 {
		pageInfo.Page = page
	} else {
		pageInfo.Page = 1
	}
	if pageSize, err := strconv.Atoi(c.Query("page_size")); err == nil && pageSize > 0 {
		pageInfo.PageSize = pageSize
	}

	if pageInfo.PageSize <= 0 {
		// 兼容
		if pageSize, err := strconv.Atoi(c.Query("ps")); err == nil && pageSize > 0 {
			pageInfo.PageSize = pageSize
		}
		if pageInfo.PageSize <= 0 {
			if pageSize, err := strconv.Atoi(c.Query("size")); err == nil && pageSize > 0 { // token page
				pageInfo.PageSize = pageSize
			}
		}
		if pageInfo.PageSize <= 0 {
			pageInfo.PageSize = ItemsPerPage
		}
	}

	if pageInfo.PageSize > 100 {
		pageInfo.PageSize = 100
	}

	return pageInfo
}
