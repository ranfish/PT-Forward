# FFmpeg libavfilter dovi_reshape 补丁（PT-Forward 定制）

## 背景（§59.628）

自编 ffmpeg CLI（bin/amd64/ffmpeg·FFmpeg 9.1 静态）内置 libavfilter 版
vf_dovi_reshape——DoVi P5 CPU reshaping **备用引擎**（生产主链=mpv 侧
dovi_reshape filter，见 patches/mpv/）。

## 源码树锚定

- examples/FFmpeg pin: `f45a79f629`（2026-11-27 upstream master）
- 更新流程：cd examples/FFmpeg && git fetch && git checkout <新pin> 后重放本目录补丁
- 应用与编译由 scripts/build-tools-compile.sh 确定性重建接管（无需手工）

## 手工应用（等价于脚本内置流程）

```bash
cd examples/FFmpeg
git checkout -f f45a79f629 && git checkout -- .
rm -f libavfilter/vf_dovi_reshape.c
git apply ../../patches/ffmpeg/ffmpeg-registration.patch
cp ../../patches/ffmpeg/vf_dovi_reshape.c libavfilter/
```

## filter 管线（备用 P5 链·15 帧用户验收）

```
dovi_reshape,format=gbrp10,
zscale=primaries=bt2020:transfer=smpte2084:matrix=gbr:range=full,
zscale=primaries=bt709:transfer=bt709:matrix=bt709:range=full:npl=95,
format=yuv420p        # jpeg -q:v 2 ≈95；png 走 format=rgb24 无损
```

## 已修复坑（§59.627 时代沉淀）

- GBRP plane 写入顺序：R→data[2]/G→data[0]/B→data[1]（循环移位=黄偏绿白偏红）
- 输出 TRC=SMPTE2084（误标 LINEAR=亮度异常）
- png 路径需 --enable-filter=scale（--disable-everything 关掉 auto 转换）
- FFmpeg 9.x FFFilter API/query_formats2 签名适配
