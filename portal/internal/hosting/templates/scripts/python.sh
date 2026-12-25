#!/bin/sh
# Starts a Python web application with gunicorn. Dependencies of www/requirements.txt
# are installed into data/pylib (the root file system is read-only).
set -e
export HOME=/data/home PIP_CACHE_DIR=/data/home/.cache/pip PYTHONDONTWRITEBYTECODE=1 PYTHONPATH=/data/pylib:/www
export PATH="/data/pylib/bin:$PATH"
mkdir -p "$HOME" /data/pylib
cd /www
pip_install() { pip install --disable-pip-version-check --no-warn-script-location --target /data/pylib "$@"; }
if [ -f requirements.txt ]; then
  sum=$(sha256sum requirements.txt | cut -d' ' -f1)
  if [ "$(cat /data/pylib/.requirements.sum 2>/dev/null)" != "$sum" ]; then
    pip_install -r requirements.txt
    echo "$sum" > /data/pylib/.requirements.sum
  fi
fi
python -c 'import gunicorn' 2>/dev/null || pip_install gunicorn
entry=${HOSTING_ENTRY:-app:app}
worker=""
case "$entry" in
  asgi:*) entry=${entry#asgi:}
    python -c 'import uvicorn_worker' 2>/dev/null || pip_install uvicorn uvicorn-worker
    worker="-k uvicorn_worker.UvicornWorker" ;;
esac
# shellcheck disable=SC2086
exec python -m gunicorn --bind 0.0.0.0:8080 --workers "${HOSTING_WORKERS:-2}" --threads 2 $worker \
  --access-logfile - --error-logfile - --chdir /www "$entry"
