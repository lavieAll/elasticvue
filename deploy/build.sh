#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

NODE_HOME="${NODE_HOME:-/root/work/tools/node-v26.15.0-linux-x64}"
PUBLIC_PATH="${PUBLIC_PATH:-/elastic/}"
BUILD_MODE="${BUILD_MODE:-other}"
OUTPUT_DIR="${OUTPUT_DIR:-$SCRIPT_DIR/build}"
STRIP_SOURCEMAPS="${STRIP_SOURCEMAPS:-0}"
INSTALL_MODE="${INSTALL_MODE:-auto}"
REQUIRED_NODE="${REQUIRED_NODE:-24.22.3}"

log() { printf '[build] %s\n' "$*" >&2; }
die() { printf '[build] 错误: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'USAGE'
用法: deploy/build.sh [选项]

用本机 node 编译 elasticvue web 版本, 并把 dist 打包成可分发的 tar.gz

选项:
  -p, --public-path <path>   访问子路径, 默认 /elastic/
  -m, --build-mode <mode>    VITE_APP_BUILD_MODE, other 或 docker, 默认 other
  -o, --output-dir <dir>     产物目录, 默认 deploy/build
      --node-home <dir>      node 安装目录, 默认 /root/work/tools/node-v26.15.0-linux-x64
      --force-install        强制执行 npm ci
      --skip-install         跳过依赖安装, 直接编译
      --strip-sourcemaps     打包前删除 *.map 文件
  -h, --help                 显示帮助

环境变量: NODE_HOME PUBLIC_PATH BUILD_MODE OUTPUT_DIR STRIP_SOURCEMAPS INSTALL_MODE

示例:
  deploy/build.sh
  deploy/build.sh --public-path /elastic/
  STRIP_SOURCEMAPS=1 deploy/build.sh --output-dir /data/elasticvue-build
  deploy/build.sh --node-home /usr/local/node
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    -p|--public-path) PUBLIC_PATH="$2"; shift 2 ;;
    -m|--build-mode) BUILD_MODE="$2"; shift 2 ;;
    -o|--output-dir) OUTPUT_DIR="$2"; shift 2 ;;
    --node-home) NODE_HOME="$2"; shift 2 ;;
    --force-install) INSTALL_MODE=force; shift ;;
    --skip-install) INSTALL_MODE=skip; shift ;;
    --strip-sourcemaps) STRIP_SOURCEMAPS=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数: $1 (使用 --help 查看用法)" ;;
  esac
done

[ "${PUBLIC_PATH:0:1}" = "/" ] || PUBLIC_PATH="/$PUBLIC_PATH"
[ "${PUBLIC_PATH: -1}" = "/" ] || PUBLIC_PATH="$PUBLIC_PATH/"
[ "$BUILD_MODE" = "other" ] || [ "$BUILD_MODE" = "docker" ] || die "build-mode 只能是 other 或 docker"

case "$BUILD_MODE" in
  docker) log "警告: docker 模式会请求 /api/default_clusters.json (绝对路径), 部署在子路径下需自行提供该文件" ;;
esac

export PATH="$NODE_HOME/bin:$PATH"
command -v node >/dev/null 2>&1 || die "未找到 node, 请检查 NODE_HOME=$NODE_HOME"
command -v npm >/dev/null 2>&1 || die "未找到 npm, 请检查 NODE_HOME=$NODE_HOME"

NODE_VERSION="$(node -p 'process.versions.node')"
if [ "$(printf '%s\n%s\n' "$REQUIRED_NODE" "$NODE_VERSION" | sort -V | head -n 1)" != "$REQUIRED_NODE" ]; then
  die "node 版本过低: $NODE_VERSION, 需要 >= $REQUIRED_NODE"
fi

VERSION="$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "$REPO_ROOT/package.json" | head -n 1)"
[ -n "$VERSION" ] || die "无法从 package.json 读取版本号"
COMMIT="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
BUILT_AT="$(date '+%Y-%m-%dT%H:%M:%S%z')"
STAMP="$(date '+%Y%m%d-%H%M%S')"
ARTIFACT="elasticvue-web-${VERSION}-${STAMP}.tar.gz"

NEED_INSTALL=0
if [ "$INSTALL_MODE" = "force" ]; then
  NEED_INSTALL=1
elif [ "$INSTALL_MODE" = "skip" ]; then
  NEED_INSTALL=0
elif [ ! -d "$REPO_ROOT/node_modules" ]; then
  NEED_INSTALL=1
elif [ "$REPO_ROOT/package-lock.json" -nt "$REPO_ROOT/node_modules/.package-lock.json" ]; then
  NEED_INSTALL=1
fi

if [ "$NEED_INSTALL" = "1" ]; then
  log "安装依赖 (npm ci)"
  ( cd "$REPO_ROOT" && npm ci --no-audit --no-fund )
else
  log "使用已有 node_modules, 跳过安装 (--force-install 可强制重装)"
fi

log "版本 $VERSION (commit $COMMIT), node $NODE_VERSION"
log "访问路径 $PUBLIC_PATH, build mode $BUILD_MODE"
log "编译"
( cd "$REPO_ROOT" && VITE_APP_BUILD_MODE="$BUILD_MODE" VITE_APP_PUBLIC_PATH="$PUBLIC_PATH" npm run build:prod )

[ -f "$REPO_ROOT/dist/index.html" ] || die "编译失败, 未生成 dist/index.html"

mkdir -p "$OUTPUT_DIR"
DIST_DIR="$OUTPUT_DIR/dist"
rm -rf "$DIST_DIR"
cp -a "$REPO_ROOT/dist" "$DIST_DIR"

if [ "$STRIP_SOURCEMAPS" = "1" ]; then
  log "删除 sourcemap"
  find "$DIST_DIR" -name '*.map' -delete
fi

grep -qF "$PUBLIC_PATH" "$DIST_DIR/index.html" || die "index.html 未包含访问路径 $PUBLIC_PATH, 编译产物的 base 不正确"

printf '{"version":"%s","publicPath":"%s","buildMode":"%s","commit":"%s","builtAt":"%s"}\n' \
  "$VERSION" "$PUBLIC_PATH" "$BUILD_MODE" "$COMMIT" "$BUILT_AT" > "$DIST_DIR/version.json"

log "打包 $ARTIFACT"
rm -f "$OUTPUT_DIR/$ARTIFACT" "$OUTPUT_DIR/$ARTIFACT.sha256"
tar -czf "$OUTPUT_DIR/$ARTIFACT" -C "$OUTPUT_DIR" dist
( cd "$OUTPUT_DIR" && sha256sum "$ARTIFACT" > "$ARTIFACT.sha256" )
cp "$DIST_DIR/version.json" "$OUTPUT_DIR/version.json"

log "完成"
printf '产物: %s\n' "$OUTPUT_DIR/$ARTIFACT"
printf '校验: %s\n' "$OUTPUT_DIR/$ARTIFACT.sha256"
printf '大小: %s\n' "$(du -h "$OUTPUT_DIR/$ARTIFACT" | cut -f1)"
printf '安装: deploy/install.sh --package %s\n' "$OUTPUT_DIR/$ARTIFACT"
