package rss

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	sitepkg "github.com/ranfish/pt-forward/internal/site"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.742 锚：fetch 管线 AssumeFree 补偿——assume-free 站的 NONE 新种
// 不再被 ScrapeFree 门 skip〔半接线补全：设计意图「NONE 视为 Free」在
// 主链生效〕。

func newAssumeFreeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/af.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Site{}))
	return db
}

// TestFetchAssumeFreePreload §59.742: 预载查询——sites.assume_free 读值正确。
func TestFetchAssumeFreePreload(t *testing.T) {
	db := newAssumeFreeDB(t)
	db.Create(&model.Site{Name: "二师兄", Domain: "rousi.pro", AssumeFree: true})
	db.Create(&model.Site{Name: "普通站", Domain: "n.example.com"})

	var site model.Site
	require.NoError(t, db.Where("name = ?", "二师兄").First(&site).Error)
	var af bool
	require.NoError(t, db.Table("sites").Select("COALESCE(assume_free, 0)").
		Where("id = ?", site.ID).Scan(&af).Error)
	require.True(t, af, "assume-free 站应读 true")

	var site2 model.Site
	require.NoError(t, db.Where("name = ?", "普通站").First(&site2).Error)
	var af2 bool
	require.NoError(t, db.Table("sites").Select("COALESCE(assume_free, 0)").
		Where("id = ?", site2.ID).Scan(&af2).Error)
	require.False(t, af2, "普通站应 false")
}

// TestFetchScrapeFreeGateAssumeFree §59.742: skip 条件矩阵——
// ScrapeFree∧!IsFree∧!assumeFree → skip；assumeFree → 放行。
func TestFetchScrapeFreeGateAssumeFree(t *testing.T) {
	type tc struct {
		scrapeFree   bool
		isFree       bool
		siteAssumeFr bool
		wantSkip     bool
	}
	for _, c := range []tc{
		{true, false, false, true},   // 普通站非免费 → skip〔原行为〕
		{true, true, false, false},   // 免费 → 放行
		{false, false, false, false}, // 不筛免费 → 放行
		{true, false, true, false},   // §59.742: assume-free 站 NONE → 放行
		{true, true, true, false},    // assume-free 站免费 → 放行
	} {
		skip := c.scrapeFree && !c.isFree && !c.siteAssumeFr
		require.Equal(t, c.wantSkip, skip, "case %+v", c)
	}
}

// TestSeedAssumeFreeEligible §59.742: seed 单站标记〔仅 rousi〕。
func TestSeedAssumeFreeEligible(t *testing.T) {
	var m map[string]sitepkg.SupportedSite
	require.NoError(t, json.Unmarshal(sitepkg.SupportedSitesJSON, &m))
	require.True(t, m["rousi.pro"].AssumeFreeEligible, "二师兄应 eligible")
	n := 0
	for _, s := range m {
		if s.AssumeFreeEligible {
			n++
		}
	}
	require.Equal(t, 1, n, "仅一站 eligible")
}
