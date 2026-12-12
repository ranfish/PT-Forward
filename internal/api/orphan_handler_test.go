package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ranfish/pt-forward/internal/orphan"
	"go.uber.org/zap"
)

// §59.685 审计84 V-02 锚：孤儿删除四层闸口（密码+扫描命中+size 指纹
// 漂移保护+目录 recursive 显式确认）。原缺陷：无指纹绑定（扫描后目标
// 被替换仍可删）+目录 RemoveAll 盲删无确认+删除失败 err.Error() 直传
// +零审计。指纹与递归为后端契约锚——前端旧形态（无 size）必须被拒。
func TestOrphanDelete_GateAnchors(t *testing.T) {
	env := setupTestEnv(t)
	h := NewOrphanHandler(nil, nil, env.db, env.authManager, zap.NewNop())

	// 预置扫描结果：真实临时文件（5 字节）
	tmpFile, err := os.CreateTemp(t.TempDir(), "orphan-anchor-*.bin")
	if err != nil {
		t.Fatalf("temp file: %v", err)
	}
	if _, err := tmpFile.WriteString("hello"); err != nil {
		t.Fatalf("write: %v", err)
	}
	tmpFile.Close()
	fileEntry := orphan.Entry{Path: tmpFile.Name(), Name: "anchor-file", Size: 5, IsDir: false}

	// 真实临时目录（size 按条目记 0——目录指纹以请求侧一致为准）
	dirEntry := orphan.Entry{Path: t.TempDir(), Name: "anchor-dir", Size: 0, IsDir: true}

	setResults := func(entries ...orphan.Entry) {
		h.mu.Lock()
		h.lastResults = entries
		h.mu.Unlock()
	}

	doDelete := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/orphans/delete", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.handleDelete(w, r)
		return w
	}

	// ① size 指纹不匹配（扫描 5 vs 请求 999）→ 400（目标漂移保护锚）
	setResults(fileEntry)
	w := doDelete(`{"path":` + jsonStr(fileEntry.Path) + `,"password":"TestP@ss1","size":999}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("size mismatch: expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// ② 无 size（旧前端形态）→ 400（指纹必填）
	w = doDelete(`{"path":` + jsonStr(fileEntry.Path) + `,"password":"TestP@ss1"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("missing size: expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// ③ 指纹匹配 → 200 + is_dir=false + 磁盘真删
	w = doDelete(`{"path":` + jsonStr(fileEntry.Path) + `,"password":"TestP@ss1","size":5}`)
	if w.Code != http.StatusOK {
		t.Fatalf("valid delete: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(fileEntry.Path); !os.IsNotExist(err) {
		t.Errorf("file should be deleted from disk, stat err=%v", err)
	}
	if !strings.Contains(w.Body.String(), `"is_dir":false`) {
		t.Errorf("response should include is_dir summary: %s", w.Body.String())
	}

	// ⑧ §59.687 磁盘实时 size 漂移（缓存值匹配但磁盘文件被替换成不同
	// 大小——扫描后替换窗口）：缓存 5/请求 5 通过一层·磁盘实际 8 → 400
	reFile, err := os.CreateTemp(t.TempDir(), "orphan-anchor2-*.bin")
	if err != nil {
		t.Fatalf("temp file2: %v", err)
	}
	if _, err := reFile.WriteString("replaced!"); err != nil { // 8 字节
		t.Fatalf("write2: %v", err)
	}
	reFile.Close()
	setResults(orphan.Entry{Path: reFile.Name(), Name: "anchor-2", Size: 5, IsDir: false})
	w = doDelete(`{"path":` + jsonStr(reFile.Name()) + `,"password":"TestP@ss1","size":5}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("disk size drift: expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(reFile.Name()); err != nil {
		t.Errorf("drifted file must not be deleted: %v", err)
	}

	// ④ 目录 recursive=false → 400（RemoveAll 显式确认锚）
	setResults(dirEntry)
	w = doDelete(`{"path":` + jsonStr(dirEntry.Path) + `,"password":"TestP@ss1","size":0}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("dir without recursive: expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(dirEntry.Path); err != nil {
		t.Errorf("dir must not be deleted without recursive: %v", err)
	}

	// ⑤ 目录 recursive=true → 200 + 目录真删
	w = doDelete(`{"path":` + jsonStr(dirEntry.Path) + `,"password":"TestP@ss1","size":0,"recursive":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("dir with recursive: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(dirEntry.Path); !os.IsNotExist(err) {
		t.Errorf("dir should be deleted, stat err=%v", err)
	}

	// ⑥ 密码错误 → 403
	setResults(orphan.Entry{Path: "/nonexistent-anchor", Name: "x", Size: 1})
	w = doDelete(`{"path":"/nonexistent-anchor","password":"WrongP@ss","size":1}`)
	if w.Code != http.StatusForbidden {
		t.Errorf("wrong password: expected 403, got %d: %s", w.Code, w.Body.String())
	}

	// ⑦ 不在扫描结果中 → 400
	w = doDelete(`{"path":"/not-in-results","password":"TestP@ss1","size":1}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("not in results: expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

// jsonStr 测试助手：路径转 JSON 字符串字面量（Windows 反斜杠等转义）。
func jsonStr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// §59.685 审计84 V-03 锚：扫描配置路径边界（绝对路径+存在目录校验）。
func TestOrphanScanConfig_PathBoundary(t *testing.T) {
	env := setupTestEnv(t)
	h := NewOrphanHandler(nil, nil, env.db, env.authManager, zap.NewNop())

	doAdd := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/orphans/scan-configs", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.handleAddScanConfig(w, r)
		return w
	}

	// ① 相对路径 → 400
	w := doAdd(`{"client_id":1,"scan_path":"relative/path","enabled":true}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("relative path: expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// ② 不存在的绝对路径 → 400
	w = doAdd(`{"client_id":1,"scan_path":"/nonexistent/path/anchor","enabled":true}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("nonexistent path: expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// ③ 真实目录（Clean 归一——尾斜杠消除）→ 200 + 落库为 Clean 形态
	dir := filepath.Join(t.TempDir(), "sub")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	w = doAdd(`{"client_id":1,"scan_path":` + jsonStr(dir+string(filepath.Separator)) + `,"enabled":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("valid dir: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), jsonStr(dir)) {
		t.Errorf("stored path should be Clean form %q: %s", dir, w.Body.String())
	}
}
