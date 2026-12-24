package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/blocklist"
	"github.com/ranfish/pt-forward/internal/client/qbittorrent"
	"github.com/ranfish/pt-forward/internal/client/transmission"
	dbimpl "github.com/ranfish/pt-forward/internal/db"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type ClientHandler struct {
	db        *gorm.DB
	logger    *zap.Logger
	clientMgr ClientManager
	// §59.792: TR 黑名单服务（开关变化指令）+ 本地端点地址。
	blocklist        BlocklistPusher
	blocklistBaseURL string
}

type blocklistTRController interface {
	SetBlocklist(ctx context.Context, url string, enabled bool) error
	BlocklistUpdate(ctx context.Context) (int64, error)
}

// blocklistManualService §59.797: 手动更新端点依赖面（*blocklist.Service
// 隐式满足）——测试经小接口 mock 三态，不打真网。
type blocklistManualService interface {
	Fetch(ctx context.Context) (bool, error)
	PushAllWithSummary(ctx context.Context, endpoint string) error
	DownloadURL(ctx context.Context, fallback string) string
}

// HandleBlocklistManualUpdate §59.797 V-2035-01: 手动「立即更新」——
// Fetch + 强制 PushAllWithSummary（不看 changed/pushFailed）。失败
// 502 诚实回传（原 scheduler Trigger 通道手动态 hash 未变不补推）。
func HandleBlocklistManualUpdate(w http.ResponseWriter, r *http.Request, svc blocklistManualService, endpoint string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if svc == nil {
		Error(w, http.StatusServiceUnavailable, 17001, "黑名单模块未启用")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	if _, err := svc.Fetch(ctx); err != nil {
		Error(w, http.StatusBadGateway, 17002, "黑名单拉取失败: "+err.Error())
		return
	}
	if err := svc.PushAllWithSummary(ctx, endpoint); err != nil {
		Error(w, http.StatusBadGateway, 17003, "TR 推送失败: "+err.Error())
		return
	}
	Success(w, map[string]interface{}{"message": "黑名单已拉取并推送"})
}

type ClientManager interface {
	Get(clientUID uint) (model.DownloaderClient, error)
	Reload(ctx context.Context) error
	ReloadClient(ctx context.Context, id uint) error
	ConnectedCount() int
	ListClients() []uint
	IsConnected(id uint) bool
	// Pool §59.651 刀A: 测试成功后入池（HandleTest 消费——Manager 实现）
	Pool(client model.DownloaderClient)
}

func NewClientHandler(db *gorm.DB, logger *zap.Logger, clientMgr ClientManager) *ClientHandler {
	return &ClientHandler{db: db, logger: logger, clientMgr: clientMgr}
}

type createDownloaderRequest struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
	IsLocal  *bool  `json:"isLocal"` // §59.21: 指针类型区分"未传"和"false"
	// §59.508 附: 三字段指针化——零值不可区分类型的无条件覆盖是静默
	// 清空陷阱（65 实测实锤：不带 transferTargetUid 的 PUT 清空转移
	// 目标；Enabled 省略=静默禁用更严重）。nil=不覆盖；显式零值=主动
	// 清空/关闭（前端配合：清空下拉时显式提交 0）。
	TransferTargetUID *uint `json:"transferTargetUid"`
	Enabled           *bool `json:"enabled"`
	IsDefault         *bool `json:"isDefault"`
	// §59.650: qb 跳过校验开关（指针语义——nil=不覆盖·显式 false=关）
	SkipChecking       *bool                `json:"skipChecking,omitempty"`
	TRBlocklistEnabled *bool                `json:"trBlocklistEnabled,omitempty"` // §59.792: TR 屏蔽PCDN（qB 忽略）
	TorrentDir         string               `json:"torrentDir"`
	PathMappings       []pathMappingRequest `json:"pathMappings"`
}

type pathMappingRequest struct {
	SourcePath string `json:"sourcePath"`
	ReseedPath string `json:"reseedPath"`
}

type downloaderResponse struct {
	ID                uint                 `json:"id"`
	Name              string               `json:"name"`
	Type              string               `json:"type"`
	URL               string               `json:"url"`
	Username          string               `json:"username"`
	Role              string               `json:"role"`
	IsLocal           bool                 `json:"isLocal"`
	TransferTargetUID uint                 `json:"transferTargetUid,omitempty"`
	Enabled           bool                 `json:"enabled"`
	IsDefault         bool                 `json:"isDefault"`
	TorrentDir        string               `json:"torrentDir,omitempty"`
	PathMappings      []pathMappingRequest `json:"pathMappings"`
	DownloadSpeed     int64                `json:"downloadSpeed"`
	UploadSpeed       int64                `json:"uploadSpeed"`
	FreeSpace         int64                `json:"freeSpace"`
	TotalDiskSpace    int64                `json:"totalDiskSpace"`
	Connected         bool                 `json:"connected"`
	// Unreachable §59.784 刀3: 失联态〔enabled∧!connected〕——区别于
	// 禁用〔enabled=false〕。前端展示「失联」tag；熔断/自愈链工作。
	Unreachable        bool `json:"unreachable"`
	SkipChecking       bool `json:"skipChecking"`       // §59.650: qb 跳过校验开关（tr 忽略）
	TRBlocklistEnabled bool `json:"trBlocklistEnabled"` // §59.792: TR 屏蔽PCDN（qB 忽略）
	// RuntimeSynced §59.649 V-2: reload 失败信号（nil=reload 成功或无
	// manager〔省略形态〕·false=DB 已变更而运行态未同步——调用方可观测）
	RuntimeSynced *bool     `json:"runtimeSynced,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func (h *ClientHandler) toResponse(c *model.ClientConfig, mappings []model.ClientPathMapping) downloaderResponse {
	resp := downloaderResponse{
		ID:                 c.ID,
		Name:               c.Name,
		Type:               c.Type,
		URL:                c.URL,
		Username:           c.Username,
		Role:               c.Role,
		IsLocal:            c.IsLocal,
		SkipChecking:       c.SkipChecking,       // §59.650
		TRBlocklistEnabled: c.TRBlocklistEnabled, // §59.792
		TransferTargetUID:  c.TransferTargetUID,
		Enabled:            c.Enabled,
		IsDefault:          c.IsDefault,
		CreatedAt:          c.CreatedAt,
		UpdatedAt:          c.UpdatedAt,
	}
	if c.Config != "" {
		var cfg struct {
			TorrentDir string `json:"torrent_dir"`
		}
		if json.Unmarshal([]byte(c.Config), &cfg) == nil {
			resp.TorrentDir = cfg.TorrentDir
		}
	}
	for _, m := range mappings {
		resp.PathMappings = append(resp.PathMappings, pathMappingRequest{
			SourcePath: m.SourcePath,
			ReseedPath: m.ReseedPath,
		})
	}
	if resp.PathMappings == nil {
		resp.PathMappings = []pathMappingRequest{}
	}
	return resp
}

func (h *ClientHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	page, size := parsePagination(r)
	light := parseBoolQuery(r, "light", false) // §59.559 PR-D
	roleFilter := r.URL.Query().Get("role")

	query := h.db.WithContext(r.Context()).Model(&model.ClientConfig{})
	if roleFilter != "" {
		query = query.Where("role = ?", roleFilter)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		h.logger.Warn("query failed", zap.Error(err))
	}

	var clients []model.ClientConfig
	query.Offset(offset(page, size)).Limit(size).Find(&clients)

	items := make([]downloaderResponse, 0, len(clients))
	for i := range clients {
		var mappings []model.ClientPathMapping
		if err := h.db.WithContext(r.Context()).Where("source_client_id = ? OR reseed_client_id = ?", clients[i].ID, clients[i].ID).Find(&mappings).Error; err != nil {
			h.logger.Error("query path mappings failed", zap.Uint("clientID", clients[i].ID), zap.Error(err))
			continue
		}
		resp := h.toResponse(&clients[i], mappings)
		items = append(items, resp)
	}

	if !light {
		var wg sync.WaitGroup
		for i := range items {
			if !clients[i].Enabled || h.clientMgr == nil {
				continue
			}
			items[i].Connected = h.clientMgr.IsConnected(clients[i].ID)
			items[i].Unreachable = !items[i].Connected
			if !items[i].Connected {
				continue
			}
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				cid := clients[idx].ID
				dlClient, err := h.clientMgr.Get(cid)
				if err != nil {
					return
				}
				// §59.568 刀1: 本地任务类：client 连接测试 5s——RPC 探活·失败=测试结果非致命
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				md, mdErr := dlClient.GetMainData(ctx)
				if mdErr != nil || md == nil {
					return
				}
				items[idx].DownloadSpeed = md.ServerState.DownloadSpeed
				items[idx].UploadSpeed = md.ServerState.UploadSpeed
				items[idx].FreeSpace = md.FreeSpace
				items[idx].TotalDiskSpace = md.TotalDiskSpace
			}(i)
		}
		wg.Wait()
	} else {
		for i := range items {
			if clients[i].Enabled && h.clientMgr != nil {
				items[i].Connected = h.clientMgr.IsConnected(clients[i].ID)
				items[i].Unreachable = !items[i].Connected
			}
		}
	}

	Success(w, PaginatedResult{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	})
}

func (h *ClientHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	id, err := extractIDFromPath(r.URL.Path, "/api/v1/downloaders/")
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	var client model.ClientConfig
	if err := h.db.WithContext(r.Context()).First(&client, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			Error(w, http.StatusNotFound, 11001, "下载器不存在")
			return
		}
		Error(w, http.StatusInternalServerError, 50000, "查询下载器失败")
		return
	}

	var mappings []model.ClientPathMapping
	if err := h.db.WithContext(r.Context()).Where("source_client_id = ? OR reseed_client_id = ?", client.ID, client.ID).Find(&mappings).Error; err != nil {
		Error(w, http.StatusInternalServerError, 50000, "查询路径映射失败")
		return
	}

	Success(w, h.toResponse(&client, mappings))
}

func (h *ClientHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	var req createDownloaderRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}

	if req.Name == "" || req.Type == "" || req.URL == "" || req.Role == "" {
		Error(w, http.StatusBadRequest, 40001, "name, type, url, role 为必填项")
		return
	}
	if err := middleware.ValidateSafeURL(req.URL); err != nil {
		// §59.607 案A: 400 稳定文案（原拼接 scheme 解析细节不外泄）。
		// URL 原值不写日志——URL 可能携带凭据；ValidateSafeURL 错误文案只入日志
		h.logger.Warn("invalid client url", zap.String("op", "client_create"), zap.Error(err))
		Error(w, http.StatusBadRequest, 40001, "url 不合法")
		return
	}
	if req.Type != "qbittorrent" && req.Type != "transmission" {
		Error(w, http.StatusBadRequest, 40001, "type 必须为 qbittorrent 或 transmission")
		return
	}
	reqTTUID := uint(0)
	if req.TransferTargetUID != nil { // §59.508 附: 指针化解引用（创建语义=显式给定）
		reqTTUID = *req.TransferTargetUID
	}
	if reqTTUID != 0 && req.Type != "qbittorrent" {
		Error(w, http.StatusBadRequest, 40001, "配置转移目标的下载器必须是 qbittorrent 类型（transmission 的种子导出依赖本地文件，跨机不可达）")
		return
	}

	validRoles := map[string]bool{"seeding": true, "download": true, "source": true, "reseed": true}
	if !validRoles[req.Role] {
		Error(w, http.StatusBadRequest, 40001, "role 必须为 seeding/download/source/reseed")
		return
	}

	var existing model.ClientConfig
	if h.db.WithContext(r.Context()).Where("name = ?", req.Name).First(&existing).Error == nil {
		Error(w, http.StatusConflict, 40900, "下载器名称已存在")
		return
	}
	var existingURL model.ClientConfig
	if h.db.WithContext(r.Context()).Where("url = ?", req.URL).First(&existingURL).Error == nil {
		Error(w, http.StatusConflict, 40900, "下载器地址已存在（同一地址端口不能添加两次）")
		return
	}

	client := model.ClientConfig{
		Name:               req.Name,
		Type:               req.Type,
		URL:                req.URL,
		Username:           req.Username,
		Password:           req.Password,
		Enabled:            req.Enabled != nil && *req.Enabled,
		IsDefault:          req.IsDefault != nil && *req.IsDefault,
		Role:               req.Role,
		IsLocal:            req.IsLocal != nil && *req.IsLocal,
		SkipChecking:       req.SkipChecking != nil && *req.SkipChecking,             // §59.650
		TRBlocklistEnabled: req.TRBlocklistEnabled != nil && *req.TRBlocklistEnabled, // §59.792
		TransferTargetUID:  reqTTUID,
	}
	if req.TorrentDir != "" {
		cfgBytes, _ := json.Marshal(map[string]string{"torrent_dir": req.TorrentDir})
		client.Config = string(cfgBytes)
	}
	if err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// 清除同名的软删除记录（避免 uniqueIndex 冲突，修复"删除后重新添加失败"bug）
		if err := tx.Unscoped().Where("name = ?", client.Name).Delete(&model.ClientConfig{}).Error; err != nil {
			return err
		}
		if err := dbimpl.ForceCreateTx(tx, &client); err != nil {
			return err
		}
		for _, pm := range req.PathMappings {
			mapping := model.ClientPathMapping{
				SourceClientID: client.ID,
				ReseedClientID: client.ID,
				SourcePath:     pm.SourcePath,
				ReseedPath:     pm.ReseedPath,
			}
			if err := tx.Create(&mapping).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "创建下载器失败")
		return
	}

	h.logger.Info("downloader created", zap.String("name", client.Name), zap.String("type", client.Type))

	auditLog(r, "client", "create", "client", fmt.Sprintf("%d", client.ID), client.Name, "success")

	// §59.649 V-2: reload 失败响应可见（runtimeSynced 字段——DB 已变更
	// 而运行态未刷新的调用方可观测信号·A 方案用户裁决）
	runtimeSynced := true
	if h.clientMgr != nil {
		// §59.562 刀1: reload 失败不再静默——界面/DB 已变更而运行态未刷新的
		// 隐性不一致必须留日志证据（审计 01 §3.3）
		if err := h.clientMgr.Reload(context.Background()); err != nil {
			runtimeSynced = false
			h.logger.Warn("client reload after create failed",
				zap.String("op", "create"), zap.Uint("client_id", client.ID),
				zap.String("client_name", client.Name), zap.Error(err))
		}
	}

	// §59.796 V-2031-02: 创建即指令（原 HandleCreate 不下发——勾选
	// 开关创建的 TR 需重启/cron 才生效）。指令在 Reload 后（实例入池
	// 才可 Get）。失败回滚列+502 诚实回传。
	if client.Type == "transmission" && client.TRBlocklistEnabled {
		if cmdErr := h.applyBlocklistCmd(r.Context(), &client, "", false, true); cmdErr != nil {
			h.db.WithContext(r.Context()).Model(&model.ClientConfig{}).
				Where("id = ?", client.ID).Update("tr_blocklist_enabled", false)
			if h.clientMgr != nil {
				_ = h.clientMgr.ReloadClient(context.Background(), client.ID)
			}
			Error(w, http.StatusBadGateway, 11004, "TR 黑名单指令失败（TR 繁忙或不可达，详情见服务日志）")
			return
		}
	}

	var mappings []model.ClientPathMapping
	if err := h.db.WithContext(r.Context()).Where("source_client_id = ?", client.ID).Find(&mappings).Error; err != nil {
		h.logger.Error("query path mappings failed", zap.Uint("clientID", client.ID), zap.Error(err))
	}
	resp := h.toResponse(&client, mappings)
	resp.RuntimeSynced = &runtimeSynced
	Success(w, resp)
}

// applyBlocklistCmd §59.796 V-2031-02: 按新旧状态差下发 TR 黑名单指令。
// 开启: session-set(url,true)+blocklist-update；关闭/类型切走/下载器
// 禁用: 停用。ctx 必须为请求域（§附录A Request=r.Context）；指令失败
// 返回 error，调用方回滚 DB 列保证指令与落库一致。
func (h *ClientHandler) applyBlocklistCmd(ctx context.Context, client *model.ClientConfig, prevType string, prevTR bool, prevClientEnabled bool) error {
	isTR := client.Type == "transmission"
	needEnable := isTR && client.TRBlocklistEnabled && client.Enabled && (!prevTR || prevType != "transmission")
	needDisable := prevTR && prevType == "transmission" && (!isTR || !client.TRBlocklistEnabled || !client.Enabled)
	if !needEnable && !needDisable {
		return nil
	}
	if h.blocklistBaseURL == "" && h.blocklist == nil {
		return nil // 未装配形态（模块未启用）——无指令面
	}
	if h.clientMgr == nil {
		return nil // 无管理器（退化形态）——无从取实例
	}
	cCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cl, err := h.clientMgr.Get(client.ID)
	if err != nil {
		return fmt.Errorf("get client: %w", err)
	}
	tr, ok := cl.(blocklistTRController)
	if !ok {
		return fmt.Errorf("client %d is not a transmission instance", client.ID)
	}
	if needEnable {
		// §59.793: 地址单点——接口优先〔settings 用户显式〕；
		// 接口缺〔baseURL 形态〕时拼接。
		dlURL := h.blocklistBaseURL + blocklist.EndpointPath
		if h.blocklist != nil {
			dlURL = h.blocklist.DownloadURL(cCtx, dlURL)
		}
		if err := tr.SetBlocklist(cCtx, dlURL, true); err != nil {
			h.logger.Warn("blocklist: PUT session-set failed", zap.Uint("client", client.ID), zap.Error(err))
			return fmt.Errorf("session-set: %w", err)
		}
		size, err := tr.BlocklistUpdate(cCtx)
		if err != nil {
			h.logger.Warn("blocklist: PUT update failed", zap.Uint("client", client.ID), zap.Error(err))
			return fmt.Errorf("blocklist-update: %w", err)
		}
		h.logger.Info("blocklist: enabled via PUT", zap.Uint("client", client.ID), zap.Int64("rules", size))
		return nil
	}
	if err := tr.SetBlocklist(cCtx, "", false); err != nil {
		h.logger.Warn("blocklist: PUT disable failed", zap.Uint("client", client.ID), zap.Error(err))
		return fmt.Errorf("disable: %w", err)
	}
	h.logger.Info("blocklist: disabled via PUT", zap.Uint("client", client.ID))
	return nil
}

func (h *ClientHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		methodNotAllowed(w)
		return
	}

	id, err := extractIDFromPath(r.URL.Path, "/api/v1/downloaders/")
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	var client model.ClientConfig
	if err := h.db.WithContext(r.Context()).First(&client, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			Error(w, http.StatusNotFound, 11001, "下载器不存在")
			return
		}
		Error(w, http.StatusInternalServerError, 50000, "查询下载器失败")
		return
	}
	// §59.796 V-2031-02: 旧态快照（req.Type/TRBlocklistEnabled/Enabled
	// 变更前抓取——applyBlocklistCmd 按新旧差下发指令）。
	prevClientType := client.Type
	prevTRBlocklist := client.TRBlocklistEnabled
	prevClientEnabled := client.Enabled

	var req createDownloaderRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}

	if req.Name != "" {
		client.Name = req.Name
	}
	if req.Type != "" {
		if req.Type != "qbittorrent" && req.Type != "transmission" {
			Error(w, http.StatusBadRequest, 40001, "type 必须为 qbittorrent 或 transmission")
			return
		}
		client.Type = req.Type
	}
	if req.URL != "" {
		if err := middleware.ValidateSafeURL(req.URL); err != nil {
			// §59.607 案A: 400 稳定文案（URL 原值不写日志——可能含凭据）
			h.logger.Warn("invalid client url", zap.String("op", "client_update"), zap.Error(err))
			Error(w, http.StatusBadRequest, 40001, "url 不合法")
			return
		}
		client.URL = req.URL
	}
	if req.Username != "" {
		client.Username = req.Username
	}
	if req.Password != "" {
		client.Password = req.Password
	}
	if req.Role != "" {
		validRoles := map[string]bool{"seeding": true, "download": true, "source": true, "reseed": true}
		if !validRoles[req.Role] {
			Error(w, http.StatusBadRequest, 40001, "role 必须为 seeding, download, source 或 reseed")
			return
		}
		client.Role = req.Role
	}
	// §59.508 附: 指针守卫——省略字段不覆盖（旧版无条件覆盖：省略
	// transferTargetUid=静默清空转移目标·省略 enabled=静默禁用）
	if req.TransferTargetUID != nil {
		client.TransferTargetUID = *req.TransferTargetUID
	}
	if req.Enabled != nil {
		client.Enabled = *req.Enabled
	}
	if req.IsDefault != nil {
		client.IsDefault = *req.IsDefault
	}
	if req.IsLocal != nil {
		client.IsLocal = *req.IsLocal
	}
	// §59.650: qb 跳过校验开关（§59.508 指针语义——省略不改）
	if req.SkipChecking != nil {
		client.SkipChecking = *req.SkipChecking
	}
	// §59.792: TR 屏蔽PCDN开关（b 语义双向）。指针语义省略不改。
	// §59.796 V-2031-02: 仅记录意图——RPC 指令移到校验+事务成功之后
	// 〔原先改 TR 后校验：校验失败 TR 已被改；失败仅日志仍 200〕。
	// 非 TR 类型强制 false〔原持久化 true 根除〕。
	if req.TRBlocklistEnabled != nil {
		if client.Type == "transmission" {
			client.TRBlocklistEnabled = *req.TRBlocklistEnabled
		} else {
			client.TRBlocklistEnabled = false
		}
	}

	if client.TransferTargetUID != 0 && client.Type != "qbittorrent" {
		Error(w, http.StatusBadRequest, 40001, "配置转移目标的下载器必须是 qbittorrent 类型（transmission 的种子导出依赖本地文件，跨机不可达）")
		return
	}

	// url 唯一校验（排除自身，§55.14 地址唯一约束）
	var dupURL model.ClientConfig
	if h.db.WithContext(r.Context()).Where("url = ? AND id != ?", client.URL, client.ID).First(&dupURL).Error == nil {
		Error(w, http.StatusConflict, 40900, "下载器地址已存在（同一地址端口不能添加两次）")
		return
	}

	var configJSON string
	if req.TorrentDir != "" {
		cfgBytes, _ := json.Marshal(map[string]string{"torrent_dir": req.TorrentDir})
		configJSON = string(cfgBytes)
	} else if client.Config != "" {
		configJSON = client.Config
	} else {
		configJSON = ""
	}

	if err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// 清除同名的软删除记录（排除自身，避免 uniqueIndex 冲突）
		if err := tx.Unscoped().Where("name = ? AND id != ?", client.Name, client.ID).Delete(&model.ClientConfig{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&client).Updates(map[string]interface{}{
			"name":              client.Name,
			"type":              client.Type,
			"url":               client.URL,
			"username":          client.Username,
			"password":          client.Password,
			"role":              client.Role,
			"is_local":          client.IsLocal,
			"reseed_target_uid": client.TransferTargetUID,
			"enabled":           client.Enabled,
			"is_default":        client.IsDefault,
			"config":            configJSON,
			// §59.650 附（242 实证回归抓漏）: 原实现只改内存 struct 未入
			// 此 map——PUT 响应 true 而 DB/回读/前端恒 false（map Updates
			// 不读 struct 字段——v0.0.1805 实施遗漏·本行补齐）
			"skip_checking": client.SkipChecking,
			// §59.792 附〔§59.650 同型教训〕: tr_blocklist_enabled 入 map
			// ——map Updates 不读 struct 字段〔用户实测: 开关保存后回读
			// 恒 false——v0.0.2032 前实施遗漏本行〕
			"tr_blocklist_enabled": client.TRBlocklistEnabled,
		}).Error; err != nil {
			return err
		}
		if req.PathMappings != nil {
			if err := tx.Where("source_client_id = ?", client.ID).Delete(&model.ClientPathMapping{}).Error; err != nil {
				return err
			}
			for _, pm := range req.PathMappings {
				mapping := model.ClientPathMapping{
					SourceClientID: client.ID,
					ReseedClientID: client.ID,
					SourcePath:     pm.SourcePath,
					ReseedPath:     pm.ReseedPath,
				}
				if err := tx.Create(&mapping).Error; err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "更新下载器失败")
		return
	}

	h.logger.Info("downloader updated", zap.String("name", client.Name))

	auditLog(r, "client", "update", "client", fmt.Sprintf("%d", id), client.Name, "success")

	// §59.649 V-2: reload 失败响应可见（runtimeSynced 字段）
	runtimeSynced := true
	if h.clientMgr != nil {
		// §59.562 刀1: reload 失败不再静默（审计 01 §3.3）
		if err := h.clientMgr.ReloadClient(context.Background(), client.ID); err != nil {
			runtimeSynced = false
			h.logger.Warn("client reload after update failed",
				zap.String("op", "update"), zap.Uint("client_id", client.ID),
				zap.String("client_name", client.Name), zap.Error(err))
		}
	}

	// §59.796 V-2031-02/§59.797: TR 指令在校验+事务+ReloadClient 之后
	// 〔新实例入池再指令——qB→TR 同请求 raw API 场景旧实例阻断根除〕。
	// 指令失败回滚 tr_blocklist_enabled 列到旧值+502 回传〔200 假成功
	// 根除〕。覆盖：开启/关闭+类型切走/下载器禁用停用旧 TR。
	if cmdErr := h.applyBlocklistCmd(r.Context(), &client, prevClientType, prevTRBlocklist, prevClientEnabled); cmdErr != nil {
		h.db.WithContext(r.Context()).Model(&model.ClientConfig{}).
			Where("id = ?", client.ID).Update("tr_blocklist_enabled", prevTRBlocklist)
		if h.clientMgr != nil {
			_ = h.clientMgr.ReloadClient(context.Background(), client.ID)
		}
		Error(w, http.StatusBadGateway, 11004, "TR 黑名单指令失败（TR 繁忙或不可达，详情见服务日志）")
		return
	}

	var mappings []model.ClientPathMapping
	if err := h.db.WithContext(r.Context()).Where("source_client_id = ?", client.ID).Find(&mappings).Error; err != nil {
		h.logger.Error("query path mappings failed", zap.Uint("clientID", client.ID), zap.Error(err))
	}
	resp := h.toResponse(&client, mappings)
	resp.RuntimeSynced = &runtimeSynced
	Success(w, resp)
}

func (h *ClientHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w)
		return
	}

	id, err := extractIDFromPath(r.URL.Path, "/api/v1/downloaders/")
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	var client model.ClientConfig
	if err := h.db.WithContext(r.Context()).First(&client, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			Error(w, http.StatusNotFound, 11001, "下载器不存在")
			return
		}
		Error(w, http.StatusInternalServerError, 50000, "查询下载器失败")
		return
	}

	// §59.796 V-2031-02: 删除前 best-effort 停用旧 TR 黑名单（不阻断
	// 删除——失败仅日志；TR 侧 session-set 需显式关，否则 TR 继续拉
	// 已无人管理的端点）。
	if client.Type == "transmission" && client.TRBlocklistEnabled {
		if err := h.applyBlocklistCmd(r.Context(), &model.ClientConfig{ID: client.ID, Type: "transmission"}, "transmission", true, true); err != nil {
			h.logger.Warn("blocklist: disable on delete failed", zap.Uint("client", client.ID), zap.Error(err))
		}
	}

	if err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("source_client_id = ? OR reseed_client_id = ?", client.ID, client.ID).Delete(&model.ClientPathMapping{}).Error; err != nil {
			return err
		}
		// §59.251 架构不变式②：删除=删 ID=级联删全部数据（数据跟 ID 走）。
		// 保留面：rss_subscriptions（用户资产）/publish_result_records（发布历史审计）——
		// 悬空引用由列表层容忍，用户重新指派。
		cascade := []interface{}{
			&model.TorrentSnapshot{}, &model.ClusterScreenshotCache{},
			&model.SeedingTorrentRecord{}, &model.SeedingClientState{}, &model.SeedingClientConfig{},
			&model.FreeWaitEntry{}, &model.DownloadTask{}, &model.ClientPublishTarget{},
			&model.TorrentTraffic{}, &model.DownloaderSpeedSnapshot{}, &model.TrafficStatsHourly{},
			&model.PublishGroupMember{}, &model.ReseedMatch{}, &model.ScoringLog{}, &model.OrphanScanConfig{},
		}
		for _, m := range cascade {
			if err := tx.Unscoped().Where("client_uid = ?", client.ID).Delete(m).Error; err != nil {
				return err
			}
		}
		// 候选行双角色引用（client_uid 主/源）任一命中即级联
		if err := tx.Unscoped().Where("client_uid = ? OR source_client_uid = ?", client.ID, client.ID).Delete(&model.PublishCandidate{}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Delete(&client).Error
	}); err != nil {
		Error(w, http.StatusInternalServerError, 50000, "删除下载器失败")
		return
	}

	h.logger.Info("downloader deleted", zap.String("name", client.Name))
	auditLog(r, "client", "delete", "client", fmt.Sprintf("%d", id), client.Name, "success")

	// §59.649 V-2: reload 失败响应可见（runtimeSynced 字段）
	runtimeSynced := true
	if h.clientMgr != nil {
		// §59.562 刀1: reload 失败不再静默（审计 01 §3.3）
		if err := h.clientMgr.Reload(context.Background()); err != nil {
			runtimeSynced = false
			h.logger.Warn("client reload after delete failed",
				zap.String("op", "delete"), zap.Uint("client_id", client.ID),
				zap.String("client_name", client.Name), zap.Error(err))
		}
	}

	Success(w, map[string]interface{}{"runtimeSynced": runtimeSynced})
}

func (h *ClientHandler) HandleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	id, err := extractIDFromPath(r.URL.Path, "/api/v1/downloaders/", "/test")
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	var client model.ClientConfig
	if err := h.db.WithContext(r.Context()).First(&client, id).Error; err != nil {
		Error(w, http.StatusNotFound, 11001, "下载器不存在")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	ok, message, version, tested := h.testConnection(ctx, &client)
	if !ok {
		Error(w, http.StatusBadGateway, 11003, message)
		return
	}
	// §59.651 刀A: 测试成功→入池（诊断+激活——「测过即用」）。仅
	// enabled=true（§59.649 V-1 禁用语义镜像：禁用下载器测试是纯诊断
	// 不入池）。testConnection 透出的已建连实例直接入池（测试的连接
	// 即池的连接·不重建）。
	if h.clientMgr != nil && client.Enabled && tested != nil {
		h.clientMgr.Pool(tested)
	}
	Success(w, map[string]interface{}{
		"ok":      ok,
		"message": message,
		"version": version,
	})
}

func (h *ClientHandler) HandleTorrents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	id, err := extractIDFromPath(r.URL.Path, "/api/v1/downloaders/", "/torrents")
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	dlClient, err := h.buildClient(r.Context(), id)
	if err != nil {
		writeAppError(w, err)
		return
	}

	torrents, err := dlClient.GetSeedingTorrents(r.Context())
	if err != nil {
		writeAppError(w, err)
		return
	}

	Success(w, map[string]interface{}{
		"items": torrents,
		"total": len(torrents),
	})
}

func (h *ClientHandler) HandleFreeSpace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	id, err := extractIDFromPath(r.URL.Path, "/api/v1/downloaders/", "/free-space")
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	dlClient, err := h.buildClient(r.Context(), id)
	if err != nil {
		writeAppError(w, err)
		return
	}

	freeSpace, err := dlClient.GetFreeSpace(r.Context())
	if err != nil {
		writeAppError(w, err)
		return
	}

	totalDiskSpace := int64(0)
	if md, mdErr := dlClient.GetMainData(r.Context()); mdErr == nil && md != nil {
		totalDiskSpace = md.TotalDiskSpace
	}

	Success(w, map[string]interface{}{
		"freeSpace":      freeSpace,
		"totalDiskSpace": totalDiskSpace,
	})
}

func (h *ClientHandler) testConnection(ctx context.Context, cfg *model.ClientConfig) (bool, string, string, model.DownloaderClient) {
	// §59.607 案A: 四分支 err.Error() 收敛稳定文案（原作 message 经 handleTest
	// 的 502/11003 回显——下载器构造/连接细节不外泄·原始 err 只入服务端日志）
	switch cfg.Type {
	case "qbittorrent":
		c, err := qbittorrent.NewQBClient(cfg, nil, h.logger)
		if err != nil {
			h.logger.Error("test connection create client failed", zap.String("op", "client_test_qb"), zap.Uint("id", cfg.ID), zap.Error(err))
			return false, "创建 qBittorrent 客户端失败，请查看服务端日志", "", nil
		}
		if err := c.Connect(ctx); err != nil {
			h.logger.Error("test connection connect failed", zap.String("op", "client_test_qb"), zap.Uint("id", cfg.ID), zap.Error(err))
			return false, "连接下载器失败，请查看服务端日志", "", nil
		}
		return true, "连接成功", c.Version(), c
	case "transmission":
		c, err := transmission.NewTRClient(cfg, nil, h.logger)
		if err != nil {
			h.logger.Error("test connection create client failed", zap.String("op", "client_test_tr"), zap.Uint("id", cfg.ID), zap.Error(err))
			return false, "创建 Transmission 客户端失败，请查看服务端日志", "", nil
		}
		if err := c.Connect(ctx); err != nil {
			h.logger.Error("test connection connect failed", zap.String("op", "client_test_tr"), zap.Uint("id", cfg.ID), zap.Error(err))
			return false, "连接下载器失败，请查看服务端日志", "", nil
		}
		return true, "连接成功", "", c
	default:
		return false, "不支持的下载器类型: " + cfg.Type, "", nil
	}
}

func (h *ClientHandler) buildClient(ctx context.Context, id uint) (model.DownloaderClient, error) {
	var cfg model.ClientConfig
	if err := h.db.WithContext(ctx).First(&cfg, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, &model.AppError{Code: 11001, Message: "下载器不存在"}
		}
		return nil, &model.AppError{Code: 11002, Message: "查询下载器失败"}
	}

	// §59.649 V-1: 禁用语义门——禁用下载器不再被运行态操作（torrents/
	// free-space/maindata/pause/resume/delete/info 全走此路）。HandleTest
	// （:574 独立诊断路径）天然豁免——「先建后测」流不受影响。
	if !cfg.Enabled {
		return nil, &model.AppError{Code: 11004, Message: "下载器已禁用，无法执行此操作（如需诊断请用连接测试）"}
	}

	if h.clientMgr != nil {
		if pooled, err := h.clientMgr.Get(cfg.ID); err == nil {
			return pooled, nil
		}
	}

	var mappings []model.ClientPathMapping
	if err := h.db.WithContext(ctx).Where("source_client_id = ?", cfg.ID).Find(&mappings).Error; err != nil {
		return nil, &model.AppError{Code: 11002, Message: "查询路径映射失败"}
	}

	sharedPaths := make([]model.SharedPathMapping, 0, len(mappings))
	for _, m := range mappings {
		sharedPaths = append(sharedPaths, model.SharedPathMapping{
			SourcePath: m.SourcePath,
			ReseedPath: m.ReseedPath,
		})
	}

	switch cfg.Type {
	case "qbittorrent":
		c, err := qbittorrent.NewQBClient(&cfg, sharedPaths, h.logger)
		if err != nil {
			// §59.607 案A: AppError Message 稳定文案（Code 11002→writeAppError
			// 映射 500 不变——下载器构造细节不外泄·原始 err 只入服务端日志）
			h.logger.Error("build client failed", zap.String("op", "client_build_qb"), zap.Uint("id", cfg.ID), zap.Error(err))
			return nil, &model.AppError{Code: 11002, Message: "创建 qBittorrent 客户端失败，请查看服务端日志"}
		}
		if err := c.Connect(ctx); err != nil {
			return nil, err
		}
		return c, nil
	case "transmission":
		c, err := transmission.NewTRClient(&cfg, sharedPaths, h.logger)
		if err != nil {
			// §59.607 案A: 同上（Code 11002 映射不变）
			h.logger.Error("build client failed", zap.String("op", "client_build_tr"), zap.Uint("id", cfg.ID), zap.Error(err))
			return nil, &model.AppError{Code: 11002, Message: "创建 Transmission 客户端失败，请查看服务端日志"}
		}
		if err := c.Connect(ctx); err != nil {
			return nil, err
		}
		return c, nil
	default:
		return nil, &model.AppError{Code: 11002, Message: "不支持的下载器类型: " + cfg.Type}
	}
}

func extractIDFromPath(path string, prefix string, suffixes ...string) (uint, error) {
	p := strings.TrimPrefix(path, prefix)
	for _, s := range suffixes {
		p = strings.TrimSuffix(p, s)
	}
	p = strings.TrimSuffix(p, "/")
	n, err := strconv.ParseUint(p, 10, 32)
	if err != nil {
		return 0, apiError(ErrAPIInvalidID, "invalid id", nil)
	}
	return uint(n), nil
}

func (h *ClientHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.HandleRouteByPath(w, r)
}

func (h *ClientHandler) HandleRouteByPath(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	trimmed := strings.TrimRight(path, "/")

	if trimmed == "/api/v1/downloaders" {
		if r.Method == http.MethodGet {
			h.HandleList(w, r)
			return
		}
		if r.Method == http.MethodPost {
			h.HandleCreate(w, r)
			return
		}
		methodNotAllowed(w)
		return
	}

	remaining := strings.TrimPrefix(trimmed, "/api/v1/downloaders/")
	if remaining == "" || remaining == "/" {
		switch r.Method {
		case http.MethodGet:
			h.HandleList(w, r)
		case http.MethodPost:
			h.HandleCreate(w, r)
		default:
			methodNotAllowed(w)
		}
		return
	}

	remaining = strings.TrimPrefix(path, "/api/v1/downloaders/")
	remaining = strings.TrimRight(remaining, "/")
	parts := strings.SplitN(remaining, "/", 3)

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			h.HandleGet(w, r)
		case http.MethodPut:
			h.HandleUpdate(w, r)
		case http.MethodDelete:
			h.HandleDelete(w, r)
		default:
			methodNotAllowed(w)
		}
		return
	}

	idStr := parts[0]
	subResource := parts[1]

	switch subResource {
	case "test":
		r.URL.Path = "/api/v1/downloaders/" + idStr + "/test"
		h.HandleTest(w, r)
	case "torrents":
		if len(parts) == 3 && parts[2] != "" {
			subParts := strings.SplitN(parts[2], "/", 2)
			switch {
			case len(subParts) == 2 && subParts[1] == "pause":
				h.handleTorrentAction(w, r, idStr, "pause")
			case len(subParts) == 2 && subParts[1] == "resume":
				h.handleTorrentAction(w, r, idStr, "resume")
			default:
				h.handleTorrentInfo(w, r, idStr, subParts[0])
			}
		} else {
			r.URL.Path = "/api/v1/downloaders/" + idStr + "/torrents"
			h.HandleTorrents(w, r)
		}
	case "free-space":
		r.URL.Path = "/api/v1/downloaders/" + idStr + "/free-space"
		h.HandleFreeSpace(w, r)
	case "maindata":
		h.handleMaindata(w, r, idStr)
	default:
		Error(w, http.StatusNotFound, 40400, "路径不存在")
	}
}

func (h *ClientHandler) handleTorrentAction(w http.ResponseWriter, r *http.Request, idStr string, action string) {
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/api/v1/downloaders/"+idStr+"/torrents/"), "/"+action, 2)
	infoHash := parts[0]

	dlClient, err := h.buildClient(r.Context(), uint(id))
	if err != nil {
		writeAppError(w, err)
		return
	}

	switch action {
	case "pause":
		err = dlClient.PauseTorrent(r.Context(), infoHash)
	case "resume":
		err = dlClient.ResumeTorrent(r.Context(), infoHash)
	}
	if err != nil {
		writeAppError(w, err)
		return
	}
	Success(w, nil)
}

func (h *ClientHandler) handleTorrentInfo(w http.ResponseWriter, r *http.Request, idStr string, infoHash string) {
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}

	if r.Method == http.MethodDelete {
		dlClient, err := h.buildClient(r.Context(), uint(id))
		if err != nil {
			writeAppError(w, err)
			return
		}
		deleteFiles := parseBoolQuery(r, "deleteFiles", false) // §59.559 PR-D
		if err := dlClient.DeleteTorrent(r.Context(), infoHash, deleteFiles); err != nil {
			writeAppError(w, err)
			return
		}
		Success(w, nil)
		return
	}

	dlClient, err := h.buildClient(r.Context(), uint(id))
	if err != nil {
		writeAppError(w, err)
		return
	}
	info, err := dlClient.GetTorrentByHash(r.Context(), infoHash)
	if err != nil {
		writeAppError(w, err)
		return
	}
	if info == nil {
		Error(w, http.StatusNotFound, 11005, "种子不存在")
		return
	}
	Success(w, info)
}

func (h *ClientHandler) handleMaindata(w http.ResponseWriter, r *http.Request, idStr string) {
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		Error(w, http.StatusBadRequest, 40001, "无效的下载器 ID")
		return
	}
	dlClient, err := h.buildClient(r.Context(), uint(id))
	if err != nil {
		writeAppError(w, err)
		return
	}
	md, err := dlClient.GetMainData(r.Context())
	if err != nil {
		writeAppError(w, err)
		return
	}
	Success(w, md)
}

func (h *ClientHandler) handlePublishTargets(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var targets []model.ClientPublishTarget
		if err := h.db.WithContext(r.Context()).Find(&targets).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "failed to list publish targets")
			return
		}
		Success(w, targets)

	case http.MethodPost:
		var req struct {
			ClientUID       uint   `json:"client_uid"`
			SiteName        string `json:"site_name"`
			CategoryMapping string `json:"category_mapping"`
			SourceMapping   string `json:"source_mapping"`
			CodecMapping    string `json:"codec_mapping"`
			AutoPublish     bool   `json:"auto_publish"`
			NotifyOnPublish bool   `json:"notify_on_publish"`
			Enabled         bool   `json:"enabled"`
		}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		if req.ClientUID == 0 || req.SiteName == "" {
			Error(w, http.StatusBadRequest, 40001, "client_id and site_name are required")
			return
		}
		// §59.649 V-3: 存在性与 mapping 校验（原仅非空——可写孤儿配置
		// 〔不存在的下载器/站点〕+非法 JSON mapping 脏数据）
		var clientCount int64
		if err := h.db.WithContext(r.Context()).Model(&model.ClientConfig{}).
			Where("id = ?", req.ClientUID).Count(&clientCount).Error; err != nil || clientCount == 0 {
			Error(w, http.StatusBadRequest, 40002, "下载器不存在")
			return
		}
		// §59.649 V-3: 双查（name OR domain——GetByDBID 同款语义·
		// site_name 字段两种形态并存〔发布链中文名/部分场景 domain〕）
		var siteCount int64
		if err := h.db.WithContext(r.Context()).Model(&model.Site{}).
			Where("name = ? OR domain = ?", req.SiteName, req.SiteName).Count(&siteCount).Error; err != nil || siteCount == 0 {
			Error(w, http.StatusBadRequest, 40003, "站点不存在: "+req.SiteName)
			return
		}
		for label, m := range map[string]string{
			"category_mapping": req.CategoryMapping,
			"source_mapping":   req.SourceMapping,
			"codec_mapping":    req.CodecMapping,
		} {
			if m == "" {
				continue
			}
			var probe map[string]interface{}
			if err := json.Unmarshal([]byte(m), &probe); err != nil {
				Error(w, http.StatusBadRequest, 40004, label+" 非合法 JSON: "+err.Error())
				return
			}
		}
		target := model.ClientPublishTarget{
			ClientUID:       req.ClientUID,
			SiteName:        req.SiteName,
			CategoryMapping: req.CategoryMapping,
			SourceMapping:   req.SourceMapping,
			CodecMapping:    req.CodecMapping,
			AutoPublish:     req.AutoPublish,
			NotifyOnPublish: req.NotifyOnPublish,
			Enabled:         req.Enabled,
		}
		if err := dbimpl.ForceCreate(h.db.WithContext(r.Context()), &target); err != nil {
			if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "UNIQUE") {
				Error(w, http.StatusConflict, 40900, "publish target already exists")
				return
			}
			Error(w, http.StatusInternalServerError, 50000, "failed to create publish target")
			return
		}
		Success(w, target)

	case http.MethodPut:
		var req struct {
			ID              uint   `json:"id"`
			CategoryMapping string `json:"category_mapping"`
			SourceMapping   string `json:"source_mapping"`
			CodecMapping    string `json:"codec_mapping"`
			AutoPublish     *bool  `json:"auto_publish"`
			NotifyOnPublish *bool  `json:"notify_on_publish"`
			Enabled         *bool  `json:"enabled"`
		}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		var target model.ClientPublishTarget
		if err := h.db.WithContext(r.Context()).First(&target, req.ID).Error; err != nil {
			Error(w, http.StatusNotFound, 40400, "publish target not found")
			return
		}
		updates := map[string]interface{}{}
		if req.CategoryMapping != "" {
			updates["category_mapping"] = req.CategoryMapping
		}
		if req.SourceMapping != "" {
			updates["source_mapping"] = req.SourceMapping
		}
		if req.CodecMapping != "" {
			updates["codec_mapping"] = req.CodecMapping
		}
		if req.AutoPublish != nil {
			updates["auto_publish"] = *req.AutoPublish
		}
		if req.NotifyOnPublish != nil {
			updates["notify_on_publish"] = *req.NotifyOnPublish
		}
		if req.Enabled != nil {
			updates["enabled"] = *req.Enabled
		}
		if len(updates) > 0 {
			if err := h.db.WithContext(r.Context()).Model(&target).Updates(updates).Error; err != nil {
				Error(w, http.StatusInternalServerError, 50000, "更新下载器设置失败")
				return
			}
		}
		if err := h.db.WithContext(r.Context()).First(&target, req.ID).Error; err != nil {
			Error(w, http.StatusInternalServerError, 50000, "查询下载器设置失败")
			return
		}
		Success(w, target)

	case http.MethodDelete:
		var req struct {
			ID uint `json:"id"`
		}
		if !decodeJSONBody(w, r, &req) {
			return
		}
		result := h.db.WithContext(r.Context()).Delete(&model.ClientPublishTarget{}, req.ID)
		if result.RowsAffected == 0 {
			Error(w, http.StatusNotFound, 40400, "publish target not found")
			return
		}
		Success(w, map[string]string{"status": "deleted"})

	default:
		methodNotAllowed(w)
	}
}

// SetBlocklistPusher §59.792: TR 黑名单服务注入（开关指令+b 语义）。
// baseURL 为本地端点前缀（如 http://localhost:8765）。
func (h *ClientHandler) SetBlocklistPusher(p BlocklistPusher, baseURL string) {
	h.blocklist = p
	h.blocklistBaseURL = baseURL
}

// BlocklistPusher §59.793: 黑名单地址单点接口〔指令直连 TRClient——
// service 只贡献 DownloadURL〔settings 优先/fallback〕〕。
type BlocklistPusher interface {
	DownloadURL(ctx context.Context, fallback string) string
}
