package titleparser

import "testing"

// §59.757 锚：影视种发错音乐区案——保镖 The.Bodyguard.1992 三站错区根修。
// genre「音乐」与影视类型词并存 = 题材标签（音乐电影）不触发 category.music；
// 纯音乐词（无影视词）= 资源类型 → music。
func TestInferCategory_MusicFilmGenreGate(t *testing.T) {
	tests := []struct {
		name       string
		genre      string
		want       string
		wantReason string
	}{
		// 案主：豆瓣保镖 genre=剧情/动作/爱情/惊悚/音乐 → movie
		{"保镖案_惊悚音乐并存", "剧情 / 动作 / 爱情 / 惊悚 / 音乐", "category.movie", "题材标签不触发 music"},
		{"摇滚夏令营_歌舞音乐", "喜剧 / 家庭 / 音乐 / 歌舞", "category.movie", "迪士尼音乐电影"},
		{"纪录片音乐并存", "纪录 / 音乐", "category.documentary", "音乐纪录片按纪录片走"},
		{"动画音乐并存", "动画 / 音乐", "category.animation", "动画音乐题材"},
		// 纯音乐条目（专辑/演唱会）→ music 保持
		{"纯音乐", "音乐", "category.music", "资源类型正确"},
		{"演唱会", "演唱会", "category.music", ""},
		{"纯音乐英文", "Music", "category.music", ""},
		{"concert", "concert", "category.music", ""},
		// 回归审核补充：同性/运动并存=影视题材〔词表补全〕
		{"同性_音乐并存", "同性 / 音乐", "category.movie", "音乐题材边缘 case 门拦"},
		{"运动_音乐并存", "运动 / 音乐", "category.movie", ""},
	}
	for _, tt := range tests {
		got := InferCategory(TitleComponents{}, "", tt.genre, "")
		if got != tt.want {
			t.Errorf("[%s] genre=%q → %q, want %q（%s）", tt.name, tt.genre, got, tt.want, tt.wantReason)
		}
	}
}

// §59.757 锚：ptgenGenreToSpecificCategory 同门〔源站泛化 movie 让位链〕
func TestPtgenGenreToSpecificCategory_MusicFilmGate(t *testing.T) {
	tests := []struct {
		genre string
		want  string
	}{
		{"剧情 / 惊悚 / 音乐", ""},          // 题材标签 → 不产出（无更具体类型）
		{"音乐", "category.music"},           // 纯音乐 → music
		{"动画 / 音乐", "category.animation"}, // 动画优先（音乐被门拦不影响其它判定）
	}
	for _, tt := range tests {
		got := ptgenGenreToSpecificCategory(tt.genre)
		if got != tt.want {
			t.Errorf("ptgenGenreToSpecificCategory(%q) = %q, want %q", tt.genre, got, tt.want)
		}
	}
}
