#!/bin/sh
# Test of packaging/container-namen with a fake /proc, fake cgroups and a fake docker.
# Works only inside the project folder (build/test-container-namen/), never in /tmp. POSIX sh.
#   sh testdata/container-namen-test.sh
set -eu
C=$(cd "$(dirname "$0")/.." && pwd)
T=$C/build/test-container-namen
ok=0; bad=0
check() { d=$1; shift; if "$@" >/dev/null 2>&1; then ok=$((ok + 1)); echo "ok   $d"; else bad=$((bad + 1)); echo "FAIL $d"; fi; }
rm -rf "${T:?}"
mkdir -p "$T/out" "$T/proc/1/ns" "$T/proc/100/ns" "$T/proc/101/ns" "$T/proc/102/ns" "$T/bin"
ln -s 'net:[1]' "$T/proc/1/ns/net"
ln -s 'net:[7]' "$T/proc/100/ns/net"
ln -s 'net:[1]' "$T/proc/101/ns/net"   # host network: not measured
ln -s 'net:[9]' "$T/proc/102/ns/net"
mkdir -p "$T/proc/100" "$T/proc/102"
IDA=$(printf 'a%.0s' $(seq 64)); IDB=$(printf 'b%.0s' $(seq 64)); IDC=$(printf 'c%.0s' $(seq 64))
for x in "$IDA 100" "$IDB 101" "$IDC 102"; do
	set -- $x
	mkdir -p "$T/cg/docker-$1.scope"
	printf '%s\n999\n' "$2" > "$T/cg/docker-$1.scope/cgroup.procs"
done
mkdir -p "$T/proc/100/net"
cat > "$T/proc/100/net/dev" <<'EOD'
Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:    5000      10    0    0    0     0          0         0     5000      10    0    0    0     0       0          0
  eth0:    1000      10    0    0    0     0          0         0      500      10    0    0    0     0       0          0
  eth1:1234567890      10    0    0    0     0          0         0       70      10    0    0    0     0       0          0
EOD
mkdir -p "$T/proc/102/net"
printf 'h\nh\n  eth0: 7 1 0 0 0 0 0 0 8 1 0 0 0 0 0 0\n' > "$T/proc/102/net/dev"
cat > "$T/bin/docker" <<EOD
#!/bin/sh
echo "\$*" >> "$T/docker.log"
printf '%s\tpaperless\tpaperless-ngx\n%s\thostnet\t\n' "$IDA" "$IDB"
EOD
chmod +x "$T/bin/docker"
run() { PATH=$T/bin:$PATH CHRONIK_NAMEN_DIR=$T/out CHRONIK_PROC=$T/proc CHRONIK_CGROUP=$T/cg sh "$C/packaging/container-namen"; }
run
check "table has id, name and project" grep -q "^$IDA	paperless	paperless-ngx$" "$T/out/container.tsv"
check "network: lo is not counted, interfaces are summed" grep -q "^$IDA	1234568890	570$" "$T/out/net.tsv"
check "network: second container" grep -q "^$IDC	7	8$" "$T/out/net.tsv"
check "network: host network container left out" sh -c "! grep -q $IDB '$T/out/net.tsv'"
check "files are world readable" test "$(stat -c %a "$T/out/net.tsv")" = 644
: > "$T/docker.log"
run
check "docker ps only every 5 minutes" test ! -s "$T/docker.log"
touch -d '10 minutes ago' "$T/out/container.tsv"
run
check "docker ps again after 5 minutes" test -s "$T/docker.log"
echo "$ok ok, $bad failed"
[ "$bad" = 0 ]
