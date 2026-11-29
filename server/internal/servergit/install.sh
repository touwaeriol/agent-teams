# server_git_access: installs one short-lived repository token for git on this server.
# Arguments: <token id> <expiry, unix seconds> <owner/name>; the token comes on stdin.
# Prints the path of the token file. No secret is ever put on a command line or in a config file.
set -eu
umask 077
gid=$1 exp=$2 repo=$3
command -v git >/dev/null || { echo "git is not installed on this server" >&2; exit 3; }
key=$(printf %s "$repo" | sed "s#/#__#")
base=$HOME/.agent-teams
run=$base/git-tokens
if [ -d /dev/shm ] && [ -w /dev/shm ]; then run=/dev/shm/agent-teams-git-$(id -u); fi
mkdir -p "$base" "$run"
if [ -L "$run" ] || [ ! -O "$run" ]; then echo "$run is not owned by this user" >&2; exit 3; fi
chmod 700 "$base" "$run"
mkdir -p "$run/$key"
tok=$run/$key/$exp-$gid
cat > "$tok.tmp"
mv "$tok.tmp" "$tok"
helper=$base/git-credential
cat > "$helper.tmp" <<"EOF"
#!/bin/sh
# agent-teams: git credential helper for the platform short-lived repository tokens (no secret here).
# Arguments: <token directory> <git action>; expired tokens are deleted.
[ "${2:-}" = get ] || exit 0
now=$(date +%s)
tok=
for f in "$1"/*; do
  [ -f "$f" ] || continue
  e=${f##*/}
  e=${e%%-*}
  if [ "$e" -gt "$now" ] 2>/dev/null; then tok=$(cat "$f"); else rm -f "$f"; fi
done
[ -n "$tok" ] && printf "username=x-access-token\npassword=%s\n" "$tok"
exit 0
EOF
chmod 700 "$helper.tmp"
mv "$helper.tmp" "$helper"
cfg=$base/gitconfig
for u in "https://github.com/$repo.git" "https://github.com/$repo"; do
  git config --file "$cfg" --unset-all "credential.$u.helper" || true
  git config --file "$cfg" --add "credential.$u.helper" ""
  git config --file "$cfg" --add "credential.$u.helper" "$helper $run/$key"
done
git config --global --get-all include.path | grep -qxF "$cfg" || git config --global --add include.path "$cfg"
printf %s "$tok"
