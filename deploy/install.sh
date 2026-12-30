#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

WEB_ROOT="${WEB_ROOT:-/usr/share/nginx/html}"
APP_PATH="${APP_PATH:-elastic}"
OWNER="${OWNER:-}"
NGINX_CONF="${NGINX_CONF:-$SCRIPT_DIR/nginx/elasticvue.conf}"
NGINX_SNIPPET_DIR="${NGINX_SNIPPET_DIR:-/etc/nginx/snippets}"
PACKAGE="${PACKAGE:-}"
DIST_DIR="${DIST_DIR:-}"
KEEP_BACKUPS="${KEEP_BACKUPS:-3}"
WITH_NGINX="${WITH_NGINX:-1}"
WITH_BACKUP="${WITH_BACKUP:-1}"
RELOAD_NGINX="${RELOAD_NGINX:-0}"

log() { printf '[install] %s\n' "$*" >&2; }
die() { printf '[install] 错误: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'USAGE'
用法: deploy/install.sh --package <tar.gz> [选项]
      deploy/install.sh --dist <dir> [选项]

把 elasticvue 前端静态文件安装到已有 nginx 的站点目录, 供 80 端口按路径访问

选项:
      --package <file>        build.sh 生成的 tar.gz
      --dist <dir>            已经编译好的 dist 目录 (直接拷贝)
      --web-root <dir>        nginx 站点根目录, 默认 /usr/share/nginx/html
      --app-path <path>       访问路径, 默认 elastic, 即 /elastic/
      --owner <user:group>    安装后的属主, 默认沿用 site 目录当前的属主
      --nginx-conf <file>     nginx location 片段模板, 默认 deploy/nginx/elasticvue.conf
      --snippet-dir <dir>     片段安装目录, 默认 /etc/nginx/snippets
      --keep-backups <n>      保留的历史版本数量, 默认 3, 0 表示不保留
      --no-nginx              不安装 nginx 片段
      --no-backup             不保留上一版本
      --reload                安装后执行 nginx -t 并 reload
  -h, --help                  显示帮助

环境变量: WEB_ROOT APP_PATH OWNER NGINX_SNIPPET_DIR KEEP_BACKUPS WITH_NGINX WITH_BACKUP RELOAD_NGINX

示例:
  sudo deploy/install.sh --package deploy/build/elasticvue-web-2.0.2-20260101-120000.tar.gz
  sudo deploy/install.sh --package app.tar.gz --app-path es --owner www-data:www-data --reload
USAGE
}

while [ $# -gt 0 ]; do
  case "$1" in
    --package) PACKAGE="$2"; shift 2 ;;
    --dist) DIST_DIR="$2"; shift 2 ;;
    --web-root) WEB_ROOT="$2"; shift 2 ;;
    --app-path) APP_PATH="$2"; shift 2 ;;
    --owner) OWNER="$2"; shift 2 ;;
    --nginx-conf) NGINX_CONF="$2"; shift 2 ;;
    --snippet-dir) NGINX_SNIPPET_DIR="$2"; shift 2 ;;
    --keep-backups) KEEP_BACKUPS="$2"; shift 2 ;;
    --no-nginx) WITH_NGINX=0; shift ;;
    --no-backup) WITH_BACKUP=0; shift ;;
    --reload) RELOAD_NGINX=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数: $1 (使用 --help 查看用法)" ;;
  esac
done

[ -n "$PACKAGE" ] || [ -n "$DIST_DIR" ] || die "必须提供 --package 或 --dist"

SUDO=()
if [ "$(id -u)" -ne 0 ]; then
  command -v sudo >/dev/null 2>&1 || die "需要 root 权限, 或者安装 sudo"
  SUDO=(sudo)
fi

APP_PATH="${APP_PATH#/}"
APP_PATH="${APP_PATH%/}"
[ -n "$APP_PATH" ] || die "app-path 不能为空"
APP_URI="/$APP_PATH"
TARGET="$WEB_ROOT/$APP_PATH"
STAGE="$WEB_ROOT/.$APP_PATH.incoming.$$"
STAMP="$(date '+%Y%m%d-%H%M%S')"
BACKUP="$WEB_ROOT/.$APP_PATH.bak.$STAMP"

WORK_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "$WORK_DIR"
  "${SUDO[@]}" rm -rf "$STAGE" >/dev/null 2>&1 || true
}
trap cleanup EXIT

SOURCE=""
if [ -n "$PACKAGE" ]; then
  [ -f "$PACKAGE" ] || die "找不到安装包: $PACKAGE"
  if [ -f "$PACKAGE.sha256" ]; then
    log "校验安装包"
    ( cd "$(dirname "$PACKAGE")" && sha256sum -c "$(basename "$PACKAGE").sha256" >/dev/null ) || die "sha256 校验失败"
  fi
  log "解包 $(basename "$PACKAGE")"
  tar -xzf "$PACKAGE" -C "$WORK_DIR"
  if [ -d "$WORK_DIR/dist" ]; then
    SOURCE="$WORK_DIR/dist"
  else
    SOURCE="$WORK_DIR"
  fi
else
  [ -d "$DIST_DIR" ] || die "找不到 dist 目录: $DIST_DIR"
  SOURCE="$DIST_DIR"
fi

[ -f "$SOURCE/index.html" ] || die "$SOURCE 中缺少 index.html, 不是一个有效的 elasticvue 构建产物"

log "安装 $APP_URI/ -> $TARGET"
"${SUDO[@]}" mkdir -p "$WEB_ROOT" "$STAGE"
"${SUDO[@]}" cp -a "$SOURCE/." "$STAGE/"
"${SUDO[@]}" find "$STAGE" -type d -exec chmod 755 {} +
"${SUDO[@]}" find "$STAGE" -type f -exec chmod 644 {} +

if [ -z "$OWNER" ]; then
  OWNER="$(stat -c '%U:%G' "$WEB_ROOT" 2>/dev/null || echo root:root)"
fi
log "属主 $OWNER"
"${SUDO[@]}" chown -R "$OWNER" "$STAGE"

if [ -d "$TARGET" ]; then
  if [ "$WITH_BACKUP" = "1" ]; then
    log "备份上一版本到 $BACKUP"
    "${SUDO[@]}" mv "$TARGET" "$BACKUP"
  else
    log "删除上一版本"
    "${SUDO[@]}" rm -rf "$TARGET"
  fi
fi
"${SUDO[@]}" mv "$STAGE" "$TARGET"

OLD_BACKUPS=()
while IFS= read -r old; do
  OLD_BACKUPS+=("$old")
done < <(ls -1dt "$WEB_ROOT/.$APP_PATH.bak."* 2>/dev/null || true)

if [ "${#OLD_BACKUPS[@]}" -gt "$KEEP_BACKUPS" ]; then
  for old in "${OLD_BACKUPS[@]:$KEEP_BACKUPS}"; do
    log "清理旧备份 $old"
    "${SUDO[@]}" rm -rf "$old"
  done
fi

SNIPPET_PATH=""
if [ "$WITH_NGINX" = "1" ]; then
  [ -f "$NGINX_CONF" ] || die "找不到 nginx 片段模板: $NGINX_CONF"
  SNIPPET_PATH="$NGINX_SNIPPET_DIR/elasticvue.conf"
  log "生成 nginx 片段 $SNIPPET_PATH"
  sed -e "s|__WEB_ROOT__|$WEB_ROOT|g" -e "s|__APP_URI__|$APP_URI|g" "$NGINX_CONF" > "$WORK_DIR/elasticvue.conf"
  "${SUDO[@]}" mkdir -p "$NGINX_SNIPPET_DIR"
  "${SUDO[@]}" install -m 644 "$WORK_DIR/elasticvue.conf" "$SNIPPET_PATH"
fi

INCLUDED=0
if [ -n "$SNIPPET_PATH" ] && command -v grep >/dev/null 2>&1; then
  if grep -rqs "elasticvue.conf" /etc/nginx 2>/dev/null; then
    INCLUDED=1
  fi
fi

if [ "$RELOAD_NGINX" = "1" ]; then
  if command -v nginx >/dev/null 2>&1; then
    log "检查 nginx 配置"
    "${SUDO[@]}" nginx -t || die "nginx -t 未通过, 未执行 reload"
    log "reload nginx"
    if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet nginx; then
      "${SUDO[@]}" systemctl reload nginx || log "警告: systemctl reload nginx 失败, 请手动 reload"
    else
      "${SUDO[@]}" nginx -s reload || log "警告: nginx -s reload 失败, 请手动 reload"
    fi
  else
    log "未找到 nginx 命令, 跳过 reload"
  fi
fi

VERSION="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' "$TARGET/version.json" 2>/dev/null | head -n 1 || true)"
BUILT_PUBLIC_PATH="$(sed -n 's/.*"publicPath":"\([^"]*\)".*/\1/p' "$TARGET/version.json" 2>/dev/null | head -n 1 || true)"
if [ -n "$BUILT_PUBLIC_PATH" ] && [ "$BUILT_PUBLIC_PATH" != "$APP_URI/" ]; then
  log "警告: 构建时 publicPath 为 $BUILT_PUBLIC_PATH, 安装路径为 $APP_URI/, 页面会白屏"
  log "警告: 请用 deploy/build.sh --public-path $APP_URI/ 重新编译后再安装"
fi
log "安装完成"
printf '\n'
printf '  版本:     %s\n' "${VERSION:-unknown}"
printf '  目录:     %s\n' "$TARGET"
printf '  访问路径: %s/\n' "$APP_URI"
if [ "$WITH_BACKUP" = "1" ] && [ -d "$BACKUP" ]; then
  printf '  备份:     %s\n' "$BACKUP"
fi
printf '\n'

if [ -n "$SNIPPET_PATH" ]; then
  printf 'nginx 片段: %s\n' "$SNIPPET_PATH"
  if [ "$INCLUDED" = "1" ]; then
    printf '已检测到 /etc/nginx 中 include 了该片段, 修改只需 reload: nginx -t && systemctl reload nginx\n'
  else
    printf '请在 80 端口的 server { ... } 中加入下面一行 (只加一次):\n'
    printf '\n    include %s;\n\n' "$SNIPPET_PATH"
    printf '然后执行: nginx -t && systemctl reload nginx\n'
  fi
fi

printf '\n'
printf '验证: curl -I http://<服务器IP>%s/\n' "$APP_URI"
printf 'Elasticsearch 侧需允许浏览器来源 (CORS):\n'
printf '  http.cors.enabled: true\n'
printf '  http.cors.allow-origin: "http://<服务器IP>"\n'
printf '  http.cors.allow-headers: X-Requested-With,Content-Type,Content-Length,Authorization\n'
