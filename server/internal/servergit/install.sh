# server_git_access: installs one repository credential for git on this server.
# Arguments: <https|ssh> <id> <expiry, unix seconds> <directory name> <known_hosts line, ssh only> <url>...
# The secret comes on stdin (https: username and password lines; ssh: the private key).
# Prints the path of the secret file. No secret is ever put on a command line or in a config file.
set -eu
umask 077
mode=$1 gid=$2 exp=$3 key=$4 kh=$5
shift 5
command -v git >/dev/null || { echo "git is not installed on this server" >&2; exit 3; }
base=$HOME/.agent-teams
run=$base/git-tokens
if [ -d /dev/shm ] && [ -w /dev/shm ]; then run=/dev/shm/agent-teams-git-$(id -u); fi
mkdir -p "$base" "$run"
if [ -L "$run" ] || [ ! -O "$run" ]; then echo "$run is not owned by this user" >&2; exit 3; fi
chmod 700 "$base" "$run"
dir=$run/$key
mkdir -p "$dir"
f=$dir/$exp-$gid
cat > "$f.tmp"
mv "$f.tmp" "$f"
cat > "$base/git-credential.tmp" <<"EOF"
#!/bin/sh
# agent-teams: git credential helper for platform-installed repository credentials (no secret here).
# Arguments: <directory> <git action>; expired files are deleted.
[ "${2:-}" = get ] || exit 0
now=$(date +%s)
cur=
for f in "$1"/*-*; do
  [ -f "$f" ] || continue
  e=${f##*/}
  e=${e%%-*}
  if [ "$e" -gt "$now" ] 2>/dev/null; then cur=$f; else rm -f "$f"; fi
done
[ -n "$cur" ] || exit 0
printf "username=%s\npassword=%s\n" "$(sed -n 1p "$cur")" "$(sed -n 2p "$cur")"
EOF
cat > "$base/git-ssh.tmp" <<"EOF"
#!/bin/sh
# agent-teams: ssh for git with the platform-installed key of one repository (no secret here).
# Arguments: <directory> <ssh arguments>; expired keys are deleted.
d=$1
shift
now=$(date +%s)
cur=
for f in "$d"/*-*; do
  [ -f "$f" ] || continue
  e=${f##*/}
  e=${e%%-*}
  if [ "$e" -gt "$now" ] 2>/dev/null; then cur=$f; else rm -f "$f"; fi
done
[ -n "$cur" ] || { echo "agent-teams: the repository key on this server has expired; call server_git_access again" >&2; exit 255; }
exec ssh -i "$cur" -o IdentitiesOnly=yes -o IdentityAgent=none -o UserKnownHostsFile="$d/known_hosts" -o StrictHostKeyChecking=yes -o BatchMode=yes "$@"
EOF
chmod 700 "$base/git-credential.tmp" "$base/git-ssh.tmp"
mv "$base/git-credential.tmp" "$base/git-credential"
mv "$base/git-ssh.tmp" "$base/git-ssh"
cfg=$base/gitconfig
for u in "$@"; do
  if [ "$mode" = ssh ]; then
    sub=$base/ssh-$key.gitconfig
    git config --file "$sub" core.sshCommand "$base/git-ssh $dir"
    git config --file "$cfg" "includeIf.hasconfig:remote.*.url:$u.path" "$sub"
  else
    git config --file "$cfg" --unset-all "credential.$u.helper" || true
    git config --file "$cfg" --add "credential.$u.helper" ""
    git config --file "$cfg" --add "credential.$u.helper" "$base/git-credential $dir"
  fi
done
[ "$mode" != ssh ] || printf "%s\n" "$kh" > "$dir/known_hosts"
git config --global --get-all include.path | grep -qxF "$cfg" || git config --global --add include.path "$cfg"
printf %s "$f"
