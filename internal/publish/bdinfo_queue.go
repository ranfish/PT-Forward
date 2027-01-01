package publish

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"
)

// BDInfoScanTask 一次原盘扫描任务（簇级——同簇 59-74 站共享一次扫描产物）。
type BDInfoScanTask struct {
	ClientUID uint
	SavePath  string
	Name      string
	DiscPath  string // 磁盘门检测到的盘根路径（BDMV 父目录或 .iso 文件）
	// §59.361 B: 种子大小（快照 size）——超时自适应预算输入
	// （max(30min, size÷6MB/s×1.3)——pt29 NAS 6-8MB/s 实测下界）。
	Size int64
}

func (t BDInfoScanTask) key() string {
	return fmt.Sprintf("%d|%s|%s", t.ClientUID, t.SavePath, t.Name)
}

func (t BDInfoScanTask) String() string { return t.Name }

// BDInfoScanQueue 原盘 BDInfo 扫描任务队列（§59.319 P1）。
//
// 语义（§59.51 截图后台任务架构复刻 + 簇去重强化）：
//   - 全局单例**串行**消费——全盘扫描 IO 绑定（40G≈5min/90G≈11min），
//     串行即最优（避免多盘并发读竞争做种盘 IO）
//   - 簇键去重（client_uid|save_path|name）：pending/running 集合查重
//   - 每任务独立 Background ctx + 30min 上限（新版库支持真取消）
//   - panic recover：单任务崩溃不毒化队列
//   - onDone 回调（api 层注入）：落库 bd_info + 簇传播 + 规格重算
type BDInfoScanQueue struct {
	scanner *BDInfoScanner
	logger  *zap.Logger

	mu      sync.Mutex
	pending []BDInfoScanTask
	running *BDInfoScanTask
	onDone  func(task BDInfoScanTask, report string, err error)

	startOnce sync.Once
	wake      chan struct{}
}

func NewBDInfoScanQueue(scanner *BDInfoScanner, logger *zap.Logger) *BDInfoScanQueue {
	return &BDInfoScanQueue{
		scanner: scanner,
		logger:  logger,
		wake:    make(chan struct{}, 1),
	}
}

// SetOnDone 注册完成回调（装配期一次性调用，运行期只读）。
func (q *BDInfoScanQueue) SetOnDone(fn func(task BDInfoScanTask, report string, err error)) {
	q.mu.Lock()
	q.onDone = fn
	q.mu.Unlock()
}

// Enqueue 入队（簇键去重：已在 pending/running 则跳过返回 false）。
// 不查 DB 簇内是否已有产物——调用方负责（簇查重需要 DB，队列保持纯内存）。
func (q *BDInfoScanQueue) Enqueue(task BDInfoScanTask) bool {
	if task.DiscPath == "" || task.Name == "" || task.ClientUID == 0 {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running != nil && q.running.key() == task.key() {
		return false
	}
	for _, p := range q.pending {
		if p.key() == task.key() {
			return false
		}
	}
	q.pending = append(q.pending, task)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	q.logger.Info("bdinfo scan enqueued",
		zap.String("name", task.Name),
		zap.Int("pending", len(q.pending)))
	return true
}

// InFlight §59.860: 簇键在途（pending 或 running）——BI 守门消费
// （routeCluster 查询：扫描真实在做→发布等待）。判据镜像 Enqueue 的簇键
// 去重——同轮 preFetch 先 Enqueue（DetectDiscPath 真探测）后 classify，
// InFlight 即「扫描真的在做」：零盘探测重复·零毒簇死等·重启自愈天然
// 成立（任务丢失→本轮重投→回真）。nil 安全（未配置=无在途）。
func (q *BDInfoScanQueue) InFlight(clientUID uint, savePath, name string) bool {
	if q == nil || clientUID == 0 || savePath == "" || name == "" {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	key := (BDInfoScanTask{ClientUID: clientUID, SavePath: savePath, Name: name}).key()
	if q.running != nil && q.running.key() == key {
		return true
	}
	for _, p := range q.pending {
		if p.key() == key {
			return true
		}
	}
	return false
}

// Start 启动消费 goroutine（装配期 main 一次性调用·幂等）。
// §59.573 附（CI 首红驱动）：原「Enqueue 首次触发懒启动」让测试与
// 生产共享竞态窗口——worker 立即消费+快速失败任务会穿透测试的
// pending/dedup 同步断言（CI race 层实证 pending=1 want=2）。
// 显式生命周期对齐 Engine.Start 先例（§59.567 刀C）：测试不调
// Start 即无消费——断言确定性；生产装配即启动（行为等价）。
func (q *BDInfoScanQueue) Start() {
	q.startOnce.Do(func() { go q.loop() })
}

// BDInfoQueueStatus 队列状态快照（P3 手动批量端点/前端轮询共用）。
type BDInfoQueueStatus struct {
	Running      string   `json:"running"`
	RunningSince string   `json:"running_since,omitempty"`
	PendingCount int      `json:"pending_count"`
	Pending      []string `json:"pending"`
}

func (q *BDInfoScanQueue) Status() BDInfoQueueStatus {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := BDInfoQueueStatus{Pending: make([]string, 0, len(q.pending))}
	if q.running != nil {
		st.Running = q.running.Name
		st.RunningSince = time.Now().Format(time.RFC3339)
	}
	for _, p := range q.pending {
		st.Pending = append(st.Pending, p.Name)
	}
	st.PendingCount = len(q.pending)
	return st
}

func (q *BDInfoScanQueue) next() (BDInfoScanTask, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		return BDInfoScanTask{}, false
	}
	task := q.pending[0]
	q.pending = q.pending[1:]
	q.running = &task
	return task, true
}

func (q *BDInfoScanQueue) done() {
	q.mu.Lock()
	q.running = nil
	q.mu.Unlock()
}

func (q *BDInfoScanQueue) loop() {
	for range q.wake {
		for {
			task, ok := q.next()
			if !ok {
				break
			}
			q.runOne(task)
			q.done()
		}
	}
}

func (q *BDInfoScanQueue) runOne(task BDInfoScanTask) {
	// §59.51 审计同款：panic 防护——毒任务不毒化队列
	defer func() {
		if p := recover(); p != nil {
			q.logger.Error("bdinfo scan panic",
				zap.String("name", task.Name), zap.Any("panic", p))
			q.fireDone(task, "", fmt.Errorf("internal panic: %v", p))
		}
	}()
	// 脱离调用方 ctx（批量获取=Background/单条=HTTP 请求均不适配 5-11min 长任务）
	// §59.361 B: 超时自适应——max(30min 基数, size÷6MB/s×1.3)。
	// 本地快盘基线 5-11min（243）不受影响（size 小预算≈基数）；NAS 慢盘
	// （pt29 实测 6-8MB/s）44GB≈159min——30min 硬编码在数学上必超时。
	budget := 30 * time.Minute
	if task.Size > 0 {
		need := time.Duration(float64(task.Size) / 6e6 * 1.3 * float64(time.Second))
		if need > budget {
			budget = need
		}
	}
	// §59.568 刀1: 批量后台类：BDInfo 队列 30min（need 动态取大）——扫描队列预算·失败=下轮重扫
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	start := time.Now()
	report, err := q.scanner.Scan(ctx, task.DiscPath, nil)
	q.logger.Info("bdinfo scan finished",
		zap.String("name", task.Name),
		zap.Int64("elapsed_sec", int64(time.Since(start).Seconds())),
		zap.Bool("ok", err == nil),
		zap.Int("report_len", len(report)))
	q.fireDone(task, report, err)
}

func (q *BDInfoScanQueue) fireDone(task BDInfoScanTask, report string, err error) {
	q.mu.Lock()
	fn := q.onDone
	q.mu.Unlock()
	if fn != nil {
		fn(task, report, err)
	}
}
