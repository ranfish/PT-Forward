package db

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.745 锚：青蛙 HDR 标签值集扩展 migration。

func newFrogHDRTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/frog.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Site{}))
	return db
}

// TestMigrateFrogHDRTagKeys_Extends §59.745: HDR(7) keys 扩展 3 键。
func TestMigrateFrogHDRTagKeys_Extends(t *testing.T) {
	db := newFrogHDRTestDB(t)

	// 青蛙初始配置〔HDR(7) 只有 tag.hdr10——§59.744 Bug 2 原状〕
	original := `{"enabled":true,"form_fields":{"tags":"tags[4][]"},"value_mappings":{"tags":[{"label":"HDR","value":"7","standard_keys":["tag.hdr10"]},{"label":"HDR10+","value":"13","standard_keys":["tag.hdr10_plus"]}]}}`
	db.Create(&model.Site{Name: "青蛙", Domain: "www.qingwapt.com", PublishFormConfig: original})

	// 跑 migration
	require.NoError(t, migrateFrogHDRTagKeys(db))

	// 验证
	var config string
	db.Table("sites").Where("domain = ?", "www.qingwapt.com").Select("publish_form_config").Scan(&config)
	var fc map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(config), &fc))
	tags := fc["value_mappings"].(map[string]interface{})["tags"].([]interface{})
	for _, item := range tags {
		tag := item.(map[string]interface{})
		if tag["value"] == "7" {
			keys := tag["standard_keys"].([]interface{})
			require.Equal(t, "tag.hdr10", keys[0])
			require.Equal(t, "tag.hdr_vivid", keys[1])
			require.Equal(t, "tag.hlg", keys[2])
			require.Len(t, keys, 3)
		}
	}
}

// TestMigrateFrogHDRTagKeys_Idempotent §59.745: 已扩展则零操作〔幂等〕。
func TestMigrateFrogHDRTagKeys_Idempotent(t *testing.T) {
	db := newFrogHDRTestDB(t)

	// 已是扩展后的配置
	extended := `{"enabled":true,"form_fields":{"tags":"tags[4][]"},"value_mappings":{"tags":[{"label":"HDR","value":"7","standard_keys":["tag.hdr10","tag.hdr_vivid","tag.hlg"]}]}}`
	db.Create(&model.Site{Name: "青蛙", Domain: "www.qingwapt.com", PublishFormConfig: extended})

	// 跑 migration——应幂等
	require.NoError(t, migrateFrogHDRTagKeys(db))

	// 验证未变
	var config string
	db.Table("sites").Where("domain = ?", "www.qingwapt.com").Select("publish_form_config").Scan(&config)
	require.Contains(t, config, "tag.hdr_vivid")
	require.Contains(t, config, "tag.hlg")
}

// TestMigrateFrogHDRTagKeys_NoSite §59.745: 站不存在跳过。
func TestMigrateFrogHDRTagKeys_NoSite(t *testing.T) {
	db := newFrogHDRTestDB(t)
	// 无青蛙站——migration 应跳过不报错
	require.NoError(t, migrateFrogHDRTagKeys(db))
}

// TestMigrateFrogHDRTagKeys_NotFrogSite §59.745: 其它站不受影响。
func TestMigrateFrogHDRTagKeys_NotFrogSite(t *testing.T) {
	db := newFrogHDRTestDB(t)

	other := `{"enabled":true,"value_mappings":{"tags":[{"label":"HDR","value":"99","standard_keys":["tag.hdr10"]}]}}`
	db.Create(&model.Site{Name: "其它站", Domain: "other.example.com", PublishFormConfig: other})

	require.NoError(t, migrateFrogHDRTagKeys(db))

	var config string
	db.Table("sites").Where("domain = ?", "other.example.com").Select("publish_form_config").Scan(&config)
	require.Contains(t, config, `"tag.hdr10"`)
	require.NotContains(t, config, "tag.hdr_vivid")
}
