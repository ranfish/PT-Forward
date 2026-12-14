package db

import (
	"encoding/json"

	"gorm.io/gorm"
)

// migration205 §59.704 刀A：海豹（GazellePW）发布表单配置补全。
//
// 背景：海豹 form_config 自 §59.462 起 enabled=true 但 form_fields 恒空
// （种子层 5 维格式字段全缺）——上传必失败。本 migration 外科式补全
// 8 个 form_fields 键 + 4 个 value_mappings 域（站方值集权威=
// examples/GazellePW/classes/const.php：$Sources/$Processings/$Codecs/
// $Resolutions——值=表单直投字符串非数字 ID）。
//
// 值集设计要点（六轮回归定案）：
//   · source/medium 域均挂 medium.* canonical 键（§59.664 source 域键
//     复用 medium 词条先例——家园同款；medium 域语义=GPW processing 处理维）
//   · "---" 项（F6）：WEB/HDTV 投 "---"（GPW $Processings 合法值+表单
//     默认对齐——inject 注释原设计「webdl→WEB+processing=---」）
//   · DIY 双项（F7 用户模型定案：DIY=修改过的原盘·独立处理维值）：
//     label "DIY"（BD 族）+ "UHD DIY"（UHD 族）——触发链零新代码：
//     mediumStdKeyOf 包含匹配（"Blu-ray DIY"→最长键 medium.bluray）+
//     diyMediumOption 通用联动（§59.407——RawTitle DIY 词形+label 含
//     DIY 项自动分发）
//   · codec 值大小写站方精确形态（XviD/DivX·第二轮 P2 修正）
//   · resolution 冷门键（r1440p/r4320p/r8640p/sd 等）挂 Other 兜底
//
// 外科式 patch（非全量覆写——保用户自定义其余配置）；幂等（已配置
// 键跳过——migration202 同款约定）。空态三问：海豹站不存在（其它环境）
// 或 form_config 为空 → 本 patch 的「站点行 miss 即 continue」=预期
// skip 语义（该环境无海豹站/未启用发布——非静默失效）。
func init() {
	RegisterMigration(205, "gazelle_form_fields", func(gormDB *gorm.DB) error {
		var raw string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE name = ?", "海豹").Scan(&raw).Error; err != nil || raw == "" {
			return nil // 无海豹站/未配置——预期 skip（幂等零动作）
		}
		cfg := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			return nil // 坏 JSON 不动（防御——migration202 同款）
		}
		patchGazelleFormFields(cfg)
		patchGazelleValueMappings(cfg)
		out, err := json.Marshal(cfg)
		if err != nil {
			return nil
		}
		return gormDB.Exec("UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE name = ?", string(out), "海豹").Error
	})
}

// patchGazelleFormFields 补 8 个逻辑域→表单字段名映射。
// 键设计（六轮回归定案）：
//   · "medium"→"processing"：executor jobs 段（FieldDomainMedium 域映射
//     ——medium 域 value_mappings 反查）的写入目标
//   · "processing"→"processing"：gpw_inject 直读（原盘 override 段
//     cfg.FormFields["processing"]）——双键各服务一段，缺一断一链
//   · "techinfo"→"mediainfo"：配了即让 assembleDescription 不把 MI 写
//     入描述（防双份——MI 走 mediainfo[] 专有字段，adapter 用
//     req.MediaInfo 直写不读此键——值仅需非空）
func patchGazelleFormFields(cfg map[string]any) {
	ff, _ := cfg["form_fields"].(map[string]any)
	if ff == nil {
		ff = map[string]any{}
		cfg["form_fields"] = ff
	}
	fields := map[string]string{
		"description":      "release_desc", // 种子层描述（组描述走 inject gpw_desc）
		"techinfo":         "mediainfo",    // MI 专有字段标记（防描述双份）
		"source":           "source",       // 片源（GPW Sources 值集）
		"medium":           "processing",   // executor 域映射目标
		"processing":       "processing",   // inject 原盘 override 直读
		"processing_other": "processing_other", // 碟规格（BD25/50/66/100）
		"codec":            "codec",        // 编码（GPW Codecs 值集）
		"standard":         "resolution",   // 分辨率（GPW Resolutions 值集）
	}
	for k, v := range fields {
		// §59.704 刀B 后续（migration206 同案加固）：空串键=历史残留噪声
		// 非用户自定义（空串域被运行时 `field != ""` 跳过=配了零行为——
		// 无「有意关闭」语义）——视为未配置覆写；非空值跳过（保自定义）。
		if cur, exists := ff[k]; !exists || cur == "" {
			ff[k] = v
		}
	}
}

// patchGazelleValueMappings 补 4 域值集（域键=executor FieldDomain 常量：
// source/medium/codec/standard——挂载 medium.*/video.*/resolution.* 键）。
func patchGazelleValueMappings(cfg map[string]any) {
	vm, _ := cfg["value_mappings"].(map[string]any)
	if vm == nil {
		vm = map[string]any{}
		cfg["value_mappings"] = vm
	}
	if _, exists := vm["source"]; !exists {
		vm["source"] = gazelleSourceOptions()
	}
	if _, exists := vm["medium"]; !exists {
		vm["medium"] = gazelleProcessingOptions()
	}
	if _, exists := vm["codec"]; !exists {
		vm["codec"] = gazelleCodecOptions()
	}
	if _, exists := vm["standard"]; !exists {
		vm["standard"] = gazelleResolutionOptions()
	}
}

func gazelleSourceOptions() []any {
	// GPW $Sources = ['VHS','DVD','HD-DVD','TV','HDTV','WEB','Blu-ray','Other']
	// VHS 无 canonical 键（medium 域无该键）不配——罕见形态走 fail-fast 拦。
	return []any{
		map[string]any{"label": "Blu-ray", "value": "Blu-ray", "standard_keys": []any{"medium.bluray", "medium.uhd_bluray", "medium.bdmv", "medium.iso", "medium.diy", "medium.uhd_diy"}},
		map[string]any{"label": "WEB", "value": "WEB", "standard_keys": []any{"medium.webdl", "medium.webrip"}},
		map[string]any{"label": "HDTV", "value": "HDTV", "standard_keys": []any{"medium.hdtv", "medium.uhdtv"}},
		map[string]any{"label": "DVD", "value": "DVD", "standard_keys": []any{"medium.dvd", "medium.dvdr"}},
		map[string]any{"label": "HD-DVD", "value": "HD-DVD", "standard_keys": []any{"medium.hddvd"}},
		map[string]any{"label": "TV", "value": "TV", "standard_keys": []any{"medium.tv"}},
		map[string]any{"label": "Other", "value": "Other", "standard_keys": []any{"medium.other"}},
	}
}

func gazelleProcessingOptions() []any {
	// GPW $Processings = ['---','Encode','Remux','DIY','Untouched']
	// 值=表单直投字符串；原盘未修改走 inject isOriginalDisc override
	// （Untouched+碟规格）——此处 medium.bluray 等键挂 Untouched 为
	// jobs 段通用链兜底（inject 优先级在其后覆盖，同值无害）。
	return []any{
		map[string]any{"label": "Untouched", "value": "Untouched", "standard_keys": []any{"medium.bluray", "medium.uhd_bluray", "medium.bdmv", "medium.iso", "medium.dvd", "medium.dvdr"}},
		map[string]any{"label": "Remux", "value": "Remux", "standard_keys": []any{"medium.remux", "medium.uhd_bluray_remux"}},
		map[string]any{"label": "Encode", "value": "Encode", "standard_keys": []any{"medium.encode", "medium.bdrip", "medium.minibd"}},
		// DIY 双项（F7 用户模型）：label 是 diyMediumOption 的族判键
		// （UHD/4K 词形分族）——BD 族 label "DIY"（无 UHD 词形）、UHD 族
		// label "UHD DIY"；value 同投 "DIY"（GPW 值集单值）。
		map[string]any{"label": "DIY", "value": "DIY", "standard_keys": []any{"medium.diy"}},
		map[string]any{"label": "UHD DIY", "value": "DIY", "standard_keys": []any{"medium.uhd_diy"}},
		// "---"（F6）：WEB/HDTV 无处理语义——GPW 表单默认项形态。
		map[string]any{"label": "---", "value": "---", "standard_keys": []any{"medium.webdl", "medium.hdtv", "medium.uhdtv", "medium.webrip"}},
	}
}

func gazelleCodecOptions() []any {
	// GPW $Codecs = ['DivX','XviD','x264','H.264','x265','H.265','Other']
	// 大小写=站方精确形态（第二轮 P2 修正：XviD 非 Xvid）。
	// 原盘视频流（H.264/MPEG-2 等原生格式）走通用链（blurayCodecOption
	// 仅在站方有 label "Bluray(" 前缀项时触发——海豹无此形态项不触发）。
	return []any{
		map[string]any{"label": "x264", "value": "x264", "standard_keys": []any{"video.x264", "video.x264_10bit"}},
		map[string]any{"label": "x265", "value": "x265", "standard_keys": []any{"video.x265"}},
		map[string]any{"label": "H.264", "value": "H.264", "standard_keys": []any{"video.h264"}},
		map[string]any{"label": "H.265", "value": "H.265", "standard_keys": []any{"video.h265"}},
		map[string]any{"label": "XviD", "value": "XviD", "standard_keys": []any{"video.xvid"}},
		map[string]any{"label": "DivX", "value": "DivX", "standard_keys": []any{"video.divx"}},
		// Other 兜底：冷门键（AV1/VVC/VC-1/VP9/MPEG 族等）+ lookupOtherOption
		// label 判定兜底（§59.273——海豹配 Other 项即在）。
		map[string]any{"label": "Other", "value": "Other", "standard_keys": []any{"video.av1", "video.h266", "video.vc1", "video.vp9", "video.mpeg", "video.mpeg1", "video.mpeg2", "video.mpeg4", "video.mvc", "video.prores", "video.other"}},
	}
}

func gazelleResolutionOptions() []any {
	// GPW $Resolutions = ['NTSC','PAL','480p','576p','720p','1080i','1080p',
	// '2160p','Other']——NTSC/PAL 不配（480p/576p 覆盖 SD 形态——
	// DVD 制式维 GPW 侧由 source 域承载）。
	return []any{
		map[string]any{"label": "2160p", "value": "2160p", "standard_keys": []any{"resolution.r2160p"}},
		map[string]any{"label": "1080p", "value": "1080p", "standard_keys": []any{"resolution.r1080p"}},
		map[string]any{"label": "1080i", "value": "1080i", "standard_keys": []any{"resolution.r1080i"}},
		map[string]any{"label": "720p", "value": "720p", "standard_keys": []any{"resolution.r720p"}},
		map[string]any{"label": "576p", "value": "576p", "standard_keys": []any{"resolution.r576p"}},
		map[string]any{"label": "480p", "value": "480p", "standard_keys": []any{"resolution.r480p"}},
		// Other 兜底：r1440p/r4320p/r8640p 等超纲分辨率键（第二轮 P2）。
		map[string]any{"label": "Other", "value": "Other", "standard_keys": []any{"resolution.other", "resolution.r1440p", "resolution.r4320p", "resolution.r8640p", "resolution.sd", "resolution.r360p", "resolution.r540p"}},
	}
}
