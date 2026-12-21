package titleparser

import "testing"

// §59.757 锚：影视种发错音乐区案——保镖 The.Bodyguard.1992 三站错区根修。
// genre「音乐」与影视类型词并存 = 题材标签（音乐电影）不触发 category.music；
// 纯音乐词（无影视词）= 资源类型 → music。
// §59.757 附二: isMusicAudio〔文件树纯音频〕OR 门——四象限全覆盖。
func TestInferCategory_MusicFilmGenreGate(t *testing.T) {
	tests := []struct {
		name          string
		genre         string
		isMusicAudio  bool
		seasonEpisode string
		want          string
		wantReason    string
	}{
		// 案主：豆瓣保镖 genre=剧情/动作/爱情/惊悚/音乐 → movie（视频+混合 genre）
		{"保镖案_惊悚音乐并存", "剧情 / 动作 / 爱情 / 惊悚 / 音乐", false, "", "category.movie", "题材标签不触发 music"},
		{"摇滚夏令营_歌舞音乐", "喜剧 / 家庭 / 音乐 / 歌舞", false, "", "category.movie", "迪士尼音乐电影"},
		{"纪录片音乐并存", "纪录 / 音乐", false, "", "category.documentary", "音乐纪录片按纪录片走"},
		{"动画音乐并存", "动画 / 音乐", false, "", "category.animation", "动画音乐题材"},
		// 视频形态 + 纯音乐 genre → music（演唱会 BD/MV——PT 音乐区收）
		{"纯音乐_视频形态", "音乐", false, "", "category.music", "演唱会视频归音乐区"},
		{"演唱会", "演唱会", false, "", "category.music", ""},
		{"纯音乐英文", "Music", false, "", "category.music", ""},
		{"concert", "concert", false, "", "category.music", ""},
		// §59.757 附二: 纯音频〔isMusicAudio〕——即使拉错条目 genre 混合仍 music
		{"OST拉错条目_音频救场", "剧情 / 惊悚 / 音乐", true, "", "category.music", "文件树音频=物理事实"},
		{"纯音频_无genre", "", true, "", "category.music", "音频无 genre 也 music"},
		// 回归审核补充：同性/运动并存=影视题材〔词表补全〕
		{"同性_音乐并存", "同性 / 音乐", false, "", "category.movie", "音乐题材边缘 case 门拦"},
		{"运动_音乐并存", "运动 / 音乐", false, "", "category.movie", ""},
		// §59.757 附二回归审核补：音频×季集词 edge——物理事实优先于标题解析
		// V-1974-01 修正：注入 SeasonEpisode 验证 ② 前短路〔原空转——
		// TitleComponents{} 恒空则旧顺序②后也返回 music 无法区分〕
		{"音频合集_带季集词", "", true, "S01", "category.music", "SXX 标记也被②前短路拦截"},
	}
	for _, tt := range tests {
		c := TitleComponents{SeasonEpisode: tt.seasonEpisode}
		got := InferCategory(c, "", tt.genre, "", tt.isMusicAudio)
		if got != tt.want {
			t.Errorf("[%s] genre=%q audio=%v se=%q → %q, want %q（%s）", tt.name, tt.genre, tt.isMusicAudio, tt.seasonEpisode, got, tt.want, tt.wantReason)
		}
	}
}

// §59.757 附二 锚：① 让位链音频短路——source 泛化 movie + 纯音频 →
// specific 短路 music（OST 案：源站泛化标 movie + 豆瓣拉错条目）。
// source=audiobook 等细分类不受音频短路影响〔① 直接命中保护〕。
func TestInferCategory_MusicAudioPromotionGate(t *testing.T) {
	tests := []struct {
		name         string
		source       string
		genre        string
		isMusicAudio bool
		want         string
	}{
		{"OST案_源站泛化movie_音频", "movie", "剧情 / 音乐", true, "category.music"},
		{"有声书_源站分类保护", "audiobook", "音乐", true, "category.audiobook"},
		{"无损_源站分类保护", "lossless", "音乐", true, "category.lossless_music"},
		{"源站泛化movie_视频_纯音乐genre", "movie", "音乐", false, "category.music"},
		{"源站泛化movie_视频_混合genre", "movie", "剧情 / 音乐", false, "category.movie"},
		// §59.757 附二回归审核补：source 细分类的音频——① 分类语义保护
		{"源站剧集_音频保护", "tv series", "音乐", true, "category.tv_series"},
	}
	for _, tt := range tests {
		got := InferCategory(TitleComponents{}, tt.source, tt.genre, "", tt.isMusicAudio)
		if got != tt.want {
			t.Errorf("[%s] source=%q genre=%q audio=%v → %q, want %q", tt.name, tt.source, tt.genre, tt.isMusicAudio, got, tt.want)
		}
	}
}

// §59.757 锚：ptgenGenreToSpecificCategory 同门〔源站泛化 movie 让位链〕
func TestPtgenGenreToSpecificCategory_MusicFilmGate(t *testing.T) {
	tests := []struct {
		genre string
		want  string
	}{
		{"剧情 / 惊悚 / 音乐", ""},              // 题材标签 → 不产出（无更具体类型）
		{"音乐", "category.music"},          // 纯音乐 → music
		{"动画 / 音乐", "category.animation"}, // 动画优先（音乐被门拦不影响其它判定）
	}
	for _, tt := range tests {
		got := ptgenGenreToSpecificCategory(tt.genre)
		if got != tt.want {
			t.Errorf("ptgenGenreToSpecificCategory(%q) = %q, want %q", tt.genre, got, tt.want)
		}
	}
}
