#!/bin/bash
# build-tools-compile.sh — §59.628/§59.756 四步确定性重建（构建容器内运行）
#
# ① FFmpeg 9.1 静态（libav*.a + ffmpeg/ffprobe 二进制，含 patches/ffmpeg dovi_reshape）
# ② libplacebo 精简静态（-Ddovi=enabled·色彩数学+dovi 映射）
# ③ mpv master 静态链（含 patches/mpv vf_dovi_reshape）
# ④ MediaInfo v26.12 静态（CMake 识别层全开+I/O/输出层裁剪·§59.756
#    MediaInfoLib/MediaInfo/ZenLib/brotli 四树 pin，CLI 壳 g++ 直链）
# ⑤ OxiPNG v9.1.5 静态（§59.855 五件套·rustc cargo 直编·PNG 无损压缩
#    4K 截图体积治理条件两级链——cargo build --release --locked·crates
#    直连失败自动 ustc sparse fallback）
# 产物 → /out/{ffmpeg,ffprobe,mpv,mediainfo,oxipng}；mpv 全量构建日志 → /out/mpv-build.log
#
# 确定性重建：examples 树=构建输入非工作产物——checkout 锚定 commit →
# reset-clean → 干净应用 patches → 编译。
# 产物缓存：FFmpeg/libplacebo/MediaInfo 层按「脚本指纹」缓存在 /cache（宿主挂载）——
# 脚本内容变化（pin/flags）自动失效全量重建；mpv 链接调试迭代分钟级。
set -euo pipefail

# 容器 root 挂载宿主用户仓库：git「dubious ownership」检查豁免
# （构建容器一次性环境·三个 examples 树的 checkout 锚定操作前提）
git config --global --add safe.directory '*'
git config --global advice.detachedHead false

REPO=/work
OUT=/out
CACHE=/cache
FF_PREFIX=$CACHE/ff
LP_PREFIX=$CACHE/lp
STAMP=$(md5sum "$0" | cut -d' ' -f1)
mkdir -p "$OUT" "$CACHE"

# 源码树锚定（版本权威记录见 docs/31 §59.628 + patches/*/README.md）
FFMPEG_PIN=f45a79f629
LIBPLACEBO_PIN=01097db3
MPV_PIN=6a981983

# §59.756: MediaInfo 族四树 pin（v26.12 release commits；升级跟 upstream
# release 走——MI 输入面开放需识别能力最大化，区别于 ffmpeg 按需锁死）
MEDIAINFOLIB_PIN=063ffc875
MEDIAINFO_CLI_PIN=ca59afe6e
ZENLIB_PIN=33c466e
BROTLI_PIN=ed738e8

# §59.855: OxiPNG 五件套 pin（v9.1.5 tag commit·trixie rustc 1.85 兼容；
# master 10.2.x MSRV 1.88 不可用——升级需评估构建容器 rustc 版本）
OXIPNG_PIN=c7d462f9

echo "=========================================================="
echo "① FFmpeg 9.1 静态（pin $FFMPEG_PIN + patches/ffmpeg）"
echo "=========================================================="
if [ -f "$FF_PREFIX/lib/libavcodec.a" ] && [ "$(cat "$FF_PREFIX/.stamp" 2>/dev/null)" = "$STAMP" ]; then
  echo "cache hit（脚本指纹 $STAMP）——跳过 FFmpeg 全量重建"
else
  cd "$REPO/examples/FFmpeg"
  git checkout -f "$FFMPEG_PIN"
  git checkout -- . 2>/dev/null || true
  rm -f libavfilter/vf_dovi_reshape.c
  git apply "$REPO/patches/ffmpeg/ffmpeg-registration.patch"
  # §59.634: CMCTV 形态非标 TS（DOVI 视频标 0x06 私有流）→改判 HEVC
  git apply "$REPO/patches/ffmpeg/mpegts-dovi-private.patch"
  cp "$REPO/patches/ffmpeg/vf_dovi_reshape.c" libavfilter/

  rm -rf /tmp/ffsrc && mkdir -p /tmp/ffsrc && cd /tmp/ffsrc
  # 组件矩阵（§59.628 权威规格）：解码 hevc/h264+音频最小集+字幕族；
  # 编码 png/mjpeg（mpv image_writer 走 lavc）；filter dovi/zscale/tonemap/
  # scale/format（buffer/buffersink 9.1 强制内置无需 enable）
  "$REPO/examples/FFmpeg/configure" \
    --prefix="$FF_PREFIX" \
    --disable-shared --enable-static --enable-pic \
    --disable-everything \
    --enable-libzimg \
    --enable-protocol=file --enable-protocol=pipe \
    --enable-demuxer=matroska --enable-demuxer=mov --enable-demuxer=mpegts \
    --enable-demuxer=avi \
    --enable-demuxer=image2 \
    --enable-muxer=image2 --enable-muxer=mjpeg --enable-muxer=null \
    --enable-decoder=hevc --enable-decoder=h264 \
    --enable-decoder=mpeg2video --enable-decoder=vc1 \
    --enable-libdav1d --enable-decoder=libdav1d \
    --enable-decoder=mpeg4 --enable-decoder=av1 \
    --enable-decoder=vp9 --enable-decoder=vp8 \
    --enable-parser=hevc --enable-parser=h264 \
    --enable-parser=mpegvideo --enable-parser=av1 --enable-parser=vc1 \
    --enable-parser=mpeg4video --enable-parser=vp9 \
    --enable-decoder=aac --enable-decoder=ac3 --enable-decoder=eac3 \
    --enable-decoder=dca --enable-decoder=flac --enable-decoder=truehd \
    --enable-decoder=mp3 \
    --enable-decoder=pgssub --enable-decoder=ass \
    --enable-decoder=ssa --enable-decoder=subrip --enable-decoder=movtext \
    --enable-decoder=dvbsub --enable-decoder=webvtt \
    --enable-decoder=mjpeg --enable-decoder=png \
    --enable-encoder=png --enable-encoder=mjpeg --enable-encoder=wrapped_avframe \
    --enable-filter=dovi_reshape --enable-filter=zscale \
    --enable-filter=tonemap --enable-filter=scale --enable-filter=format \
    --enable-filter=null --enable-filter=psnr \
    --enable-filter=palettegen --enable-filter=paletteuse \
    --enable-filter=lutrgb \
    --disable-doc --disable-avdevice \
    --cc=gcc --extra-cflags='-O2' \
    2>&1 | tail -2
  make -j"$(nproc)" ffmpeg ffprobe 2>&1 | tail -2
  make install 2>&1 | tail -1
  strip "$FF_PREFIX/bin/ffmpeg" "$FF_PREFIX/bin/ffprobe"
  echo "$STAMP" > "$FF_PREFIX/.stamp"
fi
ls -la "$FF_PREFIX/bin/"

echo ""
echo "=========================================================="
echo "② libplacebo 精简静态（pin $LIBPLACEBO_PIN·无补丁）"
echo "=========================================================="
if [ -f "$LP_PREFIX/lib/libplacebo.a" ] && [ "$(cat "$LP_PREFIX/.stamp" 2>/dev/null)" = "$STAMP" ]; then
  echo "cache hit——跳过 libplacebo 全量重建"
else
  cd "$REPO/examples/libplacebo"
  git checkout -f "$LIBPLACEBO_PIN"
  git checkout -- . 2>/dev/null || true
  rm -rf build
  # -Ddovi=enabled 关键：pl_dovi_metadata 映射是 mpv 编译前提；
  # -Dlibdovi=disabled：外部 libdovi 库不需要（走 FFmpeg side data 路径）
  meson setup build --buildtype=minsize \
    --prefix="$LP_PREFIX" --libdir=lib --default-library=static \
    -Ddovi=enabled -Dlibdovi=disabled \
    -Dvulkan=disabled -Dopengl=disabled -Dd3d11=disabled \
    -Dglslang=disabled -Dshaderc=disabled \
    -Dlcms=disabled -Dunwind=disabled -Dxxhash=disabled \
    -Ddemos=false -Dtests=false -Dbench=false -Dfuzz=false \
    2>&1 | tail -8
  ninja -C build install 2>&1 | tail -1
  echo "$STAMP" > "$LP_PREFIX/.stamp"
fi
ls -la "$LP_PREFIX/lib/"

echo ""
echo "=== .pc 规整（§59.628：FFmpeg 9.1 已全量并入 Libs——本步骤为防御性规整+libplacebo vulkan 清理）==="
python3 - <<'PYEOF'
import glob
for p in glob.glob('/cache/ff/lib/pkgconfig/*.pc') + glob.glob('/cache/lp/lib/pkgconfig/*.pc'):
    # 严格按行解析（历史教训：正则 \s* 跨行捕获把 Cflags 行拼进 Libs——
    # ld 收到字面量 "Cflags:" 参数即断链）
    lines = open(p).read().splitlines()
    libs_idx = None
    priv_val = ''
    for i, ln in enumerate(lines):
        if ln.startswith('Libs:'):
            libs_idx = i
        elif ln.startswith('Libs.private:'):
            priv_val = ln[len('Libs.private:'):].strip()
    changed = False
    if priv_val and libs_idx is not None and priv_val not in lines[libs_idx]:
        lines[libs_idx] = lines[libs_idx] + ' ' + priv_val
        changed = True
    # libplacebo.pc：vulkan disabled 构建仍声明 Requires: vulkan——stubs 内部
    # 符号已覆盖，链上 libvulkan.so 会成为生产镜像不存在的运行时依赖
    for i, ln in enumerate(lines):
        if ln.strip() == 'Requires: vulkan':
            lines[i] = 'Requires:'
            changed = True
    # libplacebo 静态库含 C++ 对象（src/convert.cc 的 std::from_chars）——
    # C 消费者（mpv）需显式链 C++ 运行时（共享库形态由 .so DT_NEEDED 自带，
    # 静态化后暴露；生产镜像运行时依赖 libstdc++6）
    if p.endswith('libplacebo.pc'):
        for i, ln in enumerate(lines):
            if ln.startswith('Libs:') and '-lstdc++' not in ln:
                lines[i] = ln + ' -lstdc++'
                changed = True
                break
    if changed:
        open(p, 'w').write('\n'.join(lines) + '\n')
        print('normalized:', p)
PYEOF

echo ""
echo "=========================================================="
echo "③ mpv master 静态链（pin $MPV_PIN + patches/mpv）"
echo "=========================================================="
cd "$REPO/examples/mpv"
git checkout -f "$MPV_PIN"
git checkout -- . 2>/dev/null || true
rm -f video/filter/vf_dovi_reshape.c
git apply "$REPO/patches/mpv/mpv-v0.41.0-registration.patch"
cp "$REPO/patches/mpv/vf_dovi_reshape.c" video/filter/
rm -rf build
export PKG_CONFIG_PATH="$FF_PREFIX/lib/pkgconfig:$LP_PREFIX/lib/pkgconfig"
meson setup build --buildtype=minsize \
  -Dcplayer=true -Dlibmpv=false -Dtests=false -Dbuild-date=false \
  -Dmanpage-build=disabled -Dhtml-build=disabled \
  -Dalsa=disabled -Dpulse=disabled -Djack=disabled -Dpipewire=disabled \
  -Doss-audio=disabled -Dsndio=disabled -Dsdl2-audio=disabled \
  -Dgl=disabled -Dvulkan=disabled -Degl=disabled \
  -Dx11=disabled -Dwayland=disabled -Ddrm=disabled -Dgbm=disabled \
  -Dcaca=disabled -Dsdl2-video=disabled -Dsixel=disabled -Dxv=disabled \
  -Dplain-gl=disabled -Dvdpau=disabled -Dvaapi=disabled \
  -Dshaderc=disabled -Dspirv-cross=disabled \
  -Dcuda-hwaccel=disabled -Dcuda-interop=disabled \
  -Dcdda=disabled -Ddvbin=disabled -Ddvdnav=disabled \
  -Dlibbluray=enabled -Dlibavdevice=disabled \
  -Dlibarchive=disabled \
  -Dlua=disabled -Djavascript=disabled \
  -Drubberband=disabled -Dvapoursynth=disabled \
  -Dcplugins=disabled -Dsdl2-gamepad=disabled \
  -Dlcms2=disabled -Dzimg=enabled \
  -Duchardet=disabled \
  2>&1 | tee "$OUT/mpv-meson.log" | tail -3
ninja -C build 2>&1 | tee "$OUT/mpv-build.log" | tail -3
strip build/mpv
cp build/mpv "$OUT/mpv"
cp "$FF_PREFIX/bin/ffmpeg" "$FF_PREFIX/bin/ffprobe" "$OUT/"

echo ""
echo "=========================================================="
echo "④ MediaInfo v26.12 静态（CMake·§59.756 识别层全开+I/O/输出层裁剪）"
echo "=========================================================="
MI_PREFIX=$CACHE/mi
mkdir -p "$MI_PREFIX"
if [ -f "$OUT/mediainfo" ] && [ -f "$MI_PREFIX/.stamp" ] && [ "$(cat "$MI_PREFIX/.stamp" 2>/dev/null)" = "$STAMP" ]; then
  echo "cache hit（脚本指纹 $STAMP）——跳过 MediaInfo 全量重建"
else
  # 源码树锚定（无补丁——上游源码直编；四树均 §59.756 确定性管理）
  # 回归审核修正：pin 锚定失败必须显性 exit（原 `(cd && checkout -f && ... || true)`
  # 复合式中 || true 因优先级吞掉 pin 失败——确定性静默破坏）；「丢弃本地改动」
  # 单独一步保持容错（幂等无害）。
  for entry in "MediaInfoLib:$MEDIAINFOLIB_PIN" "MediaInfo:$MEDIAINFO_CLI_PIN" "ZenLib:$ZENLIB_PIN" "brotli:$BROTLI_PIN"; do
    tree="${entry%%:*}"; pin="${entry##*:}"
    ( cd "$REPO/examples/$tree" && git checkout -f "$pin" ) \
      || { echo "FAIL: examples/$tree pin $pin 锚定失败"; exit 1; }
    ( cd "$REPO/examples/$tree" && git checkout -- . 2>/dev/null ) || true
  done

  rm -rf /tmp/mibuild && mkdir -p /tmp/mibuild && cd /tmp/mibuild
  # §59.756 裁剪边界（区别于 ffmpeg 白名单制——MI 输入面开放解析层不裁）：
  # 关=I/O 层网络 Reader（LIBCURL/LIBMMS）+输出层 graph 可视化（GRAPH）；
  # 开=解析层全量（CMake feature 全 DEFAULT=上游推导）+ T35 显式 ON 双保险
  # + brotli bundled 静态（box 解压识别能力保留+零运行时依赖）
  cmake -S "$REPO/examples/MediaInfoLib/Project/CMake" -B mil \
    -DCMAKE_BUILD_TYPE=Release \
    -DBUILD_SHARED_LIBS=OFF \
    -DBUILD_ZENLIB=ON -DBUILD_ZLIB=OFF -DBUILD_BROTLI=ON \
    -DMEDIAINFO_T35=ON -DMEDIAINFO_LIBCURL=OFF -DMEDIAINFO_LIBMMS=OFF -DMEDIAINFO_GRAPH=OFF \
    2>&1 | tee "$OUT/mi-cmake.log" | tail -3
  cmake --build mil -j"$(nproc)" 2>&1 | tee "$OUT/mi-build.log" | tail -3

  # CLI 壳（CLI 3 源 + Common/Core.cpp，g++ 直链——上游 CMake 无 CLI target；
  # -DUNICODE 对齐库侧 ABI〔ZenLib ENABLE_UNICODE 默认 ON→String=Ztring，
  # 不定义则 String=std::string 符号签名错位〕；Common/Preferences.cpp 是
  # VCL〔BCB 专用〕勿编）
  CLI_SRC=$REPO/examples/MediaInfo/Source/CLI
  MIL_SRC=$REPO/examples/MediaInfoLib/Source
  MI_SRC=$REPO/examples/MediaInfo/Source
  MI_LIB=$(find /tmp/mibuild/mil -name 'libmediainfo.a' | head -1)
  ZEN_LIB=$(find /tmp/mibuild/mil -name 'libzen.a' | head -1)
  BROTLI_LIBS=$(find /tmp/mibuild/mil -name 'libbrotli*.a' ! -name 'libbrotlienc*' | sort | tr '\n' ' ')
  [ -n "$MI_LIB" ] && [ -n "$ZEN_LIB" ] && [ -n "$BROTLI_LIBS" ] || { echo "SELF-CHECK FAIL: 库产物定位失败（$MI_LIB/$ZEN_LIB/$BROTLI_LIBS）"; exit 1; }
  # --start-group：brotli 静态库依赖序免疫〔libbrotlidec 引用 brotlicommon 的
  # _kBrotliPrefixCodeRanges——find|sort 字母序会 common 在前 dec 在后反序，group
  # 循环解析兜根；亦覆盖未来库间循环引用〕
  g++ -std=c++17 -O2 -DUNICODE -o "$OUT/mediainfo" \
    -I"$REPO/examples/ZenLib/Source" -I"$MIL_SRC" -I"$MIL_SRC/MediaInfo" -I"$MI_SRC" \
    "$CLI_SRC/CLI_Main.cpp" "$CLI_SRC/CommandLine_Parser.cpp" "$CLI_SRC/Help.cpp" \
    "$MI_SRC/Common/Core.cpp" \
    -Wl,--start-group "$MI_LIB" "$ZEN_LIB" $BROTLI_LIBS -Wl,--end-group \
    -lz -lpthread 2> "$OUT/mi-link.log" || { echo "CLI 链接失败"; cat "$OUT/mi-link.log" | head -8; exit 1; }
  strip "$OUT/mediainfo"
  echo "$STAMP" > "$MI_PREFIX/.stamp"
fi
ls -la "$OUT/mediainfo"

echo ""
echo "=========================================================="
echo "⑤ OxiPNG v9.1.5 静态（§59.855 五件套·PNG 无损压缩工具）"
echo "=========================================================="
# §59.855: 4K 截图体积治理——quantizePNG 条件两级链的第五件套。
# rustc 1.85（trixie）满足 v9.1.5 MSRV（10.2.x 要 1.88 不用 master）。
# crates 索引：直连失败自动 ustc sparse fallback（29 网络实测）。
OXI_PREFIX=$CACHE/oxi
mkdir -p "$OXI_PREFIX"
if [ -f "$OUT/oxipng" ] && [ -f "$OXI_PREFIX/.stamp" ] && [ "$(cat "$OXI_PREFIX/.stamp" 2>/dev/null)" = "$STAMP" ]; then
  echo "cache hit——跳过 OxiPNG 全量重建"
else
  cd "$REPO/examples/oxipng"
  git checkout -f "$OXIPNG_PIN"
  git checkout -- . 2>/dev/null || true
  # 直连 crates.io（配 CA）→ 失败 ustc sparse 镜像
  if ! cargo build --release --locked 2>&1 | tail -2; then
    echo "crates.io 直连失败，切换 ustc sparse 镜像"
    mkdir -p ~/.cargo
    printf '[source.crates-io]\nreplace-with = "ustc"\n[source.ustc]\nregistry = "sparse+https://mirrors.ustc.edu.cn/crates.io-index/"\n' > ~/.cargo/config.toml
    cargo build --release --locked 2>&1 | tail -3
  fi
  strip target/release/oxipng
  cp target/release/oxipng "$OUT/oxipng"
  echo "$STAMP" > "$OXI_PREFIX/.stamp"
fi
ls -la "$OUT/oxipng"

echo ""
echo "=========================================================="
echo "编译后自检（组件矩阵逐项核对·缺项即失败）"
echo "=========================================================="
chk() { local l; l="$("$OUT/ffmpeg" -hide_banner "-$1" 2>/dev/null)" || true; echo "$l" | grep -qw "$2" || { echo "SELF-CHECK FAIL: $1 缺 $2"; exit 1; }; }
chkp() { "$OUT/ffmpeg" -hide_banner -h "parser=$2" >/dev/null 2>&1 || { echo "SELF-CHECK FAIL: parser 缺 $2"; exit 1; }; }
chk decoders mpeg2video
chk decoders vc1
chk decoders mpeg4
chk decoders av1
chk decoders libdav1d
chk decoders vp9
chk decoders vp8
chk demuxers avi
chk decoders hevc
chk decoders h264
chkp parser hevc
chkp parser h264
chkp parser mpegvideo
chk decoders pgssub
chk decoders mov_text
chk decoders subrip
chk decoders ass
chk decoders dvbsub
chk decoders dca
chk decoders aac
chk decoders mjpeg
chk decoders png
chk encoders png
chk encoders mjpeg
chk filters dovi_reshape
chk filters zscale
chk filters tonemap
chk filters scale
chk filters format
chk filters buffer
chk filters palettegen
chk filters paletteuse
chk filters lutrgb
chk filters buffersink
chk demuxers matroska
chk demuxers mov
chk demuxers mpegts
chk demuxers image2
chk muxers null
"$OUT/mpv" --no-config --vf=help 2>&1 | grep -q dovi_reshape || { echo "SELF-CHECK FAIL: mpv 缺 dovi_reshape"; exit 1; }
echo "组件自检全过 ✓"

echo ""
echo "=== MediaInfo 识别锚（§59.756 锚点制——区别于 ffmpeg 白名单逐项制）==="
# 轻锚：版本（CI 必过）
"$OUT/mediainfo" --version 2>&1 | grep -q 'v26.12' || { echo "SELF-CHECK FAIL: mediainfo 版本非 v26.12"; exit 1; }
# 深锚：AV1 T.35 HDR10+ 检测（青蛙 211861 案根修锚——样本在场才跑；
# 29 构建：-e MI_HDR10PLUS_SAMPLE=/sample/xxx.mp4 -v 宿主样本目录:/sample:ro）
if [ -n "${MI_HDR10PLUS_SAMPLE:-}" ] && [ -f "$MI_HDR10PLUS_SAMPLE" ]; then
  "$OUT/mediainfo" "$MI_HDR10PLUS_SAMPLE" 2>&1 | grep -q 'SMPTE ST 2094' \
    || { echo "SELF-CHECK FAIL: AV1 HDR10+ ST 2094 未检出"; exit 1; }
  echo "MediaInfo 深锚通过（AV1 T.35 ST 2094 检出）✓"
else
  echo "MediaInfo 深锚跳过（MI_HDR10PLUS_SAMPLE 未提供）"
fi

echo ""
echo "=== mpv 动态依赖（预期：libass/libzimg/libbluray/libjpeg + 系统）==="
ldd "$OUT/mpv" | sort
echo ""
ls -la "$OUT/"
echo "ALL_DONE"
