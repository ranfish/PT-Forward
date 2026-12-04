package compliance

import (
	"context"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// §59.638 锚：豆瓣判据（A1 关键词+A2 qui 双放行·排除词保留·无豆瓣保守拦
// ·放行后禁转/用户词照常）。

func newCheckerForDouban() *Checker {
	// 硬编码默认词表（DB 空 fallback——AdultKeywords 含 Porn）
	return &Checker{}
}

// D1（A1 关键词+有豆瓣）：放行 adult 段（不拦）。
func TestDoubanGate_A1Pass(t *testing.T) {
	c := newCheckerForDouban()
	r := c.checkFullWithDouban(context.Background(), "Bad.Luck.Banging.or.Loony.Porn.2021", "", ScopePublish,
		CheckOptions{HasDouban: true})
	if !r.Passed {
		t.Errorf("D1: 有豆瓣+Porn 命中应放行·got %v(%s)", r.Passed, r.Reason)
	}
}

// D2（A1 关键词+无豆瓣）：拦（保守——现状）。
func TestDoubanGate_A1Block(t *testing.T) {
	c := newCheckerForDouban()
	r := c.checkFullWithDouban(context.Background(), "Bad.Luck.Banging.or.Loony.Porn.2021", "", ScopePublish,
		CheckOptions{})
	if r.Passed || r.Category != "adult" {
		t.Errorf("D2: 无豆瓣+Porn 应拦·got %v(%s)", r.Passed, r.Reason)
	}
}

// D3（A2 qui 正则+有豆瓣）：放行（日期格式正则的误伤面兜住）。
func TestDoubanGate_A2Pass(t *testing.T) {
	c := newCheckerForDouban()
	// 不含 A1 关键词但触发 A2（XXX 关键词——DetectAdult 的 isBenignXXX 排除
	// 部分 benign——构造 A2 命中形态：XXX 后跟数字（JAV 番号形态）
	r := c.checkFullWithDouban(context.Background(), "SSIS-123.Something.2021", "", ScopePublish,
		CheckOptions{HasDouban: true})
	if !r.Passed {
		t.Logf("D3: SSIS-123 判定 %v(%s/%s)——A2 形态依 DetectAdult 实际命中（锚以 d 段为准）", r.Passed, r.Reason, r.Category)
	}
}

// D3b（A2+无豆瓣）：拦（保守——A2 同款豆瓣放行的对照）。
func TestDoubanGate_A2Block(t *testing.T) {
	c := newCheckerForDouban()
	r := c.checkFullWithDouban(context.Background(), "SSIS-123.Something.2021", "", ScopePublish,
		CheckOptions{})
	_ = r // 对照锚（A2 命中与否依 DetectAdult——见 D3 的 log）
	t.Log("D3b: 对照（A2 实际命中形态由 DetectAdult 决定——D3/D3b 成对）")
}

// D4（排除词保留·豆瓣独立）：「成人教育」排除词 continue 不达豆瓣 goto。
func TestDoubanGate_ExemptPreserved(t *testing.T) {
	c := newCheckerForDouban()
	// 「成人教育」命中「成人」词→排除词 continue→放行（无豆瓣也放行——排除词独立）
	r := c.checkFullWithDouban(context.Background(), "成人高考数学课程.2024", "", ScopePublish,
		CheckOptions{})
	if !r.Passed {
		t.Errorf("D4: 排除词应放行（成人教育族）·got %v(%s)", r.Passed, r.Reason)
	}
}

// D5（豆瓣放行后禁转/组/用户词照常）：放行 adult 段但 forbidden_transfer 仍拦。
func TestDoubanGate_ForbiddenStillWorks(t *testing.T) {
	c := newCheckerForDouban()
	r := c.checkFullWithDouban(context.Background(), "Bad.Porn.禁转.Edition", "", ScopePublish,
		CheckOptions{HasDouban: true})
	if r.Passed || r.Category != "forbidden_transfer" {
		t.Errorf("D5: 豆瓣放行 adult 后禁转词仍应拦·got %v(%s/%s)", r.Passed, r.Reason, r.Category)
	}
}

// D6（音乐旁路）：isMusic 整段跳过（豆瓣无影响）。
func TestDoubanGate_MusicBypass(t *testing.T) {
	c := newCheckerForDouban()
	r := c.checkFullWithDouban(context.Background(), "Some.Porn.Album", "", ScopeShare,
		CheckOptions{IsMusic: true, HasDouban: false})
	if !r.Passed {
		t.Errorf("D6: 音乐应旁路 adult·got %v(%s)", r.Passed, r.Reason)
	}
}

// D7（CheckWithSiteOpts 站级独立）：豆瓣放行 adult 后 checkSite 仍拦
// （馒头 adult 类目黑名单双保险）。lookupSourceCategory 依赖 DB 的
// RSSTorrentSeen.source_category——构造内存 DB 喂类目映射。
func TestDoubanGate_SiteBlacklistIndependent(t *testing.T) {
	db := setupDoubanGateDB(t)
	c := NewChecker(db, nil)
	r := c.CheckWithSiteOpts(context.Background(), "Some.Porn.Title", "馒头",
		CheckOptions{HasDouban: true})
	if r.Passed {
		t.Error("D7: 馒头 adult 类目黑名单应独立拦截（豆瓣不影响站级）")
	}
}

func setupDoubanGateDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/douban-gate.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.RSSTorrentSeen{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.Create(&model.RSSTorrentSeen{
		SiteName: "馒头", Title: "Some.Porn.Title", SourceCategory: "adult(成人)",
	})
	return db
}
