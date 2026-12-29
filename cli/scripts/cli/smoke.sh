#!/bin/sh
set -eu

binary=${ESCTL_BINARY:-$(command -v esctl || true)}
uri=${ESCTL_URI:-http://192.168.23.30:9200}
workdir=$(mktemp -d)
write_tests=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --write)
      write_tests=1
      shift
      ;;
    --uri)
      uri="$2"
      shift 2
      ;;
    --binary)
      binary="$2"
      shift 2
      ;;
    *)
      echo "unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

if [ -z "$binary" ] || [ ! -x "$binary" ]; then
  echo "esctl binary not found, set ESCTL_BINARY" >&2
  exit 2
fi

export XDG_CONFIG_HOME="$workdir/config"
export XDG_STATE_HOME="$workdir/state"
trap 'rm -rf "$workdir"' EXIT

run() {
  echo "== $*"
  "$@"
}

run "$binary" version -o json
run "$binary" config cluster add smoke --uri "$uri" --set-current
run "$binary" config cluster test smoke -o table
run "$binary" health -o json
run "$binary" capabilities -o table
run "$binary" nodes list -o table
run "$binary" nodes roles -o table
run "$binary" indices list --hidden -o table
run "$binary" shards list -o table
run "$binary" tasks list -o table
run "$binary" attention -o table
run "$binary" cluster settings get -o table
run "$binary" cluster pending -o table
run "$binary" templates list -o table
run "$binary" data-streams list -o table
run "$binary" rest GET _cluster/health -o table
run "$binary" doctor -o table
run "$binary" os snapshot -o table
run "$binary" os disk --filesystems -o table
run "$binary" os inventory --from-cluster -o table

if [ "$write_tests" = "1" ]; then
  index=esctl-smoke-$$
  run "$binary" indices create "$index" --shards 1 --replicas 0 -o table
  echo '{"message":"smoke","count":1}' | "$binary" doc put "$index" 1 --file - -o table
  run "$binary" indices refresh "$index" -o table
  run "$binary" search --index "$index" --size 1 -o table
  run "$binary" doc delete-by-query "$index" --query '{"match_all":{}}' --yes -o table
  run "$binary" indices delete "$index" --yes -o table
fi

echo "smoke test finished"
