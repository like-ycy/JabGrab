#!/usr/bin/env bash
# 主程序和独立组件共用的 CI 入口。更新目录以 fetch-dlre.sh 的 Git 对象标识
# 下载器版本，运行机工具的兼容处理留在这里，不改动已发布组件的来源。
set -euo pipefail

if [[ ${1:-} == win-x64 ]] && ! command -v unzip >/dev/null 2>&1; then
    # Git Bash 的 tar 可能是不能解 ZIP 的 GNU tar，明确使用 Windows 自带的 bsdtar。
    case "$OSTYPE" in
        msys*|cygwin*) zip_tar="$(cygpath -S)/tar.exe" ;;
        *) zip_tar=bsdtar ;;
    esac
    echo "未找到 unzip，使用 $zip_tar 解压已校验的 Windows 下载器"
    unzip() {
        # 只适配下载脚本在空的临时目录中使用的这一种调用。
        if [[ $# != 5 || $1 != -o || $2 != -q || $4 != -d ]]; then
            echo "不支持的 unzip 参数，请检查 fetch-dlre.sh 的解压步骤" >&2
            return 2
        fi
        "$zip_tar" -xf "$3" -C "$5"
    }
fi

# shellcheck source=tools/fetch-dlre.sh
source "$(dirname "${BASH_SOURCE[0]}")/fetch-dlre.sh"
