package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
)

const (
	accessTokenDuration  = 30 * time.Minute
	refreshTokenDuration = 7 * 24 * time.Hour
	maxRefreshTokens     = 10
	bcryptCost           = 12
	randomPasswordChars  = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!@#$%^&*"
)

type ctxKey string

const CtxKeyUserID ctxKey = "user_id"

type AccessTokenClaims struct {
	Sub  string `json:"sub"`
	Type string `json:"type"`
	Iat  int64  `json:"iat"`
	Exp  int64  `json:"exp"`
	Jti  string `json:"jti"`
}

func (c AccessTokenClaims) MapClaims() jwt.MapClaims {
	return jwt.MapClaims{
		"sub":  c.Sub,
		"type": c.Type,
		"iat":  c.Iat,
		"exp":  c.Exp,
		"jti":  c.Jti,
	}
}

type TokenPair struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    int    `json:"expiresIn"`
}

type loginAttempt struct {
	count       int
	lockedUntil time.Time
}

type loginLimiter struct {
	enabled    bool
	maxRetries int
	lockoutMin int
	attempts   map[string]*loginAttempt
	mu         sync.RWMutex
	stopCh     chan struct{}
}

func (l *loginLimiter) CheckLocked(ip string) error {
	if !l.enabled {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	a, ok := l.attempts[ip]
	if !ok {
		return nil
	}
	if a.count >= l.maxRetries && time.Now().Before(a.lockedUntil) {
		return authError(ErrAuthLogin, fmt.Sprintf("登录已锁定，请 %s 后重试", time.Until(a.lockedUntil).Round(time.Minute)), nil)
	}
	return nil
}

func (l *loginLimiter) RecordFailure(ip string) {
	if !l.enabled {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.attempts[ip]
	if a == nil {
		a = &loginAttempt{}
		l.attempts[ip] = a
	}
	if a.count >= l.maxRetries && time.Now().After(a.lockedUntil) {
		a.count = 0
	}
	a.count++
	if a.count >= l.maxRetries {
		a.lockedUntil = time.Now().Add(time.Duration(l.lockoutMin) * time.Minute)
	}
}

func (l *loginLimiter) RecordSuccess(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}

func (l *loginLimiter) cleanupLoop() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-l.stopCh:
			return
		case <-ticker.C:
			l.mu.Lock()
			now := time.Now()
			for ip, a := range l.attempts {
				if a.count < l.maxRetries || now.After(a.lockedUntil) {
					delete(l.attempts, ip)
				}
			}
			l.mu.Unlock()
		}
	}
}

func (l *loginLimiter) stop() {
	select {
	case <-l.stopCh:
	default:
		close(l.stopCh)
	}
}

type AuthManager struct {
	signingKey    []byte
	refreshTokens map[string]time.Time
	loginLimiter  *loginLimiter
	repo          model.AuthRepository
	settingRepo   SettingStore
	logger        *zap.Logger
	mu            sync.RWMutex
	// §59.610 刀1（审计 26）: 可重试初始化门闩——替代原 setupOnce（sync.Once
	// 失败也消耗·首次校验失败后同进程永久卡死）。setupDone 仅在 SetupAdmin
	// 成功建号后置位；校验/hash/DB 失败均不消耗，同进程可再次提交。
	setupMu        sync.Mutex
	setupDone      bool
	setupAdminName string

	persistCh chan struct{}
	persistWg sync.WaitGroup
	stopOnce  sync.Once
	stopCh    chan struct{}

	// opsToken §59.542 追记八: 运维 API token（PTF_OPS_TOKEN 环境变量）——
	// 与登录密码彻底分离的认证通道。历史教训：Agent 调 API 复用 admin 密码
	// → Agent reset 与用户改密互相覆盖（243 案·双方密码轮番作废）。ops token
	// 不经过 DB 哈希·不受密码变更影响·吊销=改环境变量重启。原子读写（启动
	// 设置一次后只读·测试中可能重复设置）。
	opsToken atomic.Value // string
}

// SetOpsToken 设置运维 token（空=禁用）。main 启动时从 PTF_OPS_TOKEN 读入。
func (m *AuthManager) SetOpsToken(token string) {
	m.opsToken.Store(token)
}

// MatchOpsToken 恒定时间比对（防时序侧信道）。未配置或空 token 恒 false。
func (m *AuthManager) MatchOpsToken(token string) bool {
	ot, _ := m.opsToken.Load().(string)
	if ot == "" || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(ot), []byte(token)) == 1
}

type SettingStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

func NewAuthManager(repo model.AuthRepository, logger *zap.Logger) (*AuthManager, error) {
	return NewAuthManagerWithSettings(repo, nil, logger)
}

func NewAuthManagerWithSettings(repo model.AuthRepository, settingRepo SettingStore, logger *zap.Logger) (*AuthManager, error) {
	var key []byte

	if settingRepo != nil {
		ctx := context.Background()
		stored, err := settingRepo.Get(ctx, "jwt_signing_key")
		if err == nil && stored != "" {
			decoded, decErr := base64.StdEncoding.DecodeString(stored)
			if decErr == nil && len(decoded) == 32 {
				key = decoded
				logger.Info("JWT signing key loaded from persistent storage")
			}
		}
	}

	if key == nil {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, authError(ErrAuthJWT, "JWT signing key generation failed", err)
		}
		if settingRepo != nil {
			ctx := context.Background()
			encoded := base64.StdEncoding.EncodeToString(key)
			if err := settingRepo.Set(ctx, "jwt_signing_key", encoded); err != nil {
				logger.Warn("failed to persist JWT signing key", zap.Error(err))
			}
		}
	}

	mgr := &AuthManager{
		signingKey:    key,
		refreshTokens: make(map[string]time.Time),
		loginLimiter: &loginLimiter{
			enabled:    true,
			maxRetries: 5,
			lockoutMin: 5,
			attempts:   make(map[string]*loginAttempt),
			stopCh:     make(chan struct{}),
		},
		repo:        repo,
		settingRepo: settingRepo,
		logger:      logger,
		persistCh:   make(chan struct{}, 1),
		stopCh:      make(chan struct{}),
	}

	go mgr.loginLimiter.cleanupLoop()
	// 18 刀2（v0.0.1671）: V-02 根修——原零 Add（persistWg 仅声明
	// :152+Wait :260·计数恒 0）→Stop() 空等立即返回·最后一批
	// refresh token 落库脱离停机生命周期（main.go:228/:844 的
	// Stop 语义承诺失效）。配对补全：Add 在 go 前·Done 在 loop 入口。
	mgr.persistWg.Add(1)
	go mgr.persistLoop()

	if settingRepo != nil {
		mgr.loadRefreshTokens(context.Background())
	}

	return mgr, nil
}

func (m *AuthManager) ConfigureLoginLockout(enabled bool, maxRetries, lockoutMin int) {
	m.loginLimiter.mu.Lock()
	m.loginLimiter.enabled = enabled
	if maxRetries > 0 {
		m.loginLimiter.maxRetries = maxRetries
	}
	if lockoutMin > 0 {
		m.loginLimiter.lockoutMin = lockoutMin
	}
	m.loginLimiter.mu.Unlock()
}

func (m *AuthManager) Stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
	m.loginLimiter.stop()
	m.persistWg.Wait()
}

func (m *AuthManager) persistLoop() {
	// 18 刀2（v0.0.1671）: 与构造期 Add(1) 配对——Stop() 的 Wait()
	// 从空等变真等待（最后一次 persistRefreshTokens 落库完成后
	// Stop 才返回·停机不变量成立）。
	defer m.persistWg.Done()
	for {
		select {
		case <-m.stopCh:
			m.persistRefreshTokens()
			return
		case <-m.persistCh:
			select {
			case <-m.stopCh:
				m.persistRefreshTokens()
				return
			case <-time.After(500 * time.Millisecond):
			}
			m.persistRefreshTokens()
		}
	}
}

func (m *AuthManager) triggerPersist() {
	select {
	case m.persistCh <- struct{}{}:
	default:
	}
}

func (m *AuthManager) loadRefreshTokens(ctx context.Context) {
	if m.settingRepo == nil {
		return
	}
	stored, err := m.settingRepo.Get(ctx, "refresh_tokens")
	if err != nil || stored == "" {
		return
	}
	var tokens map[string]int64
	if err := json.Unmarshal([]byte(stored), &tokens); err != nil {
		return
	}
	now := time.Now()
	for jti, expUnix := range tokens {
		exp := time.Unix(expUnix, 0)
		if exp.After(now) {
			m.refreshTokens[jti] = exp
		}
	}
	m.logger.Info("refresh tokens loaded from persistent storage", zap.Int("count", len(m.refreshTokens)))
}

func (m *AuthManager) persistRefreshTokens() {
	if m.settingRepo == nil {
		return
	}
	m.mu.RLock()
	tokens := make(map[string]int64, len(m.refreshTokens))
	for jti, exp := range m.refreshTokens {
		tokens[jti] = exp.Unix()
	}
	m.mu.RUnlock()

	data, err := json.Marshal(tokens)
	if err != nil {
		m.logger.Warn("failed to marshal refresh tokens", zap.Error(err))
		return
	}
	ctx := context.Background()
	if err := m.settingRepo.Set(ctx, "refresh_tokens", string(data)); err != nil {
		m.logger.Warn("failed to persist refresh tokens", zap.Error(err))
	}
}

// jwtSubAdmin §59.610（审计 26）: JWT sub 契约层固定标识。原 9 处散落
// "admin" 字面量经 adminUser 单一权威消除后，唯此契约层保留为命名常量
// （审计 26 §5 明示 JWT sub 契约变更不列必选项；校验链不依赖 sub 值——
// ValidateAccessToken 仅解析不比对）。
const jwtSubAdmin = "admin"

// errNoAdminUser §59.610 追记（复审观察项1）: repo 契约防御哨兵。
// AuthRepository 契约为「err==nil ⟹ user 非 nil」；违约（返回 nil,nil）时
// adminUser 按未找到归一——生产 gorm 不触发（GetByUsername/GetFirst 均
// return &user），防御 stub/未来实现破坏契约时 6 消费点不崩（审计 26
// 复审口径明文「repo 返回 nil user 时 helper 不崩」·违约 stub 实证原形态
// 5 消费点 panic——整改前 GetByUsername(ctx,"admin") 同构直接解引用）。
var errNoAdminUser = errors.New("auth: admin user not found")

// adminUser 用户名单一权威（§59.610 刀1）: 取管理员用户。
// 优先用 SetupAdmin 成功置位的进程内用户名缓存；缓存缺失/失效（重启、
// 用户被外部删除）时回退 DB 首个用户（GetFirst——重启后以 DB 为权威，
// 不把既有安装回归成未初始化）。返回错误形态与原 GetByUsername 一致
// （未初始化=record not found）；违约 repo 归一为 errNoAdminUser。
func (m *AuthManager) adminUser(ctx context.Context) (*model.User, error) {
	m.setupMu.Lock()
	name := m.setupAdminName
	m.setupMu.Unlock()
	if name != "" {
		if user, err := m.repo.GetByUsername(ctx, name); err == nil && user != nil {
			return user, nil
		}
		// 进程内缓存缺失/失效（或 repo 契约违约）→ 落回 DB 权威
	}
	user, err := m.repo.GetFirst(ctx)
	if err != nil {
		return nil, err
	}
	if user == nil {
		// §59.610 追记: 契约防御——repo 违约（nil,nil）按未找到归一
		return nil, errNoAdminUser
	}
	return user, nil
}

func (m *AuthManager) Login(ctx context.Context, username, password, clientIP string) (*TokenPair, error) {
	if err := m.loginLimiter.CheckLocked(clientIP); err != nil {
		m.logger.Warn("login locked",
			zap.String("ip", clientIP),
		)
		return nil, &model.AppError{Code: 42901, Message: err.Error()}
	}

	// §59.610 刀1: 用户名门经 adminUser 单一权威（原硬编码 "admin"——
	// 非 admin 用户名经 setup 建成后被此门整体拒绝·40100 永不可登录）
	admin, err := m.adminUser(ctx)
	if err != nil || username != admin.Username {
		_ = bcrypt.CompareHashAndPassword([]byte("$2a$12$dummyhashfortimingpadding000000000000000000000000000000000"), []byte(password))
		m.loginLimiter.RecordFailure(clientIP)
		return nil, &model.AppError{Code: 40100, Message: "用户名或密码错误"}
	}

	if err := bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(password)); err != nil {
		m.loginLimiter.RecordFailure(clientIP)
		m.logger.Warn("login failed: wrong password", zap.String("ip", clientIP))
		return nil, &model.AppError{Code: 40100, Message: "用户名或密码错误"}
	}

	m.loginLimiter.RecordSuccess(clientIP)

	pair, err := m.IssueTokenPair()
	if err != nil {
		return nil, err
	}

	m.logger.Info("login success", zap.String("ip", clientIP))
	return pair, nil
}

func (m *AuthManager) IssueTokenPair() (*TokenPair, error) {
	now := time.Now()
	accessJTI := uuid.New().String()
	refreshJTI := uuid.New().String()

	accessClaims := AccessTokenClaims{
		Sub:  jwtSubAdmin,
		Type: "access",
		Iat:  now.Unix(),
		Exp:  now.Add(accessTokenDuration).Unix(),
		Jti:  accessJTI,
	}
	accessToken, err := m.signToken(accessClaims.MapClaims())
	if err != nil {
		return nil, authError(ErrAuthJWT, "sign access token", err)
	}

	refreshClaims := jwt.MapClaims{
		"sub":  jwtSubAdmin,
		"type": "refresh",
		"iat":  now.Unix(),
		"exp":  now.Add(refreshTokenDuration).Unix(),
		"jti":  refreshJTI,
	}
	refreshToken, err := m.signToken(refreshClaims)
	if err != nil {
		return nil, authError(ErrAuthJWT, "sign refresh token", err)
	}

	m.mu.Lock()
	m.refreshTokens[refreshJTI] = now.Add(refreshTokenDuration)
	m.evictOldestIfNeeded()
	m.mu.Unlock()

	m.triggerPersist()

	return &TokenPair{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    int(accessTokenDuration.Seconds()),
	}, nil
}

func (m *AuthManager) RefreshTokens(oldRefreshToken string) (*TokenPair, error) {
	claims, err := m.parseToken(oldRefreshToken)
	if err != nil {
		return nil, &model.AppError{Code: 40101, Message: "Refresh Token 无效或已过期"}
	}

	tokenType, _ := claims["type"].(string)
	if tokenType != "refresh" {
		return nil, &model.AppError{Code: 40101, Message: "Refresh Token 无效或已过期"}
	}

	jti, _ := claims["jti"].(string)

	m.mu.Lock()
	if _, exists := m.refreshTokens[jti]; !exists {
		m.mu.Unlock()
		return nil, &model.AppError{Code: 40101, Message: "Refresh Token 已被吊销"}
	}
	delete(m.refreshTokens, jti)
	m.mu.Unlock()

	m.triggerPersist()

	pair, err := m.IssueTokenPair()
	if err != nil {
		return nil, err
	}
	return pair, nil
}

func (m *AuthManager) ValidateAccessToken(tokenStr string) (*AccessTokenClaims, error) {
	claims, err := m.parseToken(tokenStr)
	if err != nil {
		return nil, &model.AppError{Code: 40101, Message: "Token 无效或已过期"}
	}

	tokenType, _ := claims["type"].(string)
	if tokenType != "access" {
		return nil, &model.AppError{Code: 40101, Message: "Token 无效或已过期"}
	}

	sub, _ := claims["sub"].(string)
	iat, _ := claims["iat"].(float64)
	exp, _ := claims["exp"].(float64)
	jti, _ := claims["jti"].(string)

	return &AccessTokenClaims{
		Sub:  sub,
		Type: tokenType,
		Iat:  int64(iat),
		Exp:  int64(exp),
		Jti:  jti,
	}, nil
}

func (m *AuthManager) VerifyPassword(ctx context.Context, password string) error {
	// §59.610 刀1: 用户名单一权威（原硬编码 "admin"）
	user, err := m.adminUser(ctx)
	if err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return &model.AppError{Code: 40102, Message: "旧密码错误"}
	}
	return nil
}

func (m *AuthManager) SetPassword(ctx context.Context, password string) error {
	if err := ValidatePasswordStrength(password); err != nil {
		return &model.AppError{Code: 40001, Message: err.Error()}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return authError(ErrAuthPassword, "bcrypt hash", err)
	}
	// §59.610 刀1: 用户名单一权威（原硬编码 "admin"）
	user, err := m.adminUser(ctx)
	if err != nil {
		return err
	}
	return m.repo.UpdatePassword(ctx, user.ID, string(hash))
}

// RotateSigningKey §59.645 V-1: 轮换 JWT signing key（换锁）——旧
// access+refresh token 全部立即失效（签名校验天然拒绝——比
// RevokeAllRefreshTokens 更彻底：连 settings.refresh_tokens 持久化
// 记录对应的旧 JWT 一并作废）。单管理员模型「改密=全世界重新登录」
// 语义；ops token 独立通道（PTF_OPS_TOKEN 恒定比较）不受影响——运维
// 掉线零风险。
//
// 实施顺序（消除「运行中有效+重启后失效」不一致）：先持久化
// settings.jwt_signing_key 成功、再锁内替换内存 key+清 refreshTokens
// ——持久化失败 return err（内存不动·零影响）。锁内不调
// RevokeAllRefreshTokens（重入死锁）——map 清理内联·persist 锁外触发。
func (m *AuthManager) RotateSigningKey(ctx context.Context) error {
	if m.settingRepo == nil {
		return authError(ErrAuthJWT, "rotate signing key: no setting store", nil)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return authError(ErrAuthJWT, "rotate signing key: generation failed", err)
	}
	encoded := base64.StdEncoding.EncodeToString(key)
	if err := m.settingRepo.Set(ctx, "jwt_signing_key", encoded); err != nil {
		return authError(ErrAuthJWT, "rotate signing key: persist failed", err)
	}
	m.mu.Lock()
	m.signingKey = key
	m.refreshTokens = make(map[string]time.Time)
	m.mu.Unlock()
	m.triggerPersist()
	if m.logger != nil {
		m.logger.Info("JWT signing key rotated (all tokens invalidated)")
	}
	return nil
}

func (m *AuthManager) RevokeAllRefreshTokens() {
	m.mu.Lock()
	m.refreshTokens = make(map[string]time.Time)
	m.mu.Unlock()

	m.triggerPersist()
}

// IsInitialized 报告是否已有管理员（§59.610 刀1: DB 为权威——存在任一用户
// 即已初始化·单管理员系统首个用户即管理员。原判定绑定字面量 "admin"——
// 非 admin 用户名建成后 status 恒 false 且门闩已消耗无法重建）。
// 注：不走进程内缓存（SetupAdmin 持 setupMu 时调用本方法·避免锁重入）。
func (m *AuthManager) IsInitialized(ctx context.Context) bool {
	_, err := m.repo.GetFirst(ctx)
	return err == nil
}

func (m *AuthManager) ResetPassword(ctx context.Context, password string) error {
	if err := ValidatePasswordStrength(password); err != nil {
		return &model.AppError{Code: 40001, Message: err.Error()}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return authError(ErrAuthPassword, "bcrypt hash", err)
	}
	// §59.610 刀1: 用户名单一权威（原硬编码 "admin"）
	user, err := m.adminUser(ctx)
	if err != nil {
		return err
	}
	return m.repo.UpdatePassword(ctx, user.ID, string(hash))
}

func (m *AuthManager) GetUserInfo(ctx context.Context) (*model.User, error) {
	// §59.610 刀1: 用户名单一权威（原硬编码 "admin"）
	return m.adminUser(ctx)
}

func (m *AuthManager) UpdateProfile(ctx context.Context, displayName string) error {
	// §59.610 刀1: 用户名单一权威（原硬编码 "admin"）
	user, err := m.adminUser(ctx)
	if err != nil {
		return err
	}
	user.DisplayName = displayName
	return m.repo.Update(ctx, user)
}

// SetupAdmin 创建首个管理员（§59.610 刀1 三处同批根修）：
// ①可重试门闩——setupMu 受锁保护·setupDone 仅成功建号后置位（校验/hash/DB
//
//	失败均不消耗·同进程可再次提交——原 sync.Once 失败也消耗·首次失败后
//	同进程再提交假报成功而库空·不重启永久无法初始化）；
//
// ②删闭包外二次复检——原 setupErr==nil && IsInitialized 把首次成功建号
//
//	改报 409「已存在」（前端走 catch 不自动登录·与 D44「创建成功后自动
//	登录」相悖）；
//
// ③前置拒绝走 DB 权威（IsInitialized=GetFirst·重启后仍成立）+ 进程内
//
//	setupDone 快路径。
func (m *AuthManager) SetupAdmin(ctx context.Context, username, password string) error {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()

	if m.setupDone || m.IsInitialized(ctx) {
		return &model.AppError{Code: 40900, Message: "管理员账号已存在"}
	}
	if username == "" || password == "" {
		return &model.AppError{Code: 40001, Message: "用户名和密码不能为空"}
	}
	if err := ValidatePasswordStrength(password); err != nil {
		return &model.AppError{Code: 40001, Message: err.Error()}
	}
	hash, err := HashPassword(password)
	if err != nil {
		return authError(ErrAuthPassword, "hash password", err)
	}
	user := &model.User{
		Username:     username,
		DisplayName:  username,
		PasswordHash: hash,
	}
	if err := m.repo.Create(ctx, user); err != nil {
		return err
	}
	// 仅创建成功后置位（失败路径不消耗门闩）
	m.setupDone = true
	m.setupAdminName = username
	return nil
}

func (m *AuthManager) signToken(claims jwt.MapClaims) (string, error) {
	// §59.645 V-1: RLock 读 key——RotateSigningKey 热轮换的并发安全
	// （原裸读 m.signingKey·切片头多 word 非原子赋值·轮换时竞态；
	//   JWT 签发/校验非热路径·锁成本可忽略）。
	m.mu.RLock()
	key := m.signingKey
	m.mu.RUnlock()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(key)
}

func (m *AuthManager) parseToken(tokenStr string) (jwt.MapClaims, error) {
	m.mu.RLock()
	key := m.signingKey
	m.mu.RUnlock()
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, authError(ErrAuthToken, fmt.Sprintf("unexpected signing method: %v", t.Header["alg"]), nil)
		}
		return key, nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, authError(ErrAuthToken, "invalid token claims", nil)
	}
	return claims, nil
}

func (m *AuthManager) evictOldestIfNeeded() {
	if len(m.refreshTokens) <= maxRefreshTokens {
		return
	}
	var oldestJTI string
	var oldestTime time.Time
	for jti, exp := range m.refreshTokens {
		if oldestJTI == "" || exp.Before(oldestTime) {
			oldestJTI = jti
			oldestTime = exp
		}
	}
	delete(m.refreshTokens, oldestJTI)
}

func ValidatePasswordStrength(password string) error {
	if len(password) < 8 {
		return authError(ErrAuthPassword, "密码长度至少 8 位", nil)
	}
	var hasUpper, hasLower, hasDigit, hasSpecial bool
	for _, c := range password {
		switch {
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= '0' && c <= '9':
			hasDigit = true
		default:
			hasSpecial = true
		}
	}
	if !hasUpper || !hasLower || !hasDigit || !hasSpecial {
		return authError(ErrAuthPassword, "密码必须包含大写字母、小写字母、数字和特殊符号", nil)
	}
	return nil
}

func GenerateRandomPassword(length int) (string, error) {
	charsLen := len(randomPasswordChars)
	b := make([]byte, length)
	for i := range b {
		for {
			var rb [1]byte
			if _, err := rand.Read(rb[:]); err != nil {
				return "", authError(ErrAuthPassword, "random password generation failed", err)
			}
			v := int(rb[0])
			remainder := 256 % charsLen
			if v < (256 - remainder) {
				b[i] = randomPasswordChars[v%charsLen]
				break
			}
		}
	}
	return string(b), nil
}

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return "", authError(ErrAuthPassword, "bcrypt hash", err)
	}
	return string(hash), nil
}
