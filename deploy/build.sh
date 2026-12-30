#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

PUBLIC_PATH="${PUBLIC_PATH:-/elastic/}"
BUILD_MODE="${BUILD_MODE:-other}"
NODE_IMAGE="${NODE_IMAGE:-node:24.22.3-bookworm}"
IMAGE_TAG="${IMAGE_TAG:-elasticvue-web-build:local}"
OUTPUT_DIR="${OUTPUT_DIR:-$SCRIPT_DIR/build}"
STRIP_SOURCEMAPS="${STRIP_SOURCEMAPS:-0}"

log() { printf '[build] %s\n' "$*" >&2; }
die() { printf '[build] 错误: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'USAGE'
用法: deploy/build.sh [选项]

在 docker 中编译 elasticvue web 版本, 并把 dist 打包成可分发的 tar.gz

选项:
  -p, --public-path <path>   访问子路径, 必须以 / 开头和结尾, 默认 /elastic/
  -m, --build-mode <mode>    VITE_APP_BUILD_MODE, other|docker|browser_extension, 默认 other
  -o, --output-dir <dir>     产物目录, 默认 deploy/build
  -i, --image <image>        构建镜像标签, 默认 elasticvue-web-build:local
  -n, --node-image <image>   构建用 node 镜像, 默认 node:24.22.3-bookworm
      --strip-sourcemaps     打包前删除 *.map 文件
  -h, --help                 显示帮助

环境变量: PUBLIC_PATH BUILD_MODE OUTPUT_DIR IMAGE_TAG NODE_IMAGE STRIP_SOURCEMAPS

示例:
  deploy/build.sh
  deploy/build.sh --public-path /elastic/ --build-mode docker
  STRIP_SOURCEMAPS=1 deploy/build.sh --output-dir /data/elasticvue-build
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    -p|--public-path) PUBLIC_PATH="$2"; shift 2 ;;
    -m|--build-mode) BUILD_MODE="$2"; shift 2 ;;
    -o|--output-dir) OUTPUT_DIR="$2"; shift 2 ;;
    -i|--image) IMAGE_TAG="$2"; shift 2 ;;
    -n|--node-image) NODE_IMAGE="$2"; shift 2 ;;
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

command -v docker >/dev/null 2>&1 || die "未找到 docker, 编译必须在 docker 中完成"
docker info >/dev/null 2>&1 || die "docker daemon 不可用"

VERSION="$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "$REPO_ROOT/package.json" | head -n 1)"
[ -n "$VERSION" ] || die "无法从 package.json 读取版本号"
COMMIT="$(git -C "$REPO_ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
BUILT_AT="$(date '+%Y-%m-%dT%H:%M:%S%z')"
STAMP="$(date '+%Y%m%d-%H%M%S')"
ARTIFACT="elasticvue-web-${VERSION}-${STAMP}.tar.gz"

log "版本 $VERSION (commit $COMMIT)"
log "访问路径 $PUBLIC_PATH, build mode $BUILD_MODE"
log "编译镜像 $NODE_IMAGE -> $IMAGE_TAG"

docker build \
  -f "$SCRIPT_DIR/Dockerfile_build" \
  --build-arg NODE_IMAGE="$NODE_IMAGE" \
  --build-arg PUBLIC_PATH="$PUBLIC_PATH" \
  --build-arg BUILD_MODE="$BUILD_MODE" \
  -t "$IMAGE_TAG" \
  "$REPO_ROOT"

mkdir -p "$OUTPUT_DIR"
DIST_DIR="$OUTPUT_DIR/dist"
rm -rf "$DIST_DIR"

CID="$(docker create "$IMAGE_TAG")"
cleanup() {
  [ -n "${CID:-}" ] && docker rm -f "$CID" >/dev/null 2>&1 || true
}
trap cleanup EXIT

log "导出 dist 到 $DIST_DIR"
docker cp "$CID:/app/dist" "$OUTPUT_DIR/"
docker rm -f "$CID" >/dev/null
CID=""

[ -f "$DIST_DIR/index.html" ] || die "导出失败, 未找到 index.html"

if [ "$STRIP_SOURCEMAPS" = "1" ]; then
  log "删除 sourcemap"
  find "$DIST_DIR" -name '*.map' -delete
fi

grep -qF "$PUBLIC_PATH" "$DIST_DIR/index.html" || die "index.html 未包含访问路径 $PUBLIC_PATH, 编译产物的 base 不正确"

printf '{"version":"%s","publicPath":"%s","buildMode":"%s","commit":"%s","builtAt":"%s"}\n' \
  "$VERSION" "$PUBLIC_PATH" "$BUILD_MODE" "$COMMIT" "$BUILT_AT" > "$DIST_DIR/version.json"

log "打包 $ARTIFACT"
tar -czf "$OUTPUT_DIR/$ARTIFACT" -C "$OUTPUT_DIR" dist
( cd "$OUTPUT_DIR" && sha256sum "$ARTIFACT" > "$ARTIFACT.sha256" )
cp "$DIST_DIR/version.json" "$OUTPUT_DIR/version.json"

log "完成"
printf '产物: %s\n' "$OUTPUT_DIR/$ARTIFACT"
printf '校验: %s\n' "$OUTPUT_DIR/$ARTIFACT.sha256"
printf '大小: %s\n' "$(du -h "$OUTPUT_DIR/$ARTIFACT" | cut -f1)"
printf '安装: deploy/install.sh --package %s\n' "$OUTPUT_DIR/$ARTIFACT"
