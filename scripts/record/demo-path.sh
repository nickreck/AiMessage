# Sourced by scripts/demo-env.sh and scripts/record/test-demo-env.sh.
#
# demo_agent_path DIR CLAUDE gives the agents of the demo in DIR claude and the system tools
# only: DIR/realbin holds a link to CLAUDE, and the shell profiles in DIR/home set the PATH
# again, because a login shell gets /opt/homebrew/bin back from path_helper (/etc/paths.d).
# An agent that finds brew or npm installs what it lacks into your real machine, and gh would
# reach your real GitHub. It prints the PATH to use.
demo_agent_path() {
  local dir=$1 claude=$2 profile
  local path="$dir/realbin:/usr/bin:/bin"
  rm -rf "$dir/realbin"
  mkdir -p "$dir/realbin" "$dir/home"
  ln -s "$claude" "$dir/realbin/claude"
  for profile in .profile .zprofile .zshrc .bash_profile .bashrc; do
    printf 'export PATH="%s"\n' "$path" > "$dir/home/$profile"
  done
  printf '%s\n' "$path"
}
