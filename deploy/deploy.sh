#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

DEPLOY_HOST="${DEPLOY_HOST:-}"
DEPLOY_USER="${DEPLOY_USER:-root}"
DEPLOY_PORT="${DEPLOY_PORT:-22}"
DEPLOY_IDENTITY="${DEPLOY_IDENTITY:-}"
REMOTE_TMP_ROOT="${REMOTE_TMP_ROOT:-/tmp}"

PUBLIC_PATH="${PUBLIC_PATH:-/elastic/}"
BUILD_MODE="${BUILD_MODE:-other}"
OUTPUT_DIR="${OUTPUT_DIR:-$SCRIPT_DIR/build}"
NODE_HOME="${NODE_HOME:-}"
WEB_ROOT="${WEB_ROOT:-/usr/share/nginx/html}"
APP_PATH="${APP_PATH:-elastic}"
OWNER="${OWNER:-}"
KEEP_BACKUPS="${KEEP_BACKUPS:-3}"
PACKAGE="${PACKAGE:-}"
SKIP_BUILD="${SKIP_BUILD:-0}"
APP_PATH_SET=0
WITH_NGINX="${WITH_NGINX:-1}"
WITH_BACKUP="${WITH_BACKUP:-1}"
RELOAD_NGINX="${RELOAD_NGINX:-0}"
KEEP_REMOTE="${KEEP_REMOTE:-0}"

log() { printf '[deploy] %s\n' "$*" >&2; }
die() { printf '[deploy] 错误: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'USAGE'
用法: deploy/deploy.sh --host <server> [选项]

在本地用 node 编译打包, 上传到服务器并调用 install.sh 完成安装

必需:
  -H, --host <ip|host>        目标服务器

连接:
  -u, --user <user>           ssh 用户, 默认 root, 需要 root 或无密码 sudo
  -P, --port <port>           ssh 端口, 默认 22
  -k, --identity <file>       ssh 私钥
      --remote-dir <dir>      远端临时目录, 默认 /tmp

构建:
  -p, --public-path <path>    访问子路径, 默认 /elastic/
  -m, --build-mode <mode>     other 或 docker, 默认 other
  -o, --output-dir <dir>      本地产物目录, 默认 deploy/build
      --node-home <dir>       node 安装目录, 默认 /root/work/tools/node-v26.15.0-linux-x64
      --package <file>        跳过编译, 直接上传指定的 tar.gz
      --skip-build            跳过编译, 上传产物目录中最新的 tar.gz

安装:
  -w, --web-root <dir>        nginx 站点根目录, 默认 /usr/share/nginx/html
  -a, --app-path <path>       访问路径, 默认 elastic, 即 /elastic/
      --owner <user:group>    安装后的属主, 默认沿用站点目录属主
      --keep-backups <n>      保留的历史版本数量, 默认 3
      --no-nginx              不安装 nginx 片段
      --no-backup             不保留上一版本
      --reload                安装后 nginx -t 并 reload
      --keep-remote           保留远端临时文件
  -h, --help                  显示帮助

环境变量: DEPLOY_HOST DEPLOY_USER DEPLOY_PORT DEPLOY_IDENTITY PUBLIC_PATH BUILD_MODE
          OUTPUT_DIR NODE_HOME WEB_ROOT APP_PATH OWNER KEEP_BACKUPS WITH_NGINX WITH_BACKUP RELOAD_NGINX

示例:
  deploy/deploy.sh --host 192.168.23.30
  deploy/deploy.sh --host 192.168.23.30 -u ops -k ~/.ssh/id_ed25519 --reload
  deploy.sh --host 192.168.23.30 --package deploy/build/elasticvue-web-2.0.2-20260101-120000.tar.gz
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    -H|--host) DEPLOY_HOST="$2"; shift 2 ;;
    -u|--user) DEPLOY_USER="$2"; shift 2 ;;
    -P|--port) DEPLOY_PORT="$2"; shift 2 ;;
    -k|--identity) DEPLOY_IDENTITY="$2"; shift 2 ;;
    --remote-dir) REMOTE_TMP_ROOT="$2"; shift 2 ;;
    -p|--public-path) PUBLIC_PATH="$2"; shift 2 ;;
    -m|--build-mode) BUILD_MODE="$2"; shift 2 ;;
    -o|--output-dir) OUTPUT_DIR="$2"; shift 2 ;;
    --node-home) NODE_HOME="$2"; shift 2 ;;
    --package) PACKAGE="$2"; shift 2 ;;
    --skip-build) SKIP_BUILD=1; shift ;;
    -w|--web-root) WEB_ROOT="$2"; shift 2 ;;
    -a|--app-path) APP_PATH="$2"; APP_PATH_SET=1; shift 2 ;;
    --owner) OWNER="$2"; shift 2 ;;
    --keep-backups) KEEP_BACKUPS="$2"; shift 2 ;;
    --no-nginx) WITH_NGINX=0; shift ;;
    --no-backup) WITH_BACKUP=0; shift ;;
    --reload) RELOAD_NGINX=1; shift ;;
    --keep-remote) KEEP_REMOTE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数: $1 (使用 --help 查看用法)" ;;
  esac
done

[ -n "$DEPLOY_HOST" ] || die "必须指定 --host"
command -v ssh >/dev/null 2>&1 || die "未找到 ssh"
command -v scp >/dev/null 2>&1 || die "未找到 scp"

if [ "$APP_PATH_SET" = "0" ]; then
  DERIVED_PATH="${PUBLIC_PATH#/}"
  DERIVED_PATH="${DERIVED_PATH%/}"
  [ -n "$DERIVED_PATH" ] || die "public-path 必须是子路径, 例如 /elastic/"
  APP_PATH="$DERIVED_PATH"
fi

SSH_TARGET="$DEPLOY_USER@$DEPLOY_HOST"
SSH_OPTS=(-p "$DEPLOY_PORT")
SCP_OPTS=(-P "$DEPLOY_PORT")
if [ -n "$DEPLOY_IDENTITY" ]; then
  SSH_OPTS+=(-i "$DEPLOY_IDENTITY")
  SCP_OPTS+=(-i "$DEPLOY_IDENTITY")
fi

if [ -n "$PACKAGE" ]; then
  [ -f "$PACKAGE" ] || die "找不到安装包: $PACKAGE"
elif [ "$SKIP_BUILD" = "1" ]; then
  PACKAGE="$(ls -1t "$OUTPUT_DIR"/elasticvue-web-*.tar.gz 2>/dev/null | head -n 1 || true)"
  [ -n "$PACKAGE" ] || die "产物目录中没有 tar.gz: $OUTPUT_DIR"
else
  log "开始编译"
  BUILD_ENV=(PUBLIC_PATH="$PUBLIC_PATH" BUILD_MODE="$BUILD_MODE" OUTPUT_DIR="$OUTPUT_DIR")
  if [ -n "$NODE_HOME" ]; then
    BUILD_ENV+=(NODE_HOME="$NODE_HOME")
  fi
  env "${BUILD_ENV[@]}" "$SCRIPT_DIR/build.sh"
  PACKAGE="$(ls -1t "$OUTPUT_DIR"/elasticvue-web-*.tar.gz | head -n 1 || true)"
  [ -n "$PACKAGE" ] || die "编译完成但没有找到 tar.gz: $OUTPUT_DIR"
fi

PACKAGE="$(cd "$(dirname "$PACKAGE")" && pwd)/$(basename "$PACKAGE")"
ARTIFACT="$(basename "$PACKAGE")"
STAMP="$(date '+%Y%m%d-%H%M%S')"
REMOTE_DIR="$REMOTE_TMP_ROOT/elasticvue-deploy-$STAMP"

log "上传到 $SSH_TARGET:$REMOTE_DIR"
ssh "${SSH_OPTS[@]}" "$SSH_TARGET" "mkdir -p '$REMOTE_DIR'"

UPLOAD=("$PACKAGE" "$SCRIPT_DIR/install.sh")
if [ -f "$PACKAGE.sha256" ]; then
  UPLOAD+=("$PACKAGE.sha256")
fi
if [ "$WITH_NGINX" = "1" ]; then
  UPLOAD+=("$SCRIPT_DIR/nginx/elasticvue.conf")
fi
scp "${SCP_OPTS[@]}" "${UPLOAD[@]}" "$SSH_TARGET:$REMOTE_DIR/"

REMOTE_ARGS=(--package "$REMOTE_DIR/$ARTIFACT" --web-root "$WEB_ROOT" --app-path "$APP_PATH" --keep-backups "$KEEP_BACKUPS")
if [ -n "$OWNER" ]; then
  REMOTE_ARGS+=(--owner "$OWNER")
fi
if [ "$WITH_NGINX" = "1" ]; then
  REMOTE_ARGS+=(--nginx-conf "$REMOTE_DIR/elasticvue.conf")
else
  REMOTE_ARGS+=(--no-nginx)
fi
if [ "$WITH_BACKUP" = "0" ]; then
  REMOTE_ARGS+=(--no-backup)
fi
if [ "$RELOAD_NGINX" = "1" ]; then
  REMOTE_ARGS+=(--reload)
fi

REMOTE_CMD="bash '$REMOTE_DIR/install.sh'"
for arg in "${REMOTE_ARGS[@]}"; do
  REMOTE_CMD+=" $(printf '%q' "$arg")"
done

log "远端安装"
ssh "${SSH_OPTS[@]}" "$SSH_TARGET" "$REMOTE_CMD"

if [ "$KEEP_REMOTE" = "0" ]; then
  log "清理远端临时目录"
  ssh "${SSH_OPTS[@]}" "$SSH_TARGET" "rm -rf '$REMOTE_DIR'" || true
fi

log "部署完成: http://$DEPLOY_HOST/${APP_PATH#/}/"
