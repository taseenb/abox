# abox: a repository's environment in the person's session. Claude Code runs this file in the shell of each command,
# before the command (CLAUDE_ENV_FILE in the session policy, which a repository's settings cannot change). In a
# repository's folder it exports what `abox secret` set for the repository (a placeholder for each secret) and the
# secrets proxy's variables. Anywhere else it exports nothing, and Claude Code's own requests never get them. It reads
# the files at each command, so a change needs no new session. Shell builtins only, because it runs before every command.
# The folders are OWNER__REPO, and project.NAME/DIR: a clone, whose origin at abox's git gateway names the repository.
unset ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN CREDENTIALS_DIRECTORY

# the lines NAME=value of a file (abox writes them: no quotes, comments start with #)
abox_env_file() {
  [ -r "$1" ] || return 0
  while IFS= read -r abox_line || [ -n "$abox_line" ]; do
    abox_name="${abox_line%%=*}"
    case "$abox_name" in "$abox_line" | '' | [0-9]* | *[!A-Za-z0-9_]*) continue ;; esac
    export "$abox_name=${abox_line#*=}"
  done < "$1"
}

# the repository OWNER__REPO of the current folder, in abox_repo; empty outside one
abox_repo_here() {
  abox_repo=''
  abox_work=__ABOX_SESSION_WORK__
  case "$PWD" in "$abox_work"/*) ;; *) return 0 ;; esac
  abox_rest="${PWD#"$abox_work"/}/"
  abox_first="${abox_rest%%/*}"
  case "$abox_first" in
    project.*)
      abox_rest="${abox_rest#*/}"
      abox_git="$abox_work/$abox_first/${abox_rest%%/*}/.git/config"
      [ -n "${abox_rest%%/*}" ] && [ -r "$abox_git" ] || return 0
      abox_part=''
      while read -r abox_key abox_is abox_value || [ -n "$abox_key" ]; do
        case "$abox_key" in '['*) abox_part="$abox_key $abox_is" ;; esac
        if [ "$abox_part $abox_key" = '[remote "origin"] url' ]; then
          case "$abox_value" in
            http://127.0.0.1:*/*/*.git)
              abox_value="${abox_value#http://*/}"
              abox_value="${abox_value%.git}"
              abox_repo="${abox_value%%/*}__${abox_value#*/}"
              ;;
          esac
        fi
      done < "$abox_git"
      ;;
    *__*) abox_repo="$abox_first" ;;
  esac
  case "$abox_repo" in *[!A-Za-z0-9._-]*) abox_repo='' ;; esac
}

abox_repo_here
if [ -n "$abox_repo" ]; then
  abox_env_file __ABOX_REPO_ENV_DIR__/"$abox_repo.env"
  abox_env_file __ABOX_PROXY_ENV_FILE__
fi
unset -f abox_env_file abox_repo_here
unset abox_line abox_name abox_repo abox_work abox_rest abox_first abox_git abox_part abox_key abox_is abox_value
