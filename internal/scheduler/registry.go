package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
)

type TaskFunc func(ctx context.Context) error

type TaskEntry struct {
	Name              string     `json:"name"`
	Type              string     `json:"type"`
	Schedule          string     `json:"schedule"`
	Handler           TaskFunc   `json:"-"`
	LastRunAt         *time.Time `json:"last_run_at"`
	LastError         string     `json:"last_error"`
	SuccessCount      int64      `json:"success_count"`
	ErrorCount        int64      `json:"error_count"`
	ConsecutiveErrors int        `json:"consecutive_errors"`
	Paused            bool       `json:"paused"`
	Running           bool       `json:"running"`
}

// snapshot returns a deep copy of the TaskEntry for safe external consumption.
// §37 刀1: Handler is set to nil (prevents external invocation); LastRunAt
// is deep-copied to avoid shared mutable pointer. All mutable fields are
// copied by value under the caller's lock.
func (e *TaskEntry) snapshot() TaskEntry {
	cp := TaskEntry{
		Name:              e.Name,
		Type:              e.Type,
		Schedule:          e.Schedule,
		LastError:         e.LastError,
		SuccessCount:      e.SuccessCount,
		ErrorCount:        e.ErrorCount,
		ConsecutiveErrors: e.ConsecutiveErrors,
		Paused:            e.Paused,
		Running:           e.Running,
	}
	if e.LastRunAt != nil {
		t := *e.LastRunAt
		cp.LastRunAt = &t
	}
	return cp
}

type Registry struct {
	mu     sync.RWMutex
	tasks  map[string]*TaskEntry
	logger *zap.Logger
	cron   *cron.Cron
	ids    map[string]cron.EntryID
	ctx    context.Context
	cancel context.CancelFunc
	// wg §59.759 附三: runTask in-flight 统一跟踪〔cron 调度与 Trigger
	// 手动触发两路全部入组——原 Stop 只等 cron.Wait，Trigger 长任务
	///〔如 auto_update 手动触发跑 OTA 15min〕停机被腰斩——drain 缺口根治〕
	wg sync.WaitGroup
	// drainTimeout §59.658 审计66 V-02: Stop 排空超时（默认 30s·
	// 同包测试可缩短以覆盖超时分支）
	drainTimeout time.Duration
}

func NewRegistry(logger *zap.Logger) *Registry {
	return &Registry{
		tasks:  make(map[string]*TaskEntry),
		logger: logger,
		cron:   cron.New(cron.WithSeconds(), cron.WithLocation(time.Local)),
		ids:    make(map[string]cron.EntryID),
	}
}

func (r *Registry) Register(name, taskType, schedule string, handler TaskFunc) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.tasks[name]; exists {
		return schedulerError(ErrSchedulerDuplicate, fmt.Sprintf("task %q already registered", name), nil)
	}

	if verr := validateUserSchedule(schedule); verr != nil {
		return schedulerError(ErrSchedulerSchedule, verr.Error(), nil)
	}

	entry := &TaskEntry{
		Name: name,
		Type: taskType,
		// §59.759 附三: entry.Schedule 存 display 5 位形态（原存 normalize
		// 6 位——List/Get/回显用户可见面统一 5 位·§59.658 V-03 语义翻转）
		Schedule: schedule,
		Handler:  handler,
	}

	r.tasks[name] = entry

	scheduleStr := normalizeSchedule(schedule)
	id, err := r.cron.AddFunc(scheduleStr, func() {
		r.mu.RLock()
		paused := entry.Paused
		r.mu.RUnlock()
		if paused {
			return
		}
		ctx := r.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		r.runTask(ctx, entry) //nolint:gosec,errcheck // runTask handles errors internally
	})

	if err != nil {
		delete(r.tasks, name)
		return schedulerError(ErrSchedulerSchedule, fmt.Sprintf("invalid cron schedule %q", scheduleStr), err)
	}

	r.ids[name] = id
	entry.Schedule = scheduleForDisplay(scheduleStr)

	return nil
}

func (r *Registry) Unregister(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.tasks[name]; !exists {
		return schedulerError(ErrSchedulerNotFound, fmt.Sprintf("task %q not found", name), nil)
	}

	if id, ok := r.ids[name]; ok {
		r.cron.Remove(id)
		delete(r.ids, name)
	}
	delete(r.tasks, name)
	return nil
}

func (r *Registry) Trigger(ctx context.Context, name string) error {
	r.mu.RLock()
	entry, exists := r.tasks[name]
	if !exists {
		r.mu.RUnlock()
		return schedulerError(ErrSchedulerNotFound, fmt.Sprintf("task %q not found", name), nil)
	}
	paused := entry.Paused
	r.mu.RUnlock()

	if paused {
		return schedulerError(ErrSchedulerPaused, fmt.Sprintf("task %q is paused", name), nil)
	}

	return r.runTask(ctx, entry)
}

func (r *Registry) Pause(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.tasks[name]
	if !exists {
		return schedulerError(ErrSchedulerNotFound, fmt.Sprintf("task %q not found", name), nil)
	}
	entry.Paused = true
	return nil
}

func (r *Registry) Resume(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.tasks[name]
	if !exists {
		return schedulerError(ErrSchedulerNotFound, fmt.Sprintf("task %q not found", name), nil)
	}
	entry.Paused = false
	return nil
}

func (r *Registry) Reschedule(name, schedule string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, exists := r.tasks[name]
	if !exists {
		return schedulerError(ErrSchedulerNotFound, fmt.Sprintf("task %q not found", name), nil)
	}

	if verr := validateUserSchedule(schedule); verr != nil {
		return schedulerError(ErrSchedulerSchedule, verr.Error(), nil)
	}
	scheduleStr := normalizeSchedule(schedule)
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	if _, err := parser.Parse(scheduleStr); err != nil {
		return schedulerError(ErrSchedulerSchedule, fmt.Sprintf("invalid cron schedule %q", schedule), err)
	}

	if oldID, ok := r.ids[name]; ok {
		r.cron.Remove(oldID)
	}

	newID, err := r.cron.AddFunc(scheduleStr, func() {
		r.mu.RLock()
		paused := entry.Paused
		r.mu.RUnlock()
		if paused {
			return
		}
		ctx := r.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		r.runTask(ctx, entry) //nolint:gosec,errcheck // runTask handles errors internally
	})

	if err != nil {
		return schedulerError(ErrSchedulerSchedule, fmt.Sprintf("failed to reschedule %q", name), err)
	}

	r.ids[name] = newID
	// §59.658 审计66 V-03+§59.759 附三: entry 存实际生效值的 display 形态
	// 〔5 位——原存 normalize 6 位；List/Get/API 回显与 cron 实际行为
	// 一致且用户可见面统一 5 位〕
	entry.Schedule = scheduleForDisplay(scheduleStr)
	return nil
}

func (r *Registry) PauseAll() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, entry := range r.tasks {
		entry.Paused = true
	}
	return nil
}

// List returns snapshot copies of all tasks. §37 刀1: values (not pointers)
// prevent callers from reading mutable fields without lock.
func (r *Registry) List() []TaskEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]TaskEntry, 0, len(r.tasks))
	for _, entry := range r.tasks {
		result = append(result, entry.snapshot())
	}
	return result
}

// Get returns a snapshot copy of the named task. §37 刀1: value (not pointer)
// prevents callers from reading mutable fields without lock.
func (r *Registry) Get(name string) (TaskEntry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry, exists := r.tasks[name]
	if !exists {
		return TaskEntry{}, schedulerError(ErrSchedulerNotFound, fmt.Sprintf("task %q not found", name), nil)
	}
	return entry.snapshot(), nil
}

func (r *Registry) Start(ctx context.Context) error {
	r.ctx, r.cancel = context.WithCancel(ctx)

	r.cron.Start()

	r.mu.RLock()
	r.logger.Info("task registry started", zap.Int("tasks", len(r.tasks)))
	r.mu.RUnlock()

	return nil
}

func (r *Registry) Stop() error {
	r.mu.Lock()
	r.logger.Info("task registry stopping: draining in-flight tasks")
	r.mu.Unlock()

	stopCtx := r.cron.Stop()

	drainTimeout := r.drainTimeout
	if drainTimeout <= 0 {
		drainTimeout = 30 * time.Second
	}
	drainTimer := time.NewTimer(drainTimeout)
	defer drainTimer.Stop()

	// §59.759 附三: 合并等待——cron 调度任务〔stopCtx〕+ Trigger 手动任务
	// 〔wg——原只等 cron.Wait，Trigger 长任务停机被腰斩〕两源全 drained 才算完成
	allDone := make(chan struct{})
	go func() {
		<-stopCtx.Done()
		r.wg.Wait()
		close(allDone)
	}()

	select {
	case <-allDone:
		r.mu.Lock()
		r.logger.Info("all in-flight tasks drained")
		r.mu.Unlock()
	case <-drainTimer.C:
		// §59.658 审计66 V-02: 超时分支列运行中任务名（原只说 forcing
		// stop——「Registry 已停·任务仍在跑」窗口内是谁在跑不可见）
		r.mu.RLock()
		running := make([]string, 0, 4)
		for name, entry := range r.tasks {
			if entry.Running {
				running = append(running, name)
			}
		}
		r.mu.RUnlock()
		r.mu.Lock()
		if len(running) > 0 {
			r.logger.Warn("drain timeout exceeded, forcing stop (tasks still running)",
				zap.Strings("running_tasks", running))
		} else {
			r.logger.Warn("drain timeout exceeded, forcing stop")
		}
		r.mu.Unlock()
	}

	if r.cancel != nil {
		r.cancel()
	}

	r.mu.Lock()
	r.logger.Info("task registry stopped")
	r.mu.Unlock()
	return nil
}

func (r *Registry) runTask(ctx context.Context, entry *TaskEntry) error {
	// §59.759 附三: in-flight 入组〔cron 与 Trigger 两路统一——Stop drain 全覆盖〕
	r.wg.Add(1)
	defer r.wg.Done()

	r.mu.Lock()
	if entry.Running {
		r.mu.Unlock()
		r.logger.Warn("task already running, skipping", zap.String("task", entry.Name))
		return nil
	}
	entry.Running = true
	r.mu.Unlock()

	now := time.Now()
	var err error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				r.logger.Error("task panicked",
					zap.String("task", entry.Name),
					zap.Any("recover", rec),
				)
				err = fmt.Errorf("panic: %v", rec)
			}
		}()
		err = entry.Handler(ctx)
	}()

	r.mu.Lock()
	entry.LastRunAt = &now
	entry.Running = false
	if err != nil {
		entry.LastError = err.Error()
		entry.ErrorCount++
		entry.ConsecutiveErrors++
		if entry.ConsecutiveErrors >= 5 && entry.ConsecutiveErrors%5 == 0 {
			r.logger.Warn("task consecutive failures threshold reached",
				zap.String("task", entry.Name),
				zap.Int("consecutive_errors", entry.ConsecutiveErrors),
				zap.String("last_error", entry.LastError))
		}
	} else {
		entry.LastError = ""
		entry.SuccessCount++
		entry.ConsecutiveErrors = 0
	}
	r.mu.Unlock()

	return err
}

func normalizeSchedule(s string) string {
	// §59.759 附二: 输入预净化——全角空格（\u3000，中文输入法残留高频
	// 真实场景）转半角+trim。原缺失时：countFields 把全角串算 1 字段 →
	// default 拼接 → robfig parse 炸「invalid cron schedule」且错误回显里
	// 全角/半角肉眼无差——用户误诊为「系统要求 6 位」（v0.0.1989 用户报告案）。
	s = strings.ReplaceAll(s, "\u3000", " ")
	s = strings.TrimSpace(s)
	if s == "" {
		return "0 */5 * * * *"
	}

	parts := countFields(s)
	switch {
	case parts == 5:
		return "0 " + s
	case parts == 6:
		return s
	case parts == 1 && s == "*":
		return "0 * * * * *"
	}

	// §59.759 附二: 原 len==9 步进特例删除——`*/5 * * *`〔4 字段〕被拼成
	// 9 字段垃圾串（"0 %s * * * *"——历史死代码，无测试覆盖）。4 字段
	// 输入的正确语义=default 拼接成 5 字段 → robfig 拒（用户少写一段应报错）。
	return "0 " + s
}

// ValidateSchedule §59.761: 注册串/用户输入的完整校验（全角容错+trim+
// 非零秒拒+normalize+6 域 parse）——main 注册串防回涨锚与预检消费。
func ValidateSchedule(schedule string) error {
	if verr := validateUserSchedule(schedule); verr != nil {
		return verr
	}
	scheduleStr := normalizeSchedule(schedule)
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	if _, err := parser.Parse(scheduleStr); err != nil {
		return schedulerError(ErrSchedulerSchedule, fmt.Sprintf("invalid cron schedule %q", schedule), err)
	}
	return nil
}

// scheduleForDisplay §59.759 附三: 内部 6 位〔秒位恒 "0"〕→ 用户可见 5 位。
// 秒位非 "0" 时保真原样（理论上不会出现——validateUserSchedule 已拒；
// 防御路径兜底不丢信息）。
func scheduleForDisplay(scheduleStr string) string {
	if i := strings.IndexByte(scheduleStr, ' '); i > 0 && scheduleStr[:i] == "0" {
		return scheduleStr[i+1:]
	}
	return scheduleStr
}

// validateUserSchedule §59.759 附三〔用户定案：cron 统一 5 位〕: 6 字段
// 输入的秒位必须为 0（统一 5 位语义——秒级精度非系统所需；robfig 6 位
// 仅为内部实现形态）。非 0 秒位显式拒绝，错误引导 5 位输入。
func validateUserSchedule(s string) error {
	parts := countFields(s)
	if parts == 6 {
		if i := strings.IndexByte(s, ' '); i > 0 && s[:i] != "0" {
			return fmt.Errorf("仅支持 5 位 cron 表达式（秒位须省略或为 0，got %q）", s[:i])
		}
	}
	return nil
}

func countFields(s string) int {
	n := 0
	inField := false
	for _, c := range s {
		if c == ' ' || c == '\t' {
			inField = false
		} else if !inField {
			inField = true
			n++
		}
	}
	return n
}
