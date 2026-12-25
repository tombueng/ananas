#!/bin/sh
# Starts a self-contained Java archive (jar, or war with an embedded server).
cd /www || exit 1
f=${HOSTING_ENTRY:-}
if [ -z "$f" ]; then f=$(ls app.jar app.war ./*.jar ./*.war 2>/dev/null | head -n 1); fi
if [ -z "$f" ] || [ ! -f "$f" ]; then
  echo "no .jar or .war file in www/ - upload app.jar and restart the site" >&2
  while true; do
    printf 'HTTP/1.1 503 Service Unavailable\r\nContent-Type: text/plain\r\nConnection: close\r\n\r\nNo application yet: upload app.jar to the www folder and restart the site.\n' | nc -l -p 8080 >/dev/null 2>&1
  done
fi
export HOME=/data/home
mkdir -p "$HOME"
exec java -XX:MaxRAMPercentage=75 -XX:+ExitOnOutOfMemoryError -Djava.io.tmpdir=/tmp -Dserver.port=8080 -Dserver.address=0.0.0.0 $JAVA_OPTS -jar "$f"
