#!/bin/bash
# AGENTS.md 上下文预算门（始终注入，每次会话固定成本）
# 超线=先把易变状态移到 docs/当前任务焦点.md、细节移到 .claude/skills/ 或 docs/31
set -e
ROOT=$(git rev-parse --show-toplevel)
LIMIT=${AGENTS_MD_LIMIT:-18432}  # 18 KiB
SIZE=$(wc -c < "$ROOT/AGENTS.md")
if [ "$SIZE" -gt "$LIMIT" ]; then
    echo "✗ AGENTS.md 超上下文预算: ${SIZE}B > ${LIMIT}B"
    echo "  迁移建议："
    echo "  · 版本/主线/进行中/已收官索引/观察项 → docs/当前任务焦点.md"
    echo "  · 流程细节/方法论全文 → .claude/skills/ 或 docs/31"
    echo "  · 事故过程叙事 → docs/31（本文件只留一句结论）"
    exit 1
fi
echo "✓ AGENTS.md ${SIZE}B ≤ ${LIMIT}B（预算门）"
