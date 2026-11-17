#!/bin/sh
set -eu
mkdir -p /logs/verifier
if [ -f /tmp/openflywheel-answer.txt ] && [ "$(cat /tmp/openflywheel-answer.txt)" = "greenstone" ]; then
  printf '1\n' > /logs/verifier/reward.txt
else
  printf '0\n' > /logs/verifier/reward.txt
fi
