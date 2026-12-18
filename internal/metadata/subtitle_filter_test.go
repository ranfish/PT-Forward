package metadata

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// §59.746 锚：副标题过滤双层架构——形态矩阵。

func newSubtitleFilterForTest(t *testing.T) *SubtitleFilter {
	t.Helper()
	return NewSubtitleFilter(nil, nil)
}

// TestSubtitleFilter_GroupTailCase 案源形态：组名+标注词尾剥·主体保留。
func TestSubtitleFilter_GroupTailCase(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("人生路不熟 / 年少有为【超高帧率 | DTS音效 | 中英双字】【主演: 乔杉 | 范丞丞 | 马丽 | 张婧仪 | 常远】QHstudIo小组作品", nil)
	require.Equal(t, "人生路不熟 / 年少有为【超高帧率 | DTS音效 | 中英双字】【主演: 乔杉 | 范丞丞 | 马丽 | 张婧仪 | 常远】", out)
}

// TestSubtitleFilter_PureWatermarkGuard 纯水印守卫：整条副标题只有水印——层内守卫不剥。
func TestSubtitleFilter_PureWatermarkGuard(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("QHstudIo小组作品", nil)
	require.Equal(t, "QHstudIo小组作品", out)
}

// TestSubtitleFilter_NumericAnchorNotStripped 纯数字组名段不锚（首字符字母门）。
func TestSubtitleFilter_NumericAnchorNotStripped(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("某电影 2023压制", nil)
	require.Equal(t, "某电影 2023压制", out)
}

// TestSubtitleFilter_ChinesePrefixNotStripped 中文前缀不过 ASCII 锚。
func TestSubtitleFilter_ChinesePrefixNotStripped(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("星球大战压制", nil)
	require.Equal(t, "星球大战压制", out)
}

// TestSubtitleFilter_NotInWordlistNotStripped 标注词不在词表不剥。
func TestSubtitleFilter_NotInWordlistNotStripped(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("某电影 官方中字", nil)
	require.Equal(t, "某电影 官方中字", out)
}

// TestSubtitleFilter_CustomSubstringDelete 自定义词子串删+双管道折叠残迹。
func TestSubtitleFilter_CustomSubstringDelete(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("某电影【超高帧率 | DTS音效 | 中英双字】", []string{"DTS音效"})
	require.Equal(t, "某电影【超高帧率 | 中英双字】", out)
}

// TestSubtitleFilter_CustomDeleteEmptyGuard 自定义删空守卫：该词不执行。
func TestSubtitleFilter_CustomDeleteEmptyGuard(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("国语中字", []string{"国语中字"})
	require.Equal(t, "国语中字", out)
}

// TestSubtitleFilter_EmptyShellCleanup 空壳清理：词恰为括号内容（空壳零宽删除·相邻文本直连）。
func TestSubtitleFilter_EmptyShellCleanup(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("某电影【DTS音效】正片", []string{"DTS音效"})
	require.Equal(t, "某电影正片", out)
}

// TestSubtitleFilter_FullWidthSpaceShell 全角空壳清理（Go \s 不匹配 U+3000——显式类）。
func TestSubtitleFilter_FullWidthSpaceShell(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	// 【DTS音效　】删除词后剩全角空格空壳【　】——显式空白类清理。
	out := f.Filter("某电影【DTS音效　】正片", []string{"DTS音效"})
	require.Equal(t, "某电影正片", out)
}

// TestSubtitleFilter_TailDanglingCleanup 尾悬挂分隔符剥。
func TestSubtitleFilter_TailDanglingCleanup(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	out := f.Filter("某电影【中英双字 | 】", []string{"中英双字"})
	require.Equal(t, "某电影", out)
}

// TestSubtitleFilter_ZeroChangeVerbatim 零变化原样返回（原样转载铁律——连 TrimSpace 都不做）。
func TestSubtitleFilter_ZeroChangeVerbatim(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	// 尾部空格在零变化时原样保留。
	out := f.Filter("某电影 国语中字 ", nil)
	require.Equal(t, "某电影 国语中字 ", out)
}

// TestSubtitleFilter_EmptyInput 空输入原样。
func TestSubtitleFilter_EmptyInput(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	require.Equal(t, "", f.Filter("", []string{"x"}))
	require.Equal(t, "  ", f.Filter("  ", []string{"x"}))
}

// TestSubtitleFilter_LayerAtomicity 层原子性：内置层剥尾后自定义层在剩余文本上跑。
func TestSubtitleFilter_LayerAtomicity(t *testing.T) {
	f := newSubtitleFilterForTest(t)
	// 内置层剥 QHstudIo小组作品 → "人生路不熟"；自定义词删"人生路不熟" → 删空守卫 → 不执行。
	out := f.Filter("人生路不熟QHstudIo小组作品", []string{"人生路不熟"})
	require.Equal(t, "人生路不熟", out)
}

// TestSubtitleFilter_NilReceiver nil receiver 安全。
func TestSubtitleFilter_NilReceiver(t *testing.T) {
	var f *SubtitleFilter
	require.Equal(t, "某电影QHstudIo小组作品", f.Filter("某电影QHstudIo小组作品", nil))
}
