# mpv DoVi CPU reshaping 补丁（PT-Forward 定制）

## 背景（§59.300/§59.628）

DoVi Profile 5 截图偏色（IPT 原生 BL 直通必紫）——无头环境（vo=image
zimg 路径）下 libplacebo 的 dovi reshape 只在 GPU VO 存在，故内嵌纯 CPU
vf 实现 libplacebo reshape 数学链：

- `vf_dovi_reshape`：curves poly/MMR → nonlinear 矩阵+offset 折叠 →
  PQ EOTF → LMS→RGB → PQ OETF，输出重标记为标准 HDR10（bt2020nc/pq/limited）
- `el-source` 选项：P7 双流 RPU 泵取（保留·引擎不挂载——§59.300 附十四）
- 引擎接线：screenshot.go doviProfile==5 → `--vf=dovi_reshape,lavfi=[tonemap=mobius]`

## 版本矩阵（§59.628 换血终态）

| 组件 | 版本 | 说明 |
|---|---|---|
| mpv | master `6a981983`（2026-11-29） | 注册补丁干净命中；距 v0.42.0 仅 2 个无关 filter commit |
| libplacebo | `01097db3`（v7.387.0-191） | 自编精简静态（-Ddovi=enabled）；trixie apt 7.349 退役 |
| FFmpeg | `f45a79f629`（9.1 master） | 自编静态（含 patches/ffmpeg）；trixie apt 7.1 退役——**7.1 dovi_rpu 解析器静默丢 RPU = P5 偏色根因 A，9.1 修复** |

历史锁注记（旧版）：v0.41.0 时代因「trixie apt libplacebo 7.349 < master
要求 7.360」锁版本——libplacebo 自编后约束解除（§59.628 定案）。

## 构建（确定性重建——零手工步骤）

```bash
sg docker -c "docker build -f docker/Dockerfile.mpv-build -t mpv-build docker/"
sg docker -c "docker run --rm -v $PWD:/work -v /tmp/opencode/tools-out:/out \
  mpv-build bash /work/scripts/build-tools-compile.sh"
# 产物 → /out/{mpv,ffmpeg,ffprobe} → 拷贝 bin/amd64/
```

脚本内接管：checkout 锚定 → reset-clean → 干净应用本目录补丁 → 编译
（人工 git pull/手工补丁维护模式退役——examples 树=构建输入非工作产物）。

## 手工应用（等价于脚本内置流程）

```bash
cd examples/mpv
git checkout -f 6a981983 && git checkout -- .
rm -f video/filter/vf_dovi_reshape.c
git apply ../../patches/mpv/mpv-v0.41.0-registration.patch
cp ../../patches/mpv/vf_dovi_reshape.c video/filter/
```

（注册补丁名保留 v0.41.0 前缀=历史命名，内容对 master 兼容）

## 用法

```
mpv --vf=dovi_reshape=el-source='/path/disc.m2ts' ...   # 双流 P7（保留）
mpv --vf=dovi_reshape ...                              # 单流 P5/P8（帧自带元数据）
```

非 DoVi 帧自动 passthrough，可无条件启用。

## libplacebo 结构兼容注记（2026-12-02 核验）

vf_dovi_reshape.c 对 v7.387 的 pl_dovi_metadata 字段级兼容：comp[3]/
nonlinear/linear 全部字段名与类型未变；v7.387 追加的 nlq 字段（FEL 残差）
不使用且无害——struct pl_dovi_nlq_data 为未来能力储备。
