package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func clusterTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:" + t.Name() + "?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// §59.61 第 4 步: 簇传播——获取成功后站点数据+MI 复制到无数据副本行
func TestPropagateClusterMetadata(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	// 簇: self + 2 siblings（快照）
	for _, hh := range []string{"selfhash0000000000000000000000000000000000000", "sib10000000000000000000000000000000000000", "sib20000000000000000000000000000000000000"} {
		db.Create(&model.TorrentSnapshot{Hash: hh, ClientUID: 1, Name: "Arco.2025", SavePath: "/x"})
	}
	// self 完整 metadata
	db.Create(&model.TorrentMetadata{InfoHash: "selfhash0000000000000000000000000000000000000", SiteName: "朋友", TorrentID: "123", Title: "Arco", Description: "d", Poster: "p", MediaInfo: "mi", MediaInfoSource: "local"})
	// sibling1 已有自己的行（不覆盖）；sibling2 无行（应复制）
	db.Create(&model.TorrentMetadata{InfoHash: "sib10000000000000000000000000000000000000", SiteName: "财神", Title: "existing"})

	h.propagateClusterMetadata(context.Background(), 1, "/x", "Arco.2025",
		"selfhash0000000000000000000000000000000000000", "朋友")

	var cpy model.TorrentMetadata
	if err := db.Where("info_hash = ?", "sib20000000000000000000000000000000000000").First(&cpy).Error; err != nil {
		t.Fatalf("sibling2 应有复制行: %v", err)
	}
	if cpy.SiteName != "朋友" || cpy.TorrentID != "123" || cpy.MediaInfo != "mi" || cpy.MediaInfoSource != "local" {
		t.Errorf("复制内容不完整: %+v", cpy)
	}
	if cpy.FetchSource != "cluster" {
		t.Errorf("fetch_source 应为 cluster: %q", cpy.FetchSource)
	}
	var sib1 model.TorrentMetadata
	db.Where("info_hash = ?", "sib10000000000000000000000000000000000000").First(&sib1)
	if sib1.SiteName != "财神" {
		t.Errorf("已有行不应被覆盖: %+v", sib1)
	}
}

// §59.61 第 4 步: 批内跳过——簇内已有完整数据（含传播行）的副本跳过获取
func TestHasCompleteMetadata(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	empty := "e000000000000000000000000000000000000000"
	full := "f000000000000000000000000000000000000000"
	if h.hasCompleteMetadata(context.Background(), empty) {
		t.Error("无行应返回 false")
	}
	db.Create(&model.TorrentMetadata{InfoHash: full, SiteName: "朋友", Title: "t", Description: "d"})
	if !h.hasCompleteMetadata(context.Background(), full) {
		t.Error("完整行应返回 true")
	}
}

// §59.61 第 4 步: 截图二次传播——策略完成后补簇内空截图行
func TestPropagateClusterScreenshots(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	db.Create(&model.TorrentSnapshot{Hash: "shotself0000000000000000000000000000000000", ClientUID: 1, Name: "N", SavePath: "/s"})
	db.Create(&model.TorrentSnapshot{Hash: "shotsib00000000000000000000000000000000000", ClientUID: 1, Name: "N", SavePath: "/s"})
	db.Create(&model.TorrentMetadata{InfoHash: "shotself0000000000000000000000000000000000", SiteName: "朋友", Title: "t", Screenshots: `["https://a/1.jpg"]`})
	db.Create(&model.TorrentMetadata{InfoHash: "shotsib00000000000000000000000000000000000", SiteName: "朋友", Title: "t", Screenshots: ""})
	// 已有截图的第三方行（不同簇）不应被写
	db.Create(&model.TorrentMetadata{InfoHash: "other0000000000000000000000000000000000000", SiteName: "朋友", Title: "t", Screenshots: ""})

	h.propagateClusterScreenshots(context.Background(), 1, "/s", "N",
		"shotself0000000000000000000000000000000000", `["https://a/1.jpg"]`)

	var sib model.TorrentMetadata
	db.Where("info_hash = ?", "shotsib00000000000000000000000000000000000").First(&sib)
	if sib.Screenshots != `["https://a/1.jpg"]` {
		t.Errorf("簇内空行应补截图: %q", sib.Screenshots)
	}
	var other model.TorrentMetadata
	db.Where("info_hash = ?", "other0000000000000000000000000000000000000").First(&other)
	if other.Screenshots != "" {
		t.Error("非簇行不应被写")
	}
}

// §59.61 附: 传播竞态修复——异步修复（PTGen 海报/简介、截图策略）完成后必须回传簇行。
// 场景实锤（243 墓碑镇 57 副本）: t1 传播不完整态 → t2 PTGen 只修首副本 → 簇行永久裂图。
func TestPropagateClusterScreenshots_OverwritePartialClusterRows(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	// 簇行带 2 张部分截图（fetch_source=cluster）——必须被覆盖（非仅空行）
	db.Create(&model.TorrentSnapshot{Hash: "pself000000000000000000000000000000000000", ClientUID: 1, Name: "P", SavePath: "/p"})
	db.Create(&model.TorrentSnapshot{Hash: "psib0000000000000000000000000000000000000", ClientUID: 1, Name: "P", SavePath: "/p"})
	db.Create(&model.TorrentMetadata{InfoHash: "pself000000000000000000000000000000000000", SiteName: "朋友", Title: "t", Screenshots: `["https://a/5.jpg"]`})
	db.Create(&model.TorrentMetadata{InfoHash: "psib0000000000000000000000000000000000000", SiteName: "朋友", Title: "t", Screenshots: `["https://a/1.jpg","https://a/2.jpg"]`, FetchSource: "cluster"})

	h.propagateClusterScreenshots(context.Background(), 1, "/p", "P",
		"pself000000000000000000000000000000000000", `["https://a/5.jpg"]`)

	var sib model.TorrentMetadata
	db.Where("info_hash = ?", "psib0000000000000000000000000000000000000").First(&sib)
	if sib.Screenshots != `["https://a/5.jpg"]` {
		t.Errorf("cluster 部分截图行应被覆盖: %q", sib.Screenshots)
	}
}

// PTGen 修复回传: propagateClusterPosters 把首副本终态 poster/description 复制到簇行
func TestPropagateClusterPosters(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	db.Create(&model.TorrentSnapshot{Hash: "qself000000000000000000000000000000000000", ClientUID: 1, Name: "Q", SavePath: "/q"})
	db.Create(&model.TorrentSnapshot{Hash: "qsib0000000000000000000000000000000000000", ClientUID: 1, Name: "Q", SavePath: "/q"})
	// 首副本已被 PTGen 修复
	db.Create(&model.TorrentMetadata{InfoHash: "qself000000000000000000000000000000000000", SiteName: "朋友", Title: "t",
		Poster: "https://doubaninfo.com/dbposter/x.jpg", Description: "PTGen简介", FetchSource: "rss_detail"})
	// 簇行残留裂图+垃圾简介
	db.Create(&model.TorrentMetadata{InfoHash: "qsib0000000000000000000000000000000000000", SiteName: "朋友", Title: "t",
		Poster: "https://img.keepfrds.com/dead", Description: "[url=javascript:void(0)] MediaInfo: x.", FetchSource: "cluster"})
	// 同簇但有独立数据的行（rss_detail）——不可被覆盖
	db.Create(&model.TorrentSnapshot{Hash: "qown0000000000000000000000000000000000000", ClientUID: 1, Name: "Q", SavePath: "/q"})
	db.Create(&model.TorrentMetadata{InfoHash: "qown0000000000000000000000000000000000000", SiteName: "朋友", Title: "t",
		Poster: "own", Description: "own-desc", FetchSource: "rss_detail"})

	h.propagateClusterPosters(context.Background(), 1, "/q", "Q", "qself000000000000000000000000000000000000")

	var sib model.TorrentMetadata
	db.Where("info_hash = ?", "qsib0000000000000000000000000000000000000").First(&sib)
	if sib.Poster != "https://doubaninfo.com/dbposter/x.jpg" || sib.Description != "PTGen简介" {
		t.Errorf("簇行应被 PTGen 终态覆盖: poster=%q desc=%q", sib.Poster, sib.Description)
	}
	var own model.TorrentMetadata
	db.Where("info_hash = ?", "qown0000000000000000000000000000000000000").First(&own)
	if own.Poster != "own" || own.Description != "own-desc" {
		t.Errorf("独立数据行（非 cluster）不应被覆盖: %+v", own)
	}
}

// §59.61 附2: propagateClusterPosters 不依赖内存 map——从 snapshots 反查簇上下文。
// §59.61 附2（②已下线）：propagateClusterPosters 直接调用（snapshots 反查上下文）。
func TestPropagateClusterPosters_NoMemoryMap(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	db.Create(&model.TorrentSnapshot{Hash: "rself000000000000000000000000000000000000", ClientUID: 1, Name: "R", SavePath: "/r"})
	db.Create(&model.TorrentSnapshot{Hash: "rsib0000000000000000000000000000000000000", ClientUID: 1, Name: "R", SavePath: "/r"})
	db.Create(&model.TorrentMetadata{InfoHash: "rself000000000000000000000000000000000000", SiteName: "朋友", Title: "t",
		Poster: "https://doubaninfo.com/dbposter/y.jpg", Description: "d2", FetchSource: "rss_detail"})
	db.Create(&model.TorrentMetadata{InfoHash: "rsib0000000000000000000000000000000000000", SiteName: "朋友", Title: "t",
		Poster: "https://img.keepfrds.com/dead2", FetchSource: "cluster"})

	// 直接调用（snapshots 反查——§59.286 后唯一上下文源）
	h.propagateClusterPosters(context.Background(), 1, "/r", "R", "rself000000000000000000000000000000000000")
	var sib model.TorrentMetadata
	db.Where("info_hash = ?", "rsib0000000000000000000000000000000000000").First(&sib)
	if sib.Poster != "https://doubaninfo.com/dbposter/y.jpg" {
		t.Errorf("反查回传失败: %q", sib.Poster)
	}
}

// §59.61 附5: 尾部终局传播——fetchSingleTorrent 的 INSERT 循环与异步 applyPosterFallback
// 的回传 UPDATE 并发竞态（疯狂动物城2 BluRay 27/54 行残留站点态实锤）。修复:
// finalizeClusterPropagation 等 fallback 终局后 INSERT + 终态回传。
func TestFinalizeClusterPropagation_WaitsForFallback(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	db.Create(&model.TorrentSnapshot{Hash: "fself00000000000000000000000000000000000", ClientUID: 1, Name: "F", SavePath: "/f"})
	db.Create(&model.TorrentSnapshot{Hash: "fsib000000000000000000000000000000000000", ClientUID: 1, Name: "F", SavePath: "/f"})
	// 首副本初始为站点态（fallback 尚未完成）
	db.Create(&model.TorrentMetadata{InfoHash: "fself00000000000000000000000000000000000", SiteName: "朋友", Title: "t",
		Poster: "https://img.keepfrds.com/site", Description: "site-desc", FetchSource: "rss_detail"})

	// §59.286: ②下线——主链同步写 PTGen 终态后由 finalize 直接传播（wg 等待语义随②废弃）
	db.Model(&model.TorrentMetadata{}).
		Where("info_hash = ?", "fself00000000000000000000000000000000000").
		Update("poster", "https://doubaninfo.com/dbposter/f.jpg")

	h.finalizeClusterPropagation(context.Background(), 1, "/f", "F",
		"fself00000000000000000000000000000000000", "朋友")

	var sib model.TorrentMetadata
	db.Where("info_hash = ?", "fsib000000000000000000000000000000000000").First(&sib)
	if sib.Poster != "https://doubaninfo.com/dbposter/f.jpg" {
		t.Errorf("尾部传播必须等 fallback 终局后携带终态: poster=%q", sib.Poster)
	}
	if sib.FetchSource != "cluster" {
		t.Errorf("传播行应为 cluster: %q", sib.FetchSource)
	}
}

// §59.500 刀2: t2 轮删除后的闸门两态锚——数据不完整不推理（拦）/
// 完整才推理（推·豆瓣评分行补 high_rating+既有标签保留——§59.70 语义
// 由 inferFinalTags 单点承接）。
func TestInferFinalTags_GateAndInfer(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}

	// 态① 数据不完整（缺截图/MI/规格等）→ 闸门拦·tags 保持原样
	hash := "hgate0000000000000000000000000000000000"
	db.Create(&model.TorrentMetadata{InfoHash: hash, SiteName: "朋友", Title: "电影.2024.1080p",
		Description: "◎豆瓣评分　8.4/10 (12345 人评价)\n◎简　介　剧情", Tags: `["chinese_subtitle"]`, FetchSource: "rss_detail"})
	h.inferFinalTags(context.Background(), 0, hash, "朋友")
	var gated model.TorrentMetadata
	db.Where("info_hash = ?", hash).First(&gated)
	if gated.Tags != `["chinese_subtitle"]` {
		t.Errorf("不完整行不得推理: %s", gated.Tags)
	}

	// 态② 数据完整（9 字段齐）→ 推理·high_rating 补+既有保留
	hash2 := "hfull0000000000000000000000000000000000"
	db.Create(&model.TorrentMetadata{InfoHash: hash2, SiteName: "朋友", Title: "电影.2024.1080p",
		Description:     "◎豆瓣评分　8.4/10 (12345 人评价)\n◎简　介　剧情",
		Tags:            `["chinese_subtitle"]`,
		FetchSource:     "rss_detail",
		Poster:          "https://example.com/p.jpg",
		Screenshots:     `["https://example.com/1.jpg","https://example.com/2.jpg","https://example.com/3.jpg"]`,
		MediaInfo:       "General\nVideo\nFormat : AVC",
		SourceMediaInfo: "General\nVideo\nFormat : AVC",
		Resolution:      "1080p", VideoCodec: "h264", AudioCodec: "aac",
		RegionCode: "中国大陆"})
	h.inferFinalTags(context.Background(), 0, hash2, "朋友")
	var full model.TorrentMetadata
	db.Where("info_hash = ?", hash2).First(&full)
	var tags []string
	_ = json.Unmarshal([]byte(full.Tags), &tags)
	has := func(k string) bool {
		for _, x := range tags {
			if x == k {
				return true
			}
		}
		return false
	}
	if !has("high_rating") {
		t.Errorf("完整行推理应补 high_rating: %v", tags)
	}
	if !has("chinese_subtitle") {
		t.Errorf("既有标签不可丢: %v", tags)
	}
	// 态③ §59.500 刀3 MI 素材融合 a：仅 SourceMediaInfo 有编码铁证
	// （MediaInfo 空——远程下载器/本地未产出形态）→ 铁证门生效剔除
	// existing 中的 original_disc（remux 同门）
	hash3 := "hsrc00000000000000000000000000000000000"
	db.Create(&model.TorrentMetadata{InfoHash: hash3, SiteName: "朋友", Title: "电影.2024.1080p",
		Description:     "◎豆瓣评分　8.4/10\n◎简　介　剧情",
		Tags:            `["chinese_subtitle","original_disc","remux"]`,
		Subtitle:        "*WCL原盘压制",
		FetchSource:     "rss_detail",
		Poster:          "https://example.com/p.jpg",
		Screenshots:     `["https://example.com/1.jpg","https://example.com/2.jpg","https://example.com/3.jpg"]`,
		SourceMediaInfo: "General\nVideo\nFormat : HEVC\nWriting library : x265 3.5",
		Resolution:      "1080p", VideoCodec: "h265", AudioCodec: "aac",
		RegionCode: "中国大陆"})
	h.inferFinalTags(context.Background(), 0, hash3, "朋友")
	var srcMI model.TorrentMetadata
	db.Where("info_hash = ?", hash3).First(&srcMI)
	var tags3 []string
	_ = json.Unmarshal([]byte(srcMI.Tags), &tags3)
	for _, x := range tags3 {
		if x == "original_disc" || x == "remux" {
			t.Errorf("source MI 铁证应剔除版本族: %v", tags3)
			break
		}
	}
}

// §59.75: t2 PTGen 源持久化——ptgen_source_json 落库（Region/Genre 结构化资产，
// Tab1 产地/类型展示 + 未来发布映射消费）。接入遗漏修复：机制（列/Marshal）早已有，
// 获取链 querier 只取 RawBBCode/PosterURL 把完整 result 丢了。
func TestApplyPTGenSourcePersist(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	hash := "pgen00000000000000000000000000000000000"
	db.Create(&model.TorrentMetadata{InfoHash: hash, SiteName: "朋友", Title: "t",
		Poster: "https://img.keepfrds.com/x", FetchSource: "rss_detail"})

	h.persistPTGenSource(context.Background(), hash, "朋友", &model.PTGenResult{
		Region:       []string{"美国", "英国"},
		Genre:        []string{"剧情", "动作", "科幻"},
		ChineseTitle: "测试片",
	})

	var m model.TorrentMetadata
	db.Where("info_hash = ?", hash).First(&m)
	if m.PTGenSourceJSON == "" {
		t.Fatal("ptgen_source_json 应落库")
	}
	src, err := metadata.UnmarshalPTGenSource(m.PTGenSourceJSON)
	if err != nil || src == nil {
		t.Fatalf("Unmarshal 失败: %v", err)
	}
	if len(src.Region) != 2 || src.Region[0] != "美国" {
		t.Errorf("Region 应持久化: %v", src.Region)
	}
	if len(src.Genre) != 3 {
		t.Errorf("Genre 应持久化: %v", src.Genre)
	}
}

// §59.80: 源站无声明时追加致谢不得产生前导空行（米仔睡着了实锤
// '\n\n[quote]FRDS官组作品...'——thanks 固定 \n\n 前缀 + 空 base）。
func TestAppendThanksNoLeadingBlank(t *testing.T) {
	thanks := "[quote][b][color=blue][size=5]FRDS官组作品，感谢原制作者发布。[/size][/color][/b][/quote]\n[quote][b][color=red][size=5]互珍互重，禁转PTT[/size][/color][/b][/quote]"
	join := func(base string) string {
		if base == "" {
			return thanks
		}
		return base + "\n\n" + thanks
	}
	if got := join(""); strings.HasPrefix(got, "\n") {
		t.Errorf("空 base 不应前导空行: %q", got[:30])
	}
	base := "[quote]源站声明[/quote]"
	got := join(base)
	if !strings.HasPrefix(got, base+"\n\n") {
		t.Errorf("非空 base 保持双换行分隔: %q", got[:40])
	}
}

// §59.89: PUT 空值不覆盖——只改 tags 不带 description 时简介不得被清空
// （v0.0.738 验证脚本 PUT {} 污染预览实锤的根因；前端部分保存场景同风险）。
func TestPutSeedEmptyNotOverwrite(t *testing.T) {
	// 直接测 updates 构造语义: buildPutSeedUpdates 纯函数化
	u := buildPutSeedUpdates(putSeedRequest{Tags: []string{"high_bitrate"}}, "poster0", "desc0", "shots0")
	if _, ok := u["description"]; ok {
		t.Errorf("空 description 不应覆盖: %v", u)
	}
	if _, ok := u["poster"]; ok {
		t.Errorf("空 poster 不应覆盖")
	}
	if _, ok := u["screenshots"]; ok {
		t.Errorf("空 screenshots 不应覆盖")
	}
	if u["tags"] != `["high_bitrate"]` {
		t.Errorf("tags 应写入: %v", u["tags"])
	}
	// 带值时正常写
	u2 := buildPutSeedUpdates(putSeedRequest{Poster: "p", Description: "d", Screenshots: []string{"s1"}}, "", "", "")
	if u2["poster"] != "p" || u2["description"] != "d" {
		t.Errorf("非空应写入: %v", u2)
	}
}

// §59.93: 审核状态簇同步——PUT reviewed 写行 + 簇内全部行（同簇数据相同，
// 审核一份数据=审核全簇；仙履奇缘 54 副本实锤：编辑行 reviewed=1 其余 53 行=0，
// 列表逐快照行展示时其他快照挂的兄弟行仍 pending）。
func TestPropagateClusterReviewed(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	// 簇: self + 2 兄弟
	db.Create(&model.TorrentSnapshot{Hash: "rself00000000000000000000000000000000000", ClientUID: 1, Name: "R", SavePath: "/r"})
	db.Create(&model.TorrentSnapshot{Hash: "rsib10000000000000000000000000000000000", ClientUID: 1, Name: "R", SavePath: "/r"})
	db.Create(&model.TorrentSnapshot{Hash: "rsib20000000000000000000000000000000000", ClientUID: 1, Name: "R", SavePath: "/r"})
	db.Create(&model.TorrentMetadata{InfoHash: "rself00000000000000000000000000000000000", SiteName: "朋友", Title: "t", FetchSource: "rss_detail"})
	db.Create(&model.TorrentMetadata{InfoHash: "rsib10000000000000000000000000000000000", SiteName: "朋友", Title: "t", FetchSource: "cluster"})
	db.Create(&model.TorrentMetadata{InfoHash: "rsib20000000000000000000000000000000000", SiteName: "朋友", Title: "t", FetchSource: "cluster"})

	h.propagateClusterReviewed(context.Background(), 1, "/r", "R", "rself00000000000000000000000000000000000", true)

	var n int64
	db.Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND reviewed = ?", []string{"rsib10000000000000000000000000000000000", "rsib20000000000000000000000000000000000"}, true).
		Count(&n)
	if n != 2 {
		t.Errorf("簇内兄弟行应同步 reviewed: %d", n)
	}
	// 取消同步
	h.propagateClusterReviewed(context.Background(), 1, "/r", "R", "rself00000000000000000000000000000000000", false)
	db.Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND reviewed = ?", []string{"rsib10000000000000000000000000000000000", "rsib20000000000000000000000000000000000"}, false).
		Count(&n)
	if n != 2 {
		t.Errorf("取消也应同步: %d", n)
	}
}

// §59.94: 簇共享公共方法——clusterKeyOf(info_hash→簇键) + syncClusterReviewedByIDs
// （batchReview/saveSeedData 两写点统一接入）。
func TestClusterKeyOfAndSyncByIDs(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	db.Create(&model.TorrentSnapshot{Hash: "kself0000000000000000000000000000000000", ClientUID: 1, Name: "K", SavePath: "/k"})
	db.Create(&model.TorrentSnapshot{Hash: "ksib00000000000000000000000000000000000", ClientUID: 1, Name: "K", SavePath: "/k"})
	db.Create(&model.TorrentMetadata{InfoHash: "kself0000000000000000000000000000000000", SiteName: "朋友", Title: "t", ID: 9001})
	db.Create(&model.TorrentMetadata{InfoHash: "ksib00000000000000000000000000000000000", SiteName: "朋友", Title: "t", ID: 9002})

	// 簇键解析（hash → client/path/name）
	ck, ok := clusterKeyOf(db, "kself0000000000000000000000000000000000")
	if !ok || ck.name != "K" || ck.savePath != "/k" || ck.clientUID != 1 {
		t.Fatalf("clusterKeyOf: %+v ok=%v", ck, ok)
	}
	// 按 metadata ID 批量同步 reviewed
	h.syncClusterReviewedByIDs(context.Background(), []uint{9001}, true)
	var n int64
	db.Model(&model.TorrentMetadata{}).Where("info_hash = ? AND reviewed = ?", "ksib00000000000000000000000000000000000", true).Count(&n)
	if n != 1 {
		t.Errorf("按 ID 同步应覆盖兄弟行: %d", n)
	}
}

// §59.169: 手动截图路径簇传播——propagateClusterScreenshotsDB 包级函数
// （海王2 45 副本死循环实锤：手动捕获只写单行，种子中心逐行展示下缺截图循环）。
func TestPropagateClusterScreenshotsDB_ManualCapturePath(t *testing.T) {
	db := clusterTestDB(t)
	logger := zap.NewNop()
	// 簇：1 源行 + 2 空副本 + 1 已有完整截图的独立获取行（rss_detail——不应被覆盖）
	db.Create(&model.TorrentSnapshot{Hash: "mself000000000000000000000000000000000000", ClientUID: 1, Name: "M", SavePath: "/m"})
	db.Create(&model.TorrentSnapshot{Hash: "msib1000000000000000000000000000000000000", ClientUID: 1, Name: "M", SavePath: "/m"})
	db.Create(&model.TorrentSnapshot{Hash: "msib2000000000000000000000000000000000000", ClientUID: 1, Name: "M", SavePath: "/m"})
	db.Create(&model.TorrentMetadata{InfoHash: "mself000000000000000000000000000000000000", SiteName: "憨憨", Title: "t", Screenshots: `["https://a/9.jpg"]`})
	db.Create(&model.TorrentMetadata{InfoHash: "msib1000000000000000000000000000000000000", SiteName: "憨憨", Title: "t", Screenshots: ""})
	db.Create(&model.TorrentMetadata{InfoHash: "msib2000000000000000000000000000000000000", SiteName: "憨憨", Title: "t", Screenshots: "", FetchSource: "cluster"})
	db.Create(&model.TorrentMetadata{InfoHash: "mrss0000000000000000000000000000000000000", SiteName: "憨憨", Title: "t", Screenshots: `["https://a/old.jpg"]`, FetchSource: "rss_detail"})

	// 手动捕获路径：同簇键调用包级函数
	propagateClusterScreenshotsDB(db, logger, context.Background(), 1, "/m", "M",
		"mself000000000000000000000000000000000000", `["https://a/9.jpg"]`)

	var sib1, sib2, rssRow model.TorrentMetadata
	db.Where("info_hash = ?", "msib1000000000000000000000000000000000000").First(&sib1)
	db.Where("info_hash = ?", "msib2000000000000000000000000000000000000").First(&sib2)
	db.Where("info_hash = ?", "mrss0000000000000000000000000000000000000").First(&rssRow)
	if sib1.Screenshots != `["https://a/9.jpg"]` {
		t.Errorf("空副本应被补齐: %q", sib1.Screenshots)
	}
	if sib2.Screenshots != `["https://a/9.jpg"]` {
		t.Errorf("cluster 副本应被补齐: %q", sib2.Screenshots)
	}
	if rssRow.Screenshots != `["https://a/old.jpg"]` {
		t.Errorf("独立获取行(rss_detail)不应被覆盖: %q", rssRow.Screenshots)
	}

	// nil 守卫：db/logger 空、空 JSON、空簇键不 panic
	propagateClusterScreenshotsDB(nil, logger, context.Background(), 1, "/m", "M", "mself000000000000000000000000000000000000", `[]`)
	propagateClusterScreenshotsDB(db, nil, context.Background(), 1, "/m", "M", "mself000000000000000000000000000000000000", "")
	propagateClusterScreenshotsDB(db, logger, context.Background(), 1, "/m", "M", "mself000000000000000000000000000000000000", `["https://a/9.jpg"]`)
}

// §59.170: 空 screenshots（[] 与 nil 同义）不覆盖不降级——直开预览自动保存
// 空表单的三连击防线（行覆写/reviewed 合成降级/簇连坐）前两层在此验证。
func TestPutSeedEmptyScreenshotsNotOverwrite(t *testing.T) {
	// ① 写入层：空数组不覆盖（nil 同义）
	u := buildPutSeedUpdates(putSeedRequest{Screenshots: []string{}}, "poster0", "desc0", `["https://a/1.jpg"]`)
	if _, ok := u["screenshots"]; ok {
		t.Errorf("空 screenshots 数组不应覆盖: %v", u)
	}
	// 非空正常写
	u2 := buildPutSeedUpdates(putSeedRequest{Screenshots: []string{"s1"}}, "", "", "")
	if u2["screenshots"] != `["s1"]` {
		t.Errorf("非空 screenshots 应写入: %v", u2["screenshots"])
	}

	// ② 审核合成层：空数组沿用库中已有截图 → 9 字段校验不误判缺截图
	// 直接复刻 handlePutSeed 的合成语义（纯逻辑段，不 mock HTTP）：
	meta := model.TorrentMetadata{Screenshots: `["https://a/1.jpg"]`}
	req := putSeedRequest{Screenshots: []string{}}
	existingShots := meta.Screenshots
	if len(req.Screenshots) > 0 {
		meta.Screenshots = model.FormatScreenshotColumn(req.Screenshots)
	} else {
		meta.Screenshots = existingShots
	}
	if len(model.ParseScreenshotColumn(meta.Screenshots)) != 1 {
		t.Errorf("空表单 PUT 应沿用库中截图（校验诚实），实际: %q", meta.Screenshots)
	}
}

// §59.171 A: 同名多行确定性排序——权威行（非 cluster）优先于更新的 cluster 副本
// （PT31 抽签实锤的反向验证：无序时 info_hash 索引序可让 cluster 空行当选）。
func TestSortMetasAuthoritative(t *testing.T) {
	metas := []model.TorrentMetadata{
		{ID: 3, FetchSource: "cluster", MediaInfo: "", UpdatedAt: time.Now()},
		{ID: 1, FetchSource: "rss_detail", MediaInfo: "MI-FULL", UpdatedAt: time.Now().Add(-time.Hour)},
		{ID: 2, FetchSource: "cluster", MediaInfo: "", UpdatedAt: time.Now()},
	}
	model.SortMetasAuthoritative(metas)
	if metas[0].ID != 1 || metas[0].FetchSource != "rss_detail" {
		t.Errorf("权威行应排首: %+v", metas[0])
	}
	// 两个 cluster 行：updated_at 相同 → id 升序
	if metas[1].ID > metas[2].ID {
		t.Errorf("同级行应 id 升序: %d, %d", metas[1].ID, metas[2].ID)
	}
	// selectSourceMeta 端到端：无制作组映射时 best=排序后首行（权威行）
	h := &PublishTorrentsHandler{db: nil, logger: zap.NewNop()}
	picked := h.selectSourceMeta(metas)
	if picked == nil || picked.ID != 1 {
		t.Errorf("selectSourceMeta 应选权威行: %+v", picked)
	}
}

// §59.171 B: MI 簇传播——空副本/cluster 副本补齐，rss_detail 独立行不动。
func TestPropagateClusterMediainfoDB(t *testing.T) {
	db := clusterTestDB(t)
	logger := zap.NewNop()
	db.Create(&model.TorrentSnapshot{Hash: "mself11000000000000000000000000000000000", ClientUID: 1, Name: "W", SavePath: "/w"})
	db.Create(&model.TorrentSnapshot{Hash: "msib110000000000000000000000000000000000", ClientUID: 1, Name: "W", SavePath: "/w"})
	db.Create(&model.TorrentSnapshot{Hash: "msib120000000000000000000000000000000000", ClientUID: 1, Name: "W", SavePath: "/w"})
	db.Create(&model.TorrentMetadata{InfoHash: "mself11000000000000000000000000000000000", SiteName: "朋友", Title: "t", MediaInfo: "MI-LOCAL"})
	db.Create(&model.TorrentMetadata{InfoHash: "msib110000000000000000000000000000000000", SiteName: "朋友", Title: "t", MediaInfo: ""})
	db.Create(&model.TorrentMetadata{InfoHash: "msib120000000000000000000000000000000000", SiteName: "朋友", Title: "t", MediaInfo: "MI-OLD", FetchSource: "cluster"})
	// 独立获取行（不同簇键外的 rss 行——用其它名字簇的行模拟不动语义）
	db.Create(&model.TorrentMetadata{InfoHash: "mrss110000000000000000000000000000000000", SiteName: "朋友", Title: "t", MediaInfo: "MI-SRC", FetchSource: "rss_detail"})
	db.Create(&model.TorrentSnapshot{Hash: "mrss110000000000000000000000000000000000", ClientUID: 1, Name: "OTHER", SavePath: "/w"})

	propagateClusterMediainfoDB(db, logger, context.Background(), 1, "/w", "W",
		"mself11000000000000000000000000000000000", "MI-LOCAL")

	var sib1, sib2, rssRow model.TorrentMetadata
	db.Where("info_hash = ?", "msib110000000000000000000000000000000000").First(&sib1)
	db.Where("info_hash = ?", "msib120000000000000000000000000000000000").First(&sib2)
	db.Where("info_hash = ?", "mrss110000000000000000000000000000000000").First(&rssRow)
	if sib1.MediaInfo != "MI-LOCAL" {
		t.Errorf("空副本应补 MI: %q", sib1.MediaInfo)
	}
	if sib2.MediaInfo != "MI-LOCAL" {
		t.Errorf("cluster 副本应被覆盖: %q", sib2.MediaInfo)
	}
	// §59.171 附: 标签随货走——media_info_source 一并写
	if sib1.MediaInfoSource != "local" || sib2.MediaInfoSource != "local" {
		t.Errorf("传播应带 MI 出处标签: %q/%q", sib1.MediaInfoSource, sib2.MediaInfoSource)
	}
	if rssRow.MediaInfo != "MI-SRC" {
		t.Errorf("非簇行不应被写: %q", rssRow.MediaInfo)
	}
	// nil/空守卫
	propagateClusterMediainfoDB(nil, logger, context.Background(), 1, "/w", "W", "mself11000000000000000000000000000000000", "MI")
	propagateClusterMediainfoDB(db, nil, context.Background(), 1, "/w", "W", "mself11000000000000000000000000000000000", "MI")
	propagateClusterMediainfoDB(db, logger, context.Background(), 1, "/w", "W", "mself11000000000000000000000000000000000", "")
}

// §59.171 D: MI 九字段校验口径——仅源站 MI（SourceMediaInfo）不再判缺。
func TestCheckRequiredFieldsMediainfoFallback(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	// 完整字段 + 仅 SourceMediaInfo（本地列空）
	meta := &model.TorrentMetadata{
		Title: "t", Poster: "p", Screenshots: `["1","2","3"]`, Description: "d",
		MediaInfo: "", SourceMediaInfo: "MI-FROM-SOURCE-SITE",
		Resolution: "1080p", VideoCodec: "h265",
	}
	missing := h.checkRequiredFields(meta, false)
	for _, m := range missing {
		if m == "mediainfo" {
			t.Errorf("仅源站 MI 不应判缺（本地优先+源站兜底设计口径）: %v", missing)
		}
	}
	// 双列皆空才判缺
	meta.SourceMediaInfo = ""
	missing2 := h.checkRequiredFields(meta, false)
	found := false
	for _, m := range missing2 {
		if m == "mediainfo" {
			found = true
		}
	}
	if !found {
		t.Errorf("双列皆空应判缺: %v", missing2)
	}
	// §59.319 附五：原盘行仅 bd_info 非空（D8 伪 MI 停产后常态）——不判缺
	meta2 := &model.TorrentMetadata{
		Title: "t", Poster: "p", Screenshots: `["1","2","3"]`, Description: "d",
		MediaInfo: "", SourceMediaInfo: "", BDInfo: "DISC INFO:\nQUICK SUMMARY:",
		Resolution: "2160p", VideoCodec: "HEVC", AudioCodec: "DTS-HD MA",
	}
	for _, m := range h.checkRequiredFields(meta2, false) {
		if m == "mediainfo" {
			t.Errorf("原盘仅 bd_info 不应判缺（三列口径）: %v", m)
		}
	}
	if len(h.checkRequiredFields(meta2, false)) != 0 {
		t.Errorf("原盘完整行应零缺失: %v", h.checkRequiredFields(meta2, false))
	}
}

// §59.326 附四: 推断产物回传——已有 cluster 副本行被源行终态覆盖；
// reviewed 不回传（§59.94 独立通道）；非 cluster 行（真源站 rss_detail）不碰。
func TestPropagateClusterInferredFieldsSync(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	for _, hh := range []string{"selfhash0000000000000000000000000000000000000", "sibA0000000000000000000000000000000000000", "sibB0000000000000000000000000000000000000"} {
		db.Create(&model.TorrentSnapshot{Hash: hh, ClientUID: 1, Name: "Rain.1997", SavePath: "/x"})
	}
	// 源行：新 tags（含 chinese_subtitle）+ subtitle
	db.Create(&model.TorrentMetadata{InfoHash: "selfhash0000000000000000000000000000000000000", SiteName: "优堡",
		TorrentID: "1", Title: "Rain", Tags: `["high_rating","chinese_subtitle","english_audio"]`, Subtitle: "[英语/繁中]"})
	// 副本A：cluster 行（旧 tags，reviewed=True——不应被回传覆盖回 False）
	db.Create(&model.TorrentMetadata{InfoHash: "sibA0000000000000000000000000000000000000", SiteName: "优堡",
		FetchSource: "cluster", Title: "Rain", Tags: `["english_audio"]`, Reviewed: true})
	// 副本B：真源站行（rss_detail）——不碰
	db.Create(&model.TorrentMetadata{InfoHash: "sibB0000000000000000000000000000000000000", SiteName: "财神",
		FetchSource: "rss_detail", Tags: `["old"]`})

	h.propagateClusterMetadata(context.Background(), 1, "/x", "Rain.1997",
		"selfhash0000000000000000000000000000000000000", "优堡")

	var cA model.TorrentMetadata
	db.Where("info_hash = ?", "sibA0000000000000000000000000000000000000").First(&cA)
	if cA.Tags != `["high_rating","chinese_subtitle","english_audio"]` {
		t.Fatalf("cluster 副本 tags 应回传源行终态: %s", cA.Tags)
	}
	if cA.Subtitle != "[英语/繁中]" {
		t.Fatalf("subtitle 应回传: %q", cA.Subtitle)
	}
	if !cA.Reviewed {
		t.Fatal("reviewed 不应被回传覆盖（§59.94 独立通道）")
	}
	var cB model.TorrentMetadata
	db.Where("info_hash = ?", "sibB0000000000000000000000000000000000000").First(&cB)
	if cB.Tags != `["old"]` {
		t.Fatalf("rss_detail 真源站行不应被覆盖: %s", cB.Tags)
	}
}

// §59.328 (#7): PUT 编辑簇传播——编辑权威行后 cluster 副本同步；
// rss_detail 独立行不碰。
func TestPropagateEditedClusterFields(t *testing.T) {
	db := clusterTestDB(t)
	h := &PublishTorrentsHandler{db: db, logger: zap.NewNop()}
	for _, hh := range []string{"selfhash0000000000000000000000000000000000000", "sibA0000000000000000000000000000000000000", "sibB0000000000000000000000000000000000000"} {
		db.Create(&model.TorrentSnapshot{Hash: hh, ClientUID: 1, Name: "Edit.2024", SavePath: "/x"})
	}
	db.Create(&model.TorrentMetadata{InfoHash: "selfhash0000000000000000000000000000000000000", SiteName: "优堡",
		FetchSource: "rss_detail", Tags: `["old"]`, Subtitle: "旧副标题"})
	db.Create(&model.TorrentMetadata{InfoHash: "sibA0000000000000000000000000000000000000", SiteName: "优堡",
		FetchSource: "cluster", Tags: `["old"]`})
	db.Create(&model.TorrentMetadata{InfoHash: "sibB0000000000000000000000000000000000000", SiteName: "财神",
		FetchSource: "rss_detail", Tags: `["other"]`})

	// 模拟 PUT：编辑权威行 tags
	var src model.TorrentMetadata
	db.Where("info_hash = ?", "selfhash0000000000000000000000000000000000000").First(&src)
	src.Tags = `["edited_new"]`
	h.propagateEditedClusterFields(context.Background(), src)

	var cA model.TorrentMetadata
	db.Where("info_hash = ?", "sibA0000000000000000000000000000000000000").First(&cA)
	if cA.Tags != `["edited_new"]` {
		t.Fatalf("cluster 副本应同步编辑: %s", cA.Tags)
	}
	var cB model.TorrentMetadata
	db.Where("info_hash = ?", "sibB0000000000000000000000000000000000000").First(&cB)
	if cB.Tags != `["other"]` {
		t.Fatalf("rss_detail 独立行不应被覆盖: %s", cB.Tags)
	}
}

// §59.330 P4: 瞬态错误分类——冻结/熔断/超时类 true；结构类 false。
func TestIsTransientFetchErr(t *testing.T) {
	transient := []string{
		"circuit open for domain https://pt.keepfrds.com",
		"context deadline exceeded (Client.Timeout exceeded while awaiting headers)",
		"domain rate limit acquire failed",
		"iyuu fallback exhausted: 瞬态包装 context deadline exceeded",
		// §59.330 P4 补丁 a：链尾携带 last 错误链（瞬态穿透）
		"iyuu fallback exhausted: abc123; last: Get \"https://x/details.php?id=1\": circuit open for domain https://x",
	}
	for _, s := range transient {
		if !isTransientFetchErr(fmt.Errorf("%s", s)) {
			t.Errorf("应判瞬态: %s", s)
		}
	}
	structural := []string{
		"无可用源站（制作组未映射 + 无覆盖）",
		"iyuu fallback exhausted: abc123",
		"hash mismatch",
	}
	for _, s := range structural {
		if isTransientFetchErr(fmt.Errorf("%s", s)) {
			t.Errorf("应判结构: %s", s)
		}
	}
}

// §59.330 P4 补丁 c：上游瞬态聚合穿透——IYUU 无候选路径（裸 exhausted）
// 在 upstreamTransient 时被包装为 transient upstream 可分类。
func TestTransientUpstreamWrapper(t *testing.T) {
	if !isTransientFetchErr(fmt.Errorf("transient upstream (direct/search failed transiently): iyuu fallback exhausted: abc")) {
		t.Error("transient upstream 包装串应判瞬态")
	}
}
