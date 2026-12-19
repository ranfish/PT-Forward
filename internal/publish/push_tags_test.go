package publish

import (
	"encoding/json"
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
)

// §59.728 锚：发布推种分类/标签——pushTagsJoined/落库规则〔「我们上传」终态才落〕。

// TestPushTagsJoined §59.728: []string→逗号串（PushRequest.Tags 形态）。
func TestPushTagsJoined(t *testing.T) {
	require.Equal(t, "", pushTagsJoined(nil))
	require.Equal(t, "", pushTagsJoined([]string{""}))
	require.Equal(t, "a", pushTagsJoined([]string{"a"}))
	require.Equal(t, "a,b", pushTagsJoined([]string{"a", "b"}))
	require.Equal(t, "a,b", pushTagsJoined([]string{"a", "", "b"}))
}

// TestRecordPushTagsOnlyUploadedFamily §59.728: 「我们上传」终态才落库
// 〔pushed/pushed_existing/uploaded 落；duplicate 不落——辅种补推不带标·用户定案〕。
func TestRecordPushTagsOnlyUploadedFamily(t *testing.T) {
	in := ExecuteInput{
		PushCategory: "发布种",
		PushTags:     []string{"官方发布"},
	}
	type testCase struct {
		status   string
		wantCat  string
		wantTags string
	}
	for _, tc := range []testCase{
		{"pushed", "发布种", `["官方发布"]`},
		{"pushed_existing", "发布种", `["官方发布"]`},
		{"uploaded", "发布种", `["官方发布"]`},
		{"uploaded_existing", "发布种", `["官方发布"]`},
		{"duplicate", "", ""},       // 站上已有——不落
		{"failed", "", ""},          // 失败——不落
		{"skipped_covered", "", ""}, // 预判置灰——不落
	} {
		// 复刻 recordResultFullWithLogs 的落库判定逻辑段
		pc, pt := in.PushCategory, ""
		if tc.status == "pushed" || tc.status == "pushed_existing" || tc.status == "uploaded" || tc.status == "uploaded_existing" {
			if b, err := json.Marshal(in.PushTags); err == nil {
				pt = string(b)
			}
		} else {
			pc = ""
		}
		require.Equal(t, tc.wantCat, pc, "status=%s category", tc.status)
		require.Equal(t, tc.wantTags, pt, "status=%s tags", tc.status)
	}
}

// TestExecuteInputPushFields §59.728: ExecuteInput 字段编译期存在锚。
func TestExecuteInputPushFields(t *testing.T) {
	in := ExecuteInput{
		PushCategory: "x",
		PushTags:     []string{"y"},
	}
	require.Equal(t, "x", in.PushCategory)
	require.Equal(t, []string{"y"}, in.PushTags)
	require.NotPanics(t, func() {
		_ = model.AddTorrentOptions{Category: in.PushCategory, Tags: in.PushTags}
	})
}
