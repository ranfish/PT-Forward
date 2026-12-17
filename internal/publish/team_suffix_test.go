package publish

// §59.722 锚：海胆 team_suffix 自由文本直填——不走值集匹配。
import (
	"testing"

	"github.com/ranfish/pt-forward/internal/model"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestTeamMapping_FreeTextSuffix §59.722: form_fields.team = "team_suffix"
// → 直接返回组名文本〔不查值集〕——组名 miss 值集也成功。
func TestTeamMapping_FreeTextSuffix(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}

	// 海胆形态：team_suffix 自由文本 + 值集只有 FRDS
	cfg := &model.PublishFormConfig{
		FormFields: map[string]string{"team": "team_suffix"},
		ValueMappings: map[string][]model.FormValueMapping{
			"team": {
				{Label: "FRDS", Value: "FRDS"},
			},
		},
	}

	// QHstudIo 组——值集 miss 但自由文本应直接返回
	meta := &model.TorrentMetadata{Title: "X 2026 2160p WEB-DL-QHstudIo"}
	m := e.teamMapping(cfg, meta)
	require.NotNil(t, m)
	require.Equal(t, "QHstudIo", m.Value)
	require.Equal(t, "QHstudIo", m.Label)
}

// TestTeamMapping_FreeTextSuffix_EmptyGroup §59.722: 组名空 → nil。
func TestTeamMapping_FreeTextSuffix_EmptyGroup(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}
	cfg := &model.PublishFormConfig{
		FormFields: map[string]string{"team": "team_suffix"},
	}
	meta := &model.TorrentMetadata{Title: "X 2026 WEB-DL"} // 无组名
	m := e.teamMapping(cfg, meta)
	require.Nil(t, m)
}

// TestTeamMapping_SelectStillWorks §59.722 对照锚：team_sel 下拉形态
// 不受影响——仍走值集匹配。
func TestTeamMapping_SelectStillWorks(t *testing.T) {
	e := &PublishExecutor{logger: zap.NewNop()}

	cfg := &model.PublishFormConfig{
		FormFields: map[string]string{"team": "team_sel[4]"},
		ValueMappings: map[string][]model.FormValueMapping{
			"team": {
				{Label: "FRDS", Value: "42"},
				{Label: "CMCTV", Value: "43"},
			},
		},
	}

	// FRDS → 值集命中
	meta := &model.TorrentMetadata{Title: "X 2026-FRDS"}
	m := e.teamMapping(cfg, meta)
	require.NotNil(t, m)
	require.Equal(t, "42", m.Value) // 值集 value

	// UnknownGRP → 值集 miss → lookupOtherOption → nil（无 Other）
	meta2 := &model.TorrentMetadata{Title: "X 2026-UnknownGRP"}
	m2 := e.teamMapping(cfg, meta2)
	require.Nil(t, m2)
}
