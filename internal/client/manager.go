package client

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/client/qbittorrent"
	"github.com/ranfish/pt-forward/internal/client/transmission"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// reconnectProbeTimeout §59.784 刀1: 失联重连探测超时。qB 恢复期（IO
// 压力释放中）响应可达 10-30s——10s 探测永不命中〔242 实证 19h 不自愈
// 机理：5min/轮 × 每轮 login 10s 超时 × 恢复窗口慢响应〕。30s 容忍
// 恢复期慢响应；探测频率低（client_ping 5min/轮）不构成负担。
const reconnectProbeTimeout = 30 * time.Second

type Manager struct {
	db      *gorm.DB
	logger  *zap.Logger
	mu      sync.RWMutex
	clients map[uint]model.DownloaderClient // §59.251: 键=恒定 DB ID（名字仅显示）
}

func NewManager(db *gorm.DB, logger *zap.Logger) *Manager {
	return &Manager{
		db:      db,
		logger:  logger,
		clients: make(map[uint]model.DownloaderClient),
	}
}

func (m *Manager) LoadClients(ctx context.Context) error {
	var configs []model.ClientConfig
	if err := m.db.WithContext(ctx).
		Where("enabled = ?", true).
		Find(&configs).Error; err != nil {
		return clientError(ErrClientConfigParse, "load client configs", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	activeIDs := make(map[uint]bool)
	for _, cfg := range configs {
		activeIDs[cfg.ID] = true

		paths := m.loadPaths(cfg.ID)
		client, err := m.createClient(&cfg, paths)
		if err != nil {
			m.logger.Warn("failed to create client",
				zap.String("name", cfg.Name),
				zap.String("type", cfg.Type),
				zap.Error(err),
			)
			continue
		}

		connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if connected, err := m.connectClient(connectCtx, client); !connected {
			m.logger.Warn("failed to connect client, skipping",
				zap.String("name", cfg.Name),
				zap.Error(err),
			)
			cancel()
			delete(m.clients, cfg.ID)
			continue
		}
		cancel()

		// §50.8（审计 31 刀1）：覆盖前 Close 旧实例——仍在配置中的同名同 ID
		// 重连覆盖路径（与 ReloadClient 覆盖前 Close 同构·connect 成功之后防
		// 新连接失败误关旧实例造成服务中断窗口）。
		if old, ok := m.clients[cfg.ID]; ok {
			old.Close()
		}
		m.clients[cfg.ID] = client
		m.logger.Info("client connected", zap.String("name", cfg.Name), zap.String("type", cfg.Type))
	}

	for id := range m.clients {
		if !activeIDs[id] {
			if old, ok := m.clients[id]; ok {
				old.Close()
			}
			delete(m.clients, id)
		}
	}

	return nil
}

// Get §59.251: 按恒定 DB ID 获取（名字键废弃）
// §59.784 刀4: 错误三分离——禁用（enabled=false·配置事实）/ 失联
// （enabled∧池空·异常态·熔断自愈链工作）/ 不存在（uid 无行·数据问题）。
// 消费方按错误语义分流：禁用/不存在=跳过；失联=跳过+不烧 retry 额度。
func (m *Manager) Get(clientUID uint) (model.DownloaderClient, error) {
	m.mu.RLock()
	c, ok := m.clients[clientUID]
	m.mu.RUnlock()
	if ok {
		return c, nil
	}
	// 三分离归因：查 enabled 与存在性
	var cfg model.ClientConfig
	err := m.db.Where("id = ?", clientUID).First(&cfg).Error
	switch {
	case err != nil:
		return nil, clientError(ErrClientNotFound, fmt.Sprintf("下载器 %d 不存在（数据问题——请检查引用）", clientUID), nil)
	case !cfg.Enabled:
		return nil, clientError(ErrClientDisabled, fmt.Sprintf("下载器 %s[%d] 已禁用", cfg.Name, clientUID), nil)
	default:
		return nil, clientError(ErrClientUnreachable, fmt.Sprintf("下载器 %s[%d] 失联（熔断/自愈链工作中——恢复后自动续跑）", cfg.Name, clientUID), nil)
	}
}

func (m *Manager) IsConnected(id uint) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.clients[id]
	return ok
}

func (m *Manager) ListClients() []uint {
	m.mu.RLock()
	defer m.mu.RUnlock()

	ids := make([]uint, 0, len(m.clients))
	for id := range m.clients {
		ids = append(ids, id)
	}
	return ids
}

func (m *Manager) GetByDBID(ctx context.Context, id uint) (model.DownloaderClient, *model.ClientConfig, error) {
	var cfg model.ClientConfig
	if err := m.db.WithContext(ctx).
		Where("id = ? AND enabled = ?", id, true).
		First(&cfg).Error; err != nil {
		return nil, nil, clientError(ErrClientConnection, "client config not found", err)
	}

	client, err := m.Get(cfg.ID)
	if err != nil {
		return nil, &cfg, err
	}
	return client, &cfg, nil
}

func (m *Manager) Reload(ctx context.Context) error {
	return m.LoadClients(ctx)
}

// ReloadClient 重连单个客户端（编辑下载器时用，避免全量 Reload 阻塞其他客户端）
func (m *Manager) ReloadClient(ctx context.Context, id uint) error {
	var cfg model.ClientConfig
	if err := m.db.WithContext(ctx).Where("id = ? AND enabled = ?", id, true).First(&cfg).Error; err != nil {
		// 客户端被禁用或删除 → 从池中移除
		m.mu.Lock()
		if old, ok := m.clients[id]; ok {
			old.Close()
			delete(m.clients, id)
		}
		m.mu.Unlock()
		return nil
	}

	paths := m.loadPaths(cfg.ID)
	client, err := m.createClient(&cfg, paths)
	if err != nil {
		m.logger.Warn("reloadClient: failed to create client", zap.Uint("id", id), zap.String("name", cfg.Name), zap.Error(err))
		return err
	}

	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if connected, err := m.connectClient(connectCtx, client); !connected {
		m.logger.Warn("reloadClient: connect failed", zap.Uint("id", id), zap.String("name", cfg.Name), zap.Error(err))
		return err
	}

	m.mu.Lock()
	if old, ok := m.clients[id]; ok {
		old.Close()
	}
	m.clients[id] = client
	m.mu.Unlock()

	m.logger.Info("client reloaded", zap.Uint("id", id), zap.String("name", cfg.Name), zap.String("type", cfg.Type))
	return nil
}

func (m *Manager) ConnectedCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.clients)
}

type connecter interface {
	Connect(ctx context.Context) error
}

func (m *Manager) connectClient(ctx context.Context, client model.DownloaderClient) (bool, error) {
	if c, ok := client.(connecter); ok {
		if err := c.Connect(ctx); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (m *Manager) createClient(cfg *model.ClientConfig, paths []model.SharedPathMapping) (model.DownloaderClient, error) {
	switch cfg.Type {
	case "qbittorrent":
		return qbittorrent.NewQBClient(cfg, paths, m.logger)
	case "transmission":
		return transmission.NewTRClient(cfg, paths, m.logger)
	default:
		return nil, clientError(ErrClientConfigParse, fmt.Sprintf("unsupported client type: %s", cfg.Type), nil)
	}
}

func (m *Manager) loadPaths(clientID uint) []model.SharedPathMapping {
	var mappings []model.ClientPathMapping
	if err := m.db.Where("source_client_id = ?", clientID).Find(&mappings).Error; err != nil {
		m.logger.Warn("failed to load path mappings", zap.Uint("clientID", clientID), zap.Error(err))
		return nil
	}

	result := make([]model.SharedPathMapping, 0, len(mappings))
	for _, mp := range mappings {
		result = append(result, model.SharedPathMapping{
			SourcePath: mp.SourcePath,
			ReseedPath: mp.ReseedPath,
		})
	}
	return result
}

type ipBannedChecker interface {
	IsIPBanned() bool
}

func (m *Manager) HealthCheck(ctx context.Context) {
	var configs []model.ClientConfig
	if err := m.db.WithContext(ctx).Where("enabled = ?", true).Find(&configs).Error; err != nil {
		m.logger.Error("health check: failed to load configs", zap.Error(err))
		return
	}

	activeIDs := make(map[uint]bool, len(configs))

	for i := range configs {
		if ctx.Err() != nil {
			return
		}
		cfg := &configs[i]
		activeIDs[cfg.ID] = true

		m.mu.RLock()
		existing, isConnected := m.clients[cfg.ID]
		m.mu.RUnlock()

		if isConnected {
			m.healthCheckConnected(ctx, cfg.ID, existing)
		} else {
			m.tryReconnect(ctx, cfg)
		}
	}

	m.mu.Lock()
	for id := range m.clients {
		if !activeIDs[id] {
			delete(m.clients, id)
			m.logger.Info("client removed (disabled or deleted)", zap.Uint("id", id))
		}
	}
	m.mu.Unlock()
}

func (m *Manager) healthCheckConnected(ctx context.Context, id uint, c model.DownloaderClient) {
	if checker, ok := c.(ipBannedChecker); ok && checker.IsIPBanned() {
		m.logger.Warn("client IP banned, attempting reconnect", zap.Uint("client_uid", id))
		if connector, ok := c.(connecter); ok {
			connectCtx, cancel := context.WithTimeout(ctx, reconnectProbeTimeout)
			if err := connector.Connect(connectCtx); err != nil {
				m.logger.Warn("client reconnect failed, IP still banned",
					zap.Uint("client_uid", id), zap.Error(err))
				cancel()
				return
			}
			m.logger.Info("client reconnect succeeded after IP ban", zap.Uint("client_uid", id))
			cancel()
		}
		return
	}

	if _, err := c.GetMainData(ctx); err != nil {
		m.logger.Warn("client ping failed, attempting reconnect",
			zap.Uint("client_uid", id), zap.Error(err))
		if connector, ok := c.(connecter); ok {
			connectCtx, cancel := context.WithTimeout(ctx, reconnectProbeTimeout)
			if err := connector.Connect(connectCtx); err != nil {
				m.logger.Warn("client reconnect failed, removing from pool",
					zap.Uint("client_uid", id), zap.Error(err))
				m.mu.Lock()
				delete(m.clients, id)
				m.mu.Unlock()
			} else {
				m.logger.Info("client reconnected successfully", zap.Uint("client_uid", id))
			}
			cancel()
		}
	}
}

func (m *Manager) tryReconnect(ctx context.Context, cfg *model.ClientConfig) {
	paths := m.loadPaths(cfg.ID)
	client, err := m.createClient(cfg, paths)
	if err != nil {
		m.logger.Warn("health check: failed to create client",
			zap.String("name", cfg.Name), zap.Error(err))
		return
	}

	connectCtx, cancel := context.WithTimeout(ctx, reconnectProbeTimeout)
	if connected, err := m.connectClient(connectCtx, client); !connected {
		m.logger.Warn("health check: client still unreachable",
			zap.String("name", cfg.Name), zap.Error(err))
		cancel()
		return
	}
	cancel()

	m.mu.Lock()
	m.clients[cfg.ID] = client
	m.mu.Unlock()

	m.logger.Info("client connected (recovered by health check)",
		zap.String("name", cfg.Name), zap.String("type", cfg.Type))
}

func (m *Manager) GetTorrentInfo(ctx context.Context, clientID uint, infoHash string) (*model.TorrentInfo, error) {
	dl, _, err := m.GetByDBID(ctx, clientID)
	if err != nil {
		return nil, err
	}
	return dl.GetTorrentByHash(ctx, infoHash)
}

// Pool §59.651 刀A: 测试成功后入池（幂等覆盖——同 ID 旧实例 Close 后
// 替换）。语义：测试=诊断+激活——「测过即用」符合直觉（242 案：
// 测试成功页面恒断开的孤岛打通）。调用方守门：仅 enabled=true 的
// 下载器可入池（§59.649 V-1 禁用语义镜像——禁用下载器测试成功
// 不入池·池消费者不会取到禁用实例）。
func (m *Manager) Pool(client model.DownloaderClient) {
	if client == nil {
		return
	}
	m.mu.Lock()
	if old, ok := m.clients[client.GetID()]; ok {
		old.Close()
	}
	m.clients[client.GetID()] = client
	m.mu.Unlock()
	m.logger.Info("client pooled after test", zap.Uint("id", client.GetID()), zap.String("type", fmt.Sprintf("%T", client)))
}

// startSelfHealLoop §59.651 刀B: 池自愈——对 DB enabled=true 且不在
// 池的下载器周期补池（30s 间隔·单轮串行·10s 连接窗——轻探测不抢
// CPU）。任何原因的掉池（reload 超时/连接闪断后的残余状态）在下轮
// 自愈补入。挂 Manager 构造后的 Start（ctx 停机联动）。
func (m *Manager) startSelfHealLoop(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.selfHealOnce(ctx)
			}
		}
	}()
}

// selfHealOnce §59.651 刀B: 单轮自愈（幂等——已在池跳过·建连失败
// 下轮再试·单轮串行防 CPU 峰）。
func (m *Manager) selfHealOnce(ctx context.Context) {
	var cfgs []model.ClientConfig
	if err := m.db.WithContext(ctx).Where("enabled = ?", true).Find(&cfgs).Error; err != nil {
		return
	}
	for _, cfg := range cfgs {
		m.mu.RLock()
		_, inPool := m.clients[cfg.ID]
		m.mu.RUnlock()
		if inPool {
			continue // 幂等——已在池
		}
		paths := m.loadPaths(cfg.ID)
		client, err := m.createClient(&cfg, paths)
		if err != nil {
			continue
		}
		connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		connected, _ := m.connectClient(connectCtx, client)
		cancel()
		if !connected {
			if client != nil {
				client.Close()
			}
			continue // 下轮再试
		}
		m.mu.Lock()
		if old, ok := m.clients[cfg.ID]; ok {
			old.Close() // 双轮竞态防御（test Pool 与自愈同窗）
		}
		m.clients[cfg.ID] = client
		m.mu.Unlock()
		m.logger.Info("client self-healed into pool", zap.Uint("id", cfg.ID), zap.String("name", cfg.Name))
	}
}

// StartSelfHeal §59.651 刀B: 启动池自愈 loop（main 构造后挂·ctx 停机联动）。
func (m *Manager) StartSelfHeal(ctx context.Context) {
	m.startSelfHealLoop(ctx)
}
