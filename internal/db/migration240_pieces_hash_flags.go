package db

// migration240 §59.834：补全 4 站 supports_pieces_hash_api 漏标。
//
// 243 id=2 辅种任务实测（2026-12-29）：60 个 flag=true 站点 API 全部有效；
// 另实测发现有 4 个 flag=false/缺键但 /api/pieces-hash 真实可用并命中
// （修道院/樱花/萝莉/野马）。其中樱花/萝莉/野马在 sites.json 种子中补
// true（启动 SyncSeedSites 自动写库），修道院不在 sites.json（migration33
// 骨架建站，supported_sites.json 已声明 true 但 SupportedSite 未消费该
// 字段），故用本 migration 对存量库一次性补标（四站幂等收敛，sites.json
// 三站同步为双保险）。
//
// 注意：本 migration 只修数据标记，不改变引擎匹配闸门语义——当前
// supportsPiecesHash() 为 config flag OR adapter 能力，NexusPHPAdapter
// 恒 true，flag=false 的 NP 站仍会走 L0 批量预查（失败后回退 L2）。

import (
	"gorm.io/gorm"

	"github.com/ranfish/pt-forward/internal/model"
)

var piecesHashFlagFixDomains = []string{
	"xdypt.vip",        // 修道院
	"pt.yinghuapt.top", // 樱花
	"mua.xloli.cc",     // 萝莉
	"www.yemapt.org",   // 野马
}

func init() {
	RegisterMigration(240, "pieces_hash_flag_four_sites", func(gormDB *gorm.DB) error {
		return gormDB.Model(&model.Site{}).
			Where("domain IN ?", piecesHashFlagFixDomains).
			Update("supports_pieces_hash_api", true).Error
	})
}
