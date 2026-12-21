#!/bin/sh
# capture.sh WINDOW_ID|X,Y,W,H DIR: screenshots one window, or a screen rectangle in points
# (which also catches sheets and windows on top of the app), into DIR/00001.png, 00002.png
# and so on, about three a second, until it is killed. See docs/development.md,
# "Recording the GIF walkthroughs".
set -eu
[ $# -eq 2 ] || { echo "usage: capture.sh WINDOW_ID|X,Y,W,H DIR" >&2; exit 2; }
target=$1; out=$2
case $target in *,*) set -- -R "$target" ;; *) set -- -o -l "$target" ;; esac
mkdir -p "$out"; n=0
while :; do
  n=$((n + 1))
  screencapture -x "$@" "$out/$(printf %05d "$n").png"
  sleep 0.15
done
