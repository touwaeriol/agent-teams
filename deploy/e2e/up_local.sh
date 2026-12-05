#!/usr/bin/env bash
# The e2e stack without docker (node containers have none): a throwaway PostgreSQL, atctl migrate +
# serve built from this checkout (memory KV, no Valkey), localgh under node, the same bare
# repositories as up.sh. Writes <scratch>/env (use it as E2E_ENV_FILE; E2E_DATABASE_URL lets
# harness.sql query without compose).
#   PG_BIN=<dir with initdb, pg_ctl> deploy/e2e/up_local.sh <scratch-dir>   # start
#   deploy/e2e/up_local.sh <scratch-dir> down                                # stop everything
# NODE_DIST_DIR (default <scratch>/dist) is where the console finds daemon release tarballs.
set -euo pipefail
repo="$(cd "$(dirname "$0")/../.." && pwd)"
dir="$(mkdir -p "$1" && cd "$1" && pwd)"
env_file="$dir/env"
pg_bin="${PG_BIN:-$HOME/.local/pg/bin}"

stop() {
  for p in serve localgh; do
    [ -f "$dir/$p.pid" ] && kill "$(cat "$dir/$p.pid")" 2>/dev/null || true
    rm -f "$dir/$p.pid"
  done
  [ -d "$dir/pg" ] && "$pg_bin/pg_ctl" -D "$dir/pg" -m fast stop > /dev/null 2>&1 || true
}
if [ "${2:-}" = down ]; then stop; echo down; exit 0; fi

port_free() { ! (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }
pick_port() { for p in $(seq "$1" "$2"); do port_free "$p" && { echo "$p"; return; }; done; exit 1; }

if [ ! -f "$env_file" ]; then
  port="$(pick_port 3470 3499)" pg_port="$(pick_port 55600 55699)" gh_port="$(pick_port 8790 8799)"
  umask 077
  cat > "$env_file" <<ENV
PORT=$port
BIND=127.0.0.1
AGENT_TEAMS_PUBLIC_URL=http://127.0.0.1:$port
AGENT_TEAMS_SECRET_KEY=$(openssl rand -hex 24)
DATABASE_URL=postgres://postgres@127.0.0.1:$pg_port/postgres?sslmode=disable
E2E_DATABASE_URL=postgres://postgres@127.0.0.1:$pg_port/postgres?sslmode=disable
PG_PORT=$pg_port
GITHUB_API_URL=http://127.0.0.1:$gh_port
GH_PORT=$gh_port
NODE_DIST_DIR=${NODE_DIST_DIR:-$dir/dist}
E2E_GIT_ROOT=$dir/gitroot
E2E_GH_TOKENS=ghp_e2eToken
LOG_LEVEL=debug
ENV
fi
set -a; . "$env_file"; set +a
mkdir -p "$NODE_DIST_DIR" "$E2E_GIT_ROOT"

bare_repo() {
  local bare="$E2E_GIT_ROOT/$1.git" work="$dir/seed-$2"
  [ -d "$bare" ] && return
  git init -q --bare -b main "$bare"
  git init -q -b main "$work"
  printf '# %s\n\nA tiny repository for the agent-teams v2 end-to-end test.\n' "$2" > "$work/README.md"
  git -C "$work" add README.md
  git -C "$work" -c user.name=e2e -c user.email=e2e@localhost commit -q -m "Initial commit"
  git -C "$work" push -q "$bare" main
  rm -rf "$work"
}
bare_repo local/hello hello

if [ ! -d "$dir/pg" ]; then "$pg_bin/initdb" -D "$dir/pg" -U postgres -A trust > /dev/null; fi
"$pg_bin/pg_ctl" -D "$dir/pg" -o "-p $PG_PORT -k $dir" -l "$dir/pg.log" status > /dev/null 2>&1 ||
  "$pg_bin/pg_ctl" -D "$dir/pg" -o "-p $PG_PORT -k $dir" -l "$dir/pg.log" -w start > /dev/null

atctl="${E2E_ATCTL:-$dir/atctl}"
[ -x "$atctl" ] || (cd "$repo/server" && go build -o "$atctl" ./cmd/atctl)
"$atctl" migrate > "$dir/migrate.log" 2>&1

LOCALGH_TOKENS="$E2E_GH_TOKENS" nohup node "$repo/deploy/e2e/localgh.mjs" --root "$E2E_GIT_ROOT" --port "$GH_PORT" > "$dir/localgh.log" 2>&1 &
echo $! > "$dir/localgh.pid"
nohup "$atctl" serve > "$dir/serve.log" 2>&1 &
echo $! > "$dir/serve.pid"
for _ in $(seq 60); do curl -fsS "$AGENT_TEAMS_PUBLIC_URL/healthz" > /dev/null 2>&1 && break; sleep 1; done
curl -fsS "$AGENT_TEAMS_PUBLIC_URL/healthz" > /dev/null
echo "up: $AGENT_TEAMS_PUBLIC_URL  (E2E_ENV_FILE=$env_file)"
