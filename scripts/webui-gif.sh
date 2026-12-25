#!/bin/sh
# Makes docs/images/web-ui.gif, a tour of a migration in the web UI, from the
# screenshots test/e2e/webui/run.sh takes (in CI: the artifact webui-e2e).
# Needs ffmpeg.
set -eu
cd "$(dirname "$0")/.."
shots=test/e2e/webui/screenshots
set --
filter=""
n=0
for s in 02-apps 03-target 04-review 05-run 06-files 07-pushes; do
  set -- "$@" -loop 1 -t 2.5 -i "$shots/$s.png"
  filter="$filter[$n:v]crop=1440:900:0:0,scale=1080:-1:flags=lanczos,setsar=1[v$n];"
  n=$((n + 1))
done
i=0
while [ $i -lt $n ]; do filter="$filter[v$i]"; i=$((i + 1)); done
ffmpeg -y -loglevel error "$@" -filter_complex \
  "${filter}concat=n=$n:v=1,fps=2,split[a][b];[a]palettegen=max_colors=64[p];[b][p]paletteuse=dither=none:diff_mode=rectangle" \
  docs/images/web-ui.gif
