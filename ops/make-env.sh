#!/bin/sh
# sh ops/make-env.sh: writes .env for the demo, with new random secrets.
set -eu
cd "$(dirname "$0")/.."
[ ! -e .env ] || { echo ".env is already there, so nothing was changed"; exit 1; }
umask 077
while IFS= read -r line; do
  case $line in
    *=change-me) echo "${line%%=*}=$(head -c 32 /dev/urandom | od -An -v -tx1 | tr -d ' \n')" ;;
    *) printf '%s\n' "$line" ;;
  esac
done < .env.example > .env.tmp
mv .env.tmp .env
echo "Wrote .env"
