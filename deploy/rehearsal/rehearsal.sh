#!/usr/bin/env bash
# Return test for the KaiCorp CD: previous release -> exact candidate -> previous release,
# over one synthetic SQLite database and one writer at a time, on the runner's native arch.
#
#   rehearsal.sh PRIOR_REF PRIOR_SOURCE CANDIDATE_REF|LOCAL_IMAGE_ID CANDIDATE_SOURCE
#
# PRIOR_REF must already be resolved and signature-verified by scripts/rollback-baseline.py.
# The candidate must declare it in io.kaicorp.tabup.rollback-image: that label is what the
# host compares with the running image before it deploys anything by itself.
set -euo pipefail
umask 077
die(){ echo "TABUP_PAIR_FAIL $*" >&2; exit 2; }
# Hard stop outside GitHub's disposable runners and before any Docker write.
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted &&
   ${GITHUB_REPOSITORY,,} == ulzuhan/tabup && $(uname -s) == Linux &&
   -n ${RUNNER_TEMP:-} && -z ${DOCKER_HOST:-} && -z ${DOCKER_CONTEXT:-} &&
   $(docker context show) == default ]] || die "requires a GitHub-hosted runner of Ulzuhan/tabup"
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) die "unsupported runner architecture" ;;
esac
platform=linux/$arch
[[ $# == 4 && $1 =~ ^ghcr\.io/ulzuhan/tabup@sha256:[0-9a-f]{64}$ && $2 =~ ^[0-9a-f]{40}$ &&
   ( $3 =~ ^ghcr\.io/ulzuhan/tabup@sha256:[0-9a-f]{64}$ || $3 =~ ^sha256:[0-9a-f]{64}$ ) &&
   $4 =~ ^[0-9a-f]{40}$ ]] ||
  die "usage: rehearsal.sh PRIOR_REF PRIOR_SOURCE CANDIDATE_REF|LOCAL_IMAGE_ID CANDIDATE_SOURCE"
prior_ref=$1 prior_source=$2 cand_ref=$3 cand_source=$4
unset GH_TOKEN GITHUB_TOKEN
# The fixture runs in a throwaway Node container that only shares the tested container's
# loopback: since 0.8.0 the TabUp image is a Go binary with no node inside, and the previous
# release is a Node image. Pinned by digest, like everything else this test trusts.
HELPER=node:24-alpine@sha256:da569d43a16b0fb87cfd57abdbf55e8bf7175a19683ebca4328bbddb68061a4c
docker pull --quiet --platform "$platform" "$HELPER" >/dev/null
docker pull --quiet --platform "$platform" "$prior_ref" >/dev/null
[[ $cand_ref == sha256:* ]] || docker pull --quiet --platform "$platform" "$cand_ref" >/dev/null
label(){ docker image inspect "$1" --format "{{index .Config.Labels \"$2\"}}"; }
[[ $(docker image inspect "$prior_ref" --format '{{.Os}}/{{.Architecture}}') == "$platform" &&
   $(label "$prior_ref" org.opencontainers.image.revision) == "$prior_source" ]] || die "previous $platform source mismatch"
[[ $(docker image inspect "$cand_ref" --format '{{.Os}}/{{.Architecture}}') == "$platform" &&
   $(label "$cand_ref" org.opencontainers.image.revision) == "$cand_source" ]] || die "candidate $platform source mismatch"
[[ $(label "$cand_ref" io.kaicorp.tabup.rollback-image) == "$prior_ref" ]] ||
  die "candidate does not declare this previous release as its rollback image"
prior_id=$(docker image inspect "$prior_ref" --format '{{.Id}}')
cand_id=$(docker image inspect "$cand_ref" --format '{{.Id}}')
[[ $cand_id =~ ^sha256:[0-9a-f]{64}$ && $cand_id != "$prior_id" ]] || die "expected a distinct candidate"

here=$(cd "$(dirname "$0")" && pwd -P)
root=$(mktemp -d "$RUNNER_TEMP/tabup-pair.XXXXXXXX")
cid=
cleanup(){
  local rc=$?
  if [[ -n "$cid" ]]; then docker rm -f "$cid" >/dev/null 2>&1 || rc=1; fi
  sudo -n chown -R "$(id -u):$(id -g)" -- "$root" 2>/dev/null || true
  rm -rf -- "$root" || rc=1
  exit "$rc"
}
trap cleanup EXIT
mkdir -m 700 "$root/data" "$root/state"
mkdir -m 755 "$root/fixture"
install -m 0444 "$here/fixture.mjs" "$root/fixture/"
sudo -n chown 10001:10001 -- "$root/data" "$root/state"

# The database must stay a valid SQLite file between turns, whatever each version did to it.
# Checked on a copy: opening the live file as root would leave root-owned -wal/-shm files that
# the next version, running as 10001, could not write.
intact(){
  sudo -n rm -rf -- "$root/check"
  sudo -n cp -a -- "$root/data" "$root/check"
  sudo -n python3 -I -c 'import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
sys.exit(0 if db.execute("PRAGMA integrity_check").fetchone()[0] == "ok" else 1)' "$root/check/tabup.db" ||
    die "database not intact after $1"
  sudo -n rm -rf -- "$root/check"
}

# Node in a container of its own, joined to the tested container's network namespace (which has
# no network but its loopback), with the fixture read-only and its state directory.
helper(){
  docker run --rm --pull never --platform "$platform" --network "container:$cid" --read-only \
    --user 10001:10001 --cap-drop all --security-opt no-new-privileges --memory 256m --pids-limit 64 \
    --mount "type=bind,src=$root/fixture,dst=/fixture,readonly" \
    --mount "type=bind,src=$root/state,dst=/fixture-state" \
    "$HELPER" "$@"
}

stage(){
  local name=$1 image=$2 id=$3
  [[ -z "$cid" ]] || die "one-writer invariant"
  # The same confinement the host gives TabUp, without its network: synthetic accounts only.
  cid=$(docker create --pull never --platform "$platform" --network none --read-only \
    --user 10001:10001 --cap-drop all --security-opt no-new-privileges \
    --memory 1024m --cpus 1.5 --pids-limit 256 \
    --tmpfs /tmp:rw,noexec,nosuid,nodev,size=64m,uid=10001,gid=10001,mode=0700 \
    --mount "type=bind,src=$root/data,dst=/data" \
    -e HOME=/nonexistent -e TABUP_REGISTRATION=open "$image")
  [[ $cid =~ ^[0-9a-f]{64}$ ]] || die "unexpected container ID"
  [[ $(docker inspect "$cid" --format '{{.Image}} {{.HostConfig.NetworkMode}} {{.HostConfig.ReadonlyRootfs}}') == "$id none true" ]] ||
    die "exact image/isolation guard failed at $name"
  docker start "$cid" >/dev/null
  local ready=
  for _ in $(seq 1 60); do
    if helper node -e 'fetch("http://127.0.0.1:3457/login",{redirect:"manual",signal:AbortSignal.timeout(1000)}).then(r=>process.exit(r.status<500?0:1)).catch(()=>process.exit(1))' >/dev/null 2>&1; then
      ready=y; break
    fi
    sleep 1
  done
  [[ $ready == y ]] || { docker logs "$cid" 2>&1 | tail -n 40 >&2; die "not ready at $name"; }
  # The time limit runs inside the helper (busybox timeout): `helper` is a shell function.
  helper timeout 120 node /fixture/fixture.mjs "$name" || { docker logs "$cid" 2>&1 | tail -n 40 >&2; die "stage $name"; }
  docker stop --time 30 "$cid" >/dev/null
  local stopped
  stopped=$(docker inspect "$cid" --format '{{.State.Running}} {{.State.OOMKilled}} {{.State.ExitCode}}')
  [[ $stopped == "false false 0" || $stopped == "false false 143" ]] || die "did not stop cleanly at $name ($stopped)"
  docker rm "$cid" >/dev/null
  cid=
  intact "$name"
}

printf 'TABUP_PAIR_BEGIN arch=%s prior=%s candidate=%s\n' "$arch" "$prior_source" "$cand_source"
stage prior "$prior_ref" "$prior_id"
stage candidate "$cand_ref" "$cand_id"
stage return "$prior_ref" "$prior_id"
printf 'TABUP_PAIR_OK arch=%s prior=%s candidate=%s\n' "$arch" "$prior_source" "$cand_source"
