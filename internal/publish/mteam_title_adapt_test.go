package publish

// §59.822 锚：馒头标题投递层特化。
//   - 表驱动：词形族三对（Il bidone 审核实案）/ 六符号清洗 / 组名点号
//     保留 / 冒号删后双空格归一 / 非馒头零影响 / 幂等。
//   - 接线锚（consumer_gate_test.go 同款源码扫描·正向版）：变换必须
//     挂 buildExecuteForm 读列后 + 写回内存 meta——静默删失=馒头投递
//     回退 v1.05 词形（审核再拒）+ 落库「日志=发出的」语义断裂。
import (
	"os"
	"strings"
	"testing"
)

func TestMteamTitleAdapt(t *testing.T) {
	e := &PublishExecutor{}
	cases := []struct {
		name       string
		targetSite string
		in         string
		want       string
	}{
		{"Remux 词形（Il bidone 审核实案）", "馒头",
			"Il bidone 1955 1080p Blu-ray Remux AVC FLAC 1.0-PTer",
			"Il bidone 1955 1080p BluRay Remux AVC FLAC 1.0-PTer"},
		{"UHD 原盘词形（mteam 官方示例同款）", "馒头",
			"Jason X 2001 UHD Blu-ray 2160p HEVC DTS-HD MA5.1-MTeam",
			"Jason X 2001 UHD BluRay 2160p HEVC DTS-HD MA5.1-MTeam"},
		{"3D 词形", "馒头",
			"Movie 2010 3D Blu-ray AVC", "Movie 2010 3D BluRay AVC"},
		{"片名感叹号（Fired Up! 实案）", "馒头",
			"Fired Up! 2009 1080p MA WEB-DL x264 DDP 5.1-UBWEB",
			"Fired Up 2009 1080p MA WEB-DL x264 DDP 5.1-UBWEB"},
		{"片名感叹号（词中无空格）", "馒头",
			"Repo! The Genetic Opera 2008 1080p MA WEB-DL x264-UBWEB",
			"Repo The Genetic Opera 2008 1080p MA WEB-DL x264-UBWEB"},
		{"冒号清理+双空格归一", "馒头",
			"Kill Bill: Vol. 1 2003 1080p Blu-ray-GRP",
			"Kill Bill Vol. 1 2003 1080p BluRay-GRP"},
		{"五符号顺路清（;#$%）", "馒头",
			"Movie 2020 1080p;Blu#Ray$HD%Rip:AVC", "Movie 2020 1080pBluRayHDRipAVC"},
		{"组名/软件名点号保留", "馒头",
			"Movie 2020 1080p BluRay x264-E.Nomad",
			"Movie 2020 1080p BluRay x264-E.Nomad"},
		{"已驼峰幂等", "馒头",
			"Lisa Frankenstein 2024 BluRay 1080p x264 DTS-HD MA 5.1-MTeam",
			"Lisa Frankenstein 2024 BluRay 1080p x264 DTS-HD MA 5.1-MTeam"},
		{"非馒头零影响（词形原样）", "幸运",
			"Movie 1955 1080p Blu-ray Remux AVC FLAC 1.0-PTer",
			"Movie 1955 1080p Blu-ray Remux AVC FLAC 1.0-PTer"},
		{"非馒头零影响（符号原样）", "熊猫",
			"Help! 1965 1080p Blu-ray-GRP", "Help! 1965 1080p Blu-ray-GRP"},
		{"空标题", "馒头", "", ""},
	}
	for _, c := range cases {
		got := e.mteamTitleAdapt(c.targetSite, c.in)
		if got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// TestMteamTitleAdaptWired 接线锚——变换必须挂在 buildExecuteForm 读列后
// （executor_stages.go）+ 写回内存 meta。删失后果：馒头投递回退 v1.05
// 连字符词形（审核再拒「標題拼法錯誤」）+ 落库记列值≠实投值
// （§59.653 刀3「日志=发出的」语义断裂）。
func TestMteamTitleAdaptWired(t *testing.T) {
	data, err := os.ReadFile("executor_stages.go")
	if err != nil {
		t.Fatalf("read executor_stages.go: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "mteamTitleAdapt(") {
		t.Error("接线锚: executor_stages.go 缺 mteamTitleAdapt 调用（§59.822 馒头标题特化被删/移位？）")
	}
	if !strings.Contains(body, "meta.ReassembledTitle = publishTitle") {
		t.Error("接线锚: executor_stages.go 缺变换值写回内存 meta（落库「日志=发出的」§59.653 刀3 语义断裂）")
	}
}
