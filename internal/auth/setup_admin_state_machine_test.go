package auth

// §59.610 专项锚（审计 26 案·刀2）：SetupAdmin 初始化状态机。
// 案源：docs/代码质量审计/26-管理员初始化状态机.md——原 sync.Once 失败也
// 消耗（首次校验失败后同进程假成功·库空·不重启永久卡死）+ 闭包外二次复检
// （首次成功建号误报 409）+ IsInitialized/Login 等 9 处硬编码 "admin"（非
// admin 用户名建成后完全不可用）。刀1 三处同批根修（v0.0.1711）。
// 本文件：端到端阴阳双锚（阴案 A/B/C 翻转为应有行为+阳案 P 正例）+ 重启
// 权威锚 R + 静态形态锚 S1-S5 + 设计锚（docs/31 D44）。

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
)

const verify26Pw = "NewP@ss123!"

func codeOf26(err error) int {
	if err == nil {
		return 0
	}
	if ae, ok := err.(*model.AppError); ok {
		return ae.Code
	}
	return -1
}

// 阴案锚 A：首次 admin 合规——err==nil+DB admin 数 1+IsInitialized+Login 成功
// （原基线：误报 40900「已存在」·前端走 catch 不自动登录）。
func Test26_AnchorA_FirstSetupSucceeds(t *testing.T) {
	m, db := newAuthManager(t)
	ctx := context.Background()

	err := m.SetupAdmin(ctx, "admin", verify26Pw)
	if err != nil {
		t.Fatalf("首次合规建号应成功（D44 创建成功后自动登录）: %v", err)
	}
	var count int64
	db.Model(&model.User{}).Where("username = ?", "admin").Count(&count)
	if count != 1 {
		t.Errorf("DB admin 数应 1: got %d", count)
	}
	if !m.IsInitialized(ctx) {
		t.Error("IsInitialized 应 true")
	}
	if _, err := m.Login(ctx, "admin", verify26Pw, "127.0.0.1"); err != nil {
		t.Errorf("admin 登录应成功: %v", err)
	}
}

// 阴案锚 B：首次空值 40001→同 manager 再提交合规→成功+库有用户
// （原基线：门闩被失败消耗·第二次假成功 nil·库空·IsInitialized=false）。
func Test26_AnchorB_FailureDoesNotConsumeLatch(t *testing.T) {
	m, db := newAuthManager(t)
	ctx := context.Background()

	err1 := m.SetupAdmin(ctx, "admin", "")
	if codeOf26(err1) != 40001 {
		t.Fatalf("首次空值应 40001: got %v (code=%d)", err1, codeOf26(err1))
	}
	// 失败不消耗门闩——同进程重试应真正建号
	err2 := m.SetupAdmin(ctx, "admin", verify26Pw)
	if err2 != nil {
		t.Fatalf("失败后重试应成功: %v", err2)
	}
	var count int64
	db.Model(&model.User{}).Count(&count)
	if count != 1 {
		t.Errorf("重试后 DB 用户数应 1: got %d", count)
	}
	if !m.IsInitialized(ctx) {
		t.Error("重试后 IsInitialized 应 true")
	}
}

// 阴案锚 C：首次 newadmin 合规——成功+IsInitialized+GetUserInfo+Login 全通
// （原基线：建成但 IsInitialized=false·GetUserInfo=record not found·
// Login=40100·门闩已消耗无法重建）。
func Test26_AnchorC_NonAdminUsernameFullyUsable(t *testing.T) {
	m, _ := newAuthManager(t)
	ctx := context.Background()

	if err := m.SetupAdmin(ctx, "newadmin", verify26Pw); err != nil {
		t.Fatalf("非 admin 用户名建号应成功: %v", err)
	}
	if !m.IsInitialized(ctx) {
		t.Error("newadmin 建成后 IsInitialized 应 true（用户名单一权威）")
	}
	user, err := m.GetUserInfo(ctx)
	if err != nil || user.Username != "newadmin" {
		t.Errorf("GetUserInfo 应返回 newadmin: user=%v err=%v", user, err)
	}
	if _, err := m.Login(ctx, "newadmin", verify26Pw, "127.0.0.1"); err != nil {
		t.Errorf("newadmin 登录应成功（原 Login 硬编码门 40100）: %v", err)
	}
}

// 阳案锚 P：DB 已有 admin→40900（防「重复初始化」回归·原代码此路径正确）。
func Test26_AnchorP_AlreadyInitializedRejects(t *testing.T) {
	m, db := newAuthManager(t)
	ctx := context.Background()
	createAdminUser(t, db, "Admin@123")

	err := m.SetupAdmin(ctx, "admin", verify26Pw)
	if codeOf26(err) != 40900 {
		t.Errorf("已初始化应 40900: got %v (code=%d)", err, codeOf26(err))
	}
	var count int64
	db.Model(&model.User{}).Count(&count)
	if count != 1 {
		t.Errorf("已初始化拒绝不得新建用户: count=%d", count)
	}
}

// 重启权威锚 R：新 manager 实例（进程内缓存空）同 DB——IsInitialized/
// Login 仍成立（DB 为权威·不把既有安装回归成未初始化）。
func Test26_AnchorR_RestartDBAuthority(t *testing.T) {
	ctx := context.Background()
	db := setupAuthDB(t)
	repo := NewGormAuthRepository(db)
	m1, err := NewAuthManager(repo, zap.NewNop())
	if err != nil {
		t.Fatalf("NewAuthManager: %v", err)
	}
	if err := m1.SetupAdmin(ctx, "newadmin", verify26Pw); err != nil {
		t.Fatalf("SetupAdmin: %v", err)
	}

	m2, err := NewAuthManager(repo, zap.NewNop())
	if err != nil {
		t.Fatalf("NewAuthManager(重启实例): %v", err)
	}
	if !m2.IsInitialized(ctx) {
		t.Error("重启后 IsInitialized 应 true（DB 为权威）")
	}
	if _, err := m2.Login(ctx, "newadmin", verify26Pw, "127.0.0.1"); err != nil {
		t.Errorf("重启后 newadmin 登录应成功（GetFirst 权威回退）: %v", err)
	}
}

// 静态形态锚 S1-S5（读 auth.go 原文——注入回退形态逐条可红）。
func Test26_StaticShapeAnchors(t *testing.T) {
	src, err := os.ReadFile("auth.go")
	if err != nil {
		t.Fatalf("read auth.go: %v", err)
	}
	s := string(src)

	// S1: 门闩不得回退 sync.Once（失败也消耗→B 分支回潮）
	// 注：模式取 setupOnce.Do（功能形态）——本文件注释中的历史说明文本不误伤
	if strings.Contains(s, "setupOnce.Do") {
		t.Error("S1: auth.go 不得出现 setupOnce.Do（可重试门闩回退 sync.Once）")
	}
	// S2: 不得回退闭包外二次复检（成功改写 409→A 分支回潮）
	if strings.Contains(s, "setupErr == nil && m.IsInitialized(") {
		t.Error("S2: 不得出现闭包外二次复检形态 setupErr == nil && m.IsInitialized(")
	}
	// S3: 非注释 "admin" 字面量恰 1 处（jwtSubAdmin 契约层常量定义——
	// Login 门/IsInitialized/GetUserInfo 等硬编码全部回潮都会使计数>1）
	literals := 0
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		literals += strings.Count(line, `"admin"`)
	}
	if literals != 1 {
		t.Errorf("S3: 非注释 \"admin\" 字面量应恰 1 处（jwtSubAdmin 常量）: got %d", literals)
	}
	// S4: 可重试门闩须锁保护
	if !strings.Contains(s, "m.setupMu.Lock()") {
		t.Error("S4: SetupAdmin 门闩须 setupMu.Lock() 锁保护")
	}
	// S5: setupDone 置位仅成功路径一处（失败分支置位→门闩消耗回潮）
	if n := strings.Count(s, "m.setupDone = true"); n != 1 {
		t.Errorf("S5: m.setupDone = true 应恰 1 处（仅成功置位）: got %d", n)
	}
}

// 设计锚：docs/31 D44 段须含状态机伪代码（失败不消耗/仅成功置位/用户名
// 单一权威）与 DEPRECATED 口径标注（防文档回潮）。
func Test26_DesignAnchor_D44(t *testing.T) {
	data, err := os.ReadFile("../../docs/31-模块设计决策记录.md")
	if err != nil {
		t.Fatalf("read docs/31: %v", err)
	}
	docs := string(data)
	idx := strings.Index(docs, "**§59.610 状态机伪代码补充")
	if idx <= 0 {
		t.Fatal("docs/31 D44 未找到 §59.610 状态机伪代码补充段")
	}
	region := docs[idx : idx+2000]
	for _, marker := range []string{
		"仅成功置位",            // 门闩语义（失败不消耗）
		"用户名单一权威",          // adminUser helper 权威形态
		"口径以 D44 + 现行代码为准", // DEPRECATED 行口径澄清
	} {
		if !strings.Contains(region, marker) {
			t.Errorf("D44 §59.610 段缺形态标记: %s", marker)
		}
	}
}

// contractViolatingRepo §59.610 追记（复审观察项1）: 违反「err==nil ⟹
// user 非 nil」契约的 stub——复现审计方复审探针形态，断言 adminUser 契约
// 归一后消费点不崩（哨兵错误落地）。
type contractViolatingRepo struct{}

func (r *contractViolatingRepo) GetByUsername(_ context.Context, _ string) (*model.User, error) {
	return nil, nil // 契约违约：err==nil 且 user==nil
}
func (r *contractViolatingRepo) GetFirst(_ context.Context) (*model.User, error) {
	return nil, nil
}
func (r *contractViolatingRepo) Create(_ context.Context, _ *model.User) error { return nil }
func (r *contractViolatingRepo) Update(_ context.Context, _ *model.User) error { return nil }
func (r *contractViolatingRepo) UpdatePassword(_ context.Context, _ uint, _ string) error {
	return nil
}

// 契约违约锚 N：违约 repo（nil,nil）下 6 消费点不 panic、错误落地。
// 原形态（归一前）：Login 在 admin.Username 解引用 panic·四写在
// user.PasswordHash/user.ID panic·GetUserInfo 把 (nil,nil) 透传 handler。
func Test26_AnchorN_NilContractRepoNoPanic(t *testing.T) {
	mgr, err := NewAuthManager(&contractViolatingRepo{}, zap.NewNop())
	if err != nil {
		t.Fatalf("NewAuthManager: %v", err)
	}
	ctx := context.Background()

	if _, err := mgr.GetUserInfo(ctx); err == nil {
		t.Error("契约违约 repo 下 GetUserInfo 应返回哨兵错误而非 (nil,nil)")
	}
	if _, err := mgr.Login(ctx, "admin", "whatever", "127.0.0.1"); err == nil {
		t.Error("契约违约 repo 下 Login 应返回错误（不 panic）")
	}
	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"VerifyPassword", func() error { return mgr.VerifyPassword(ctx, "x") }},
		{"SetPassword", func() error { return mgr.SetPassword(ctx, "ValidP@ss1!") }},
		{"ResetPassword", func() error { return mgr.ResetPassword(ctx, "ValidP@ss1!") }},
		{"UpdateProfile", func() error { return mgr.UpdateProfile(ctx, "x") }},
	} {
		if err := tc.fn(); err == nil {
			t.Errorf("契约违约 repo 下 %s 应返回错误（不 panic）", tc.name)
		}
	}
}
