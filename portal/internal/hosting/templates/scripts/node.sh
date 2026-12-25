#!/bin/sh
# Starts a Node application. Packages of www/package.json are installed into
# www/node_modules when package.json changed (the root file system is read-only).
set -e
export HOME=/data/home npm_config_cache=/data/home/.npm NODE_ENV="${NODE_ENV:-production}" HOST=0.0.0.0
mkdir -p "$HOME"
cd /www
if [ -f package.json ]; then
  sum=$(cat package.json package-lock.json 2>/dev/null | sha256sum | cut -d' ' -f1)
  if [ "$(cat /data/.npm.sum 2>/dev/null)" != "$sum" ]; then
    npm install --omit=dev --no-audit --no-fund
    echo "$sum" > /data/.npm.sum
  fi
fi
entry=${HOSTING_ENTRY:-}
case "$entry" in
  npm*) exec $entry ;;
  "") if [ -f package.json ] && grep -q '"start"' package.json; then exec npm start; fi
      if [ -f server.js ]; then exec node server.js; fi
      if [ -f index.js ]; then exec node index.js; fi
      echo "no package.json with a start script, server.js or index.js in www/" >&2; exit 1 ;;
  *) exec node "$entry" ;;
esac
