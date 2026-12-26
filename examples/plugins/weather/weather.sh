#!/bin/sh
# One JSON object per line. Print a new one when something changes; facet starts the program again if it ends.
while curl -sf 'https://wttr.in/?format=%t|%C' | sed 's/[+°C]//g; s/^\(.*\)|\(.*\)$/{"degrees": "\1", "sky": "\2"}/'; do
  sleep 1800
done
