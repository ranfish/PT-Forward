ARG TARGETPLATFORM

FROM node:24-alpine AS frontend
# §59.167 容器日志默认 error 级（仅错误+首次密码直打印——info 级刷屏用户定案治理；
# 需要详细日志：docker run -e PTF_LOG_LEVEL=info）
ENV PTF_LOG_LEVEL=error \
    PTF_DATABASE_LOGLEVEL=error

WORKDIR /build/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/ .
RUN npm run build

FROM golang:1.25-bookworm AS builder
RUN apt-get update && apt-get install -y --no-install-recommends git gcc libc6-dev && rm -rf /var/lib/apt/lists/*
# §59.167 容器日志默认 error 级（仅错误+首次密码直打印——info 级刷屏用户定案治理；
# 需要详细日志：docker run -e PTF_LOG_LEVEL=info）
ENV PTF_LOG_LEVEL=error \
    PTF_DATABASE_LOGLEVEL=error

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
ARG CACHEBUST=1
COPY . .
COPY --from=frontend /build/web/dist frontend/dist
ARG VERSION=dev
RUN CGO_ENABLED=1 go build -ldflags="-s -w -X main.version=${VERSION}" -o /pt-forward ./cmd/pt-forward
# §59.759 刀C: tools-manifest 在 builder 内生成（常量单源——与二进制
# 同一编译环境；最终层 COPY + release workflow 提取上传为 asset）
RUN go run ./cmd/gen-manifest > /tools-manifest.json

FROM debian:trixie-slim
# §56.27: 先装基础工具（trixie-slim 不含 wget）
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates wget && \
    rm -rf /var/lib/apt/lists/*
# §59.756: mediainfo apt 出清——bookworm 借源段整段拆除（借源唯一理由是 trixie
# 无 mediainfo 包；v25.04 正是青蛙 211861 案 AV1 T.35 盲区根因）；自编译 v26.12
# 静态件随 §59.628 四件套 COPY（bin/amd64/mediainfo）。其余包纯 trixie 安装。
# §59.756 附十: 字体精简 A+楷体增强——删 NotoSerifCJK×2（零消费实证·-51.3MB）
# + fonts-arphic-ukai（楷体系字幕 fallback 命中 AR PL UKai CN·+16.8MB·净-34.5MB）。
# 断言均为内容级：noto 目录恰好 2 文件+无 serif 字样（防残留/改名/新增三种回涨
# 形态——包正常新增非 Serif 文件时此白名单也会红：人工确认非 Serif 后放宽计数
# ——显性误报优于静默漏报）；conf.d 无任何 arphic 规则（防 65 规则改名回涨=
# generic 链全污染）。断言炸=build 红而非静默。
# §59.628: apt 出清——−ffmpeg（93MB 闭包·mpv 已静态链自编 FFmpeg 9.1）
# −libplacebo349（自编静态）−chromium/chromium-sandbox（777MB·§59.338 拆线
# 后零成功零启用）；+libbluray2（原靠 ffmpeg 传递·mpv bd:// 刚需）
RUN apt-get update && \
    apt-get install -y --no-install-recommends --no-install-suggests \
        tzdata \
        fonts-noto-cjk \
        fonts-arphic-ukai \
        libass9 libfontconfig1 libharfbuzz0b libfribidi0 \
        libzimg2 libjpeg62-turbo \
        libbluray2 libstdc++6 libdav1d7 \
        tini \
    && rm -f /usr/share/fonts/opentype/noto/NotoSerifCJK-*.ttc \
    && [ "$(ls /usr/share/fonts/opentype/noto/ | wc -l)" -eq 2 ] \
    && [ -z "$(ls /usr/share/fonts/opentype/noto/ | grep -i serif)" ] \
    && rm -f /etc/fonts/conf.d/*arphic*.conf \
    && [ -z "$(ls /etc/fonts/conf.d/ 2>/dev/null | grep -iE 'arphic|ukai')" ] \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd -r pt-forward && useradd -r -g pt-forward pt-forward
# §59.756 附十: 楷体精确 alias——仅楷体系 Fontname 命中 ukai（Debian 65 规则
# 全链污染已删：generic sans-serif/serif/monospace 恒走 NotoSansCJK 维持现状）
COPY docker/fontconfig-local.conf /etc/fonts/local.conf

COPY --from=builder /pt-forward /usr/local/bin/pt-forward
COPY --from=builder /tools-manifest.json /tools-manifest.json
# §59.756: 四自编译静态二进制（§59.628 三件套 + MediaInfo v26.12——识别层
# 全开+I/O/输出层宏排除·深锚 AV1 T.35 ST 2094·确定性重建 build-tools-compile.sh）
COPY bin/amd64/mpv bin/amd64/ffmpeg bin/amd64/ffprobe bin/amd64/mediainfo bin/amd64/oxipng /usr/local/bin/
RUN chmod 755 /usr/local/bin/pt-forward /usr/local/bin/mpv /usr/local/bin/ffmpeg /usr/local/bin/ffprobe /usr/local/bin/mediainfo /usr/local/bin/oxipng
# §59.336 附四: tini 作 PID 1——reap 子进程僵尸（chromium 已随 §59.628 出清，
# tini 保留作通用 PID1 兜底 reaper）
ENTRYPOINT ["/usr/bin/tini", "--"]

# §59.167 容器日志默认 error 级（仅错误+首次密码直打印——info 级刷屏用户定案治理；
# 需要详细日志：docker run -e PTF_LOG_LEVEL=info）
ENV PTF_LOG_LEVEL=error \
    PTF_DATABASE_LOGLEVEL=error

WORKDIR /
EXPOSE 8765
VOLUME /data
VOLUME /config
VOLUME /logs
HEALTHCHECK --interval=30s --timeout=3s --retries=3 CMD wget -qO- http://localhost:8765/healthz || exit 1
# §59.336 附四修订: 原此处 ENTRYPOINT 覆盖了上方 tini（Docker 多 ENTRYPOINT
# 后者生效——243 重建后 PID 1 仍 pt-forward 实证）；pt-forward 移入 CMD 由
# tini 拉起。
CMD ["/usr/local/bin/pt-forward", "--config", "/config/config.yaml"]
