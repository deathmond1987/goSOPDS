#!/bin/sh
set -eu

DATA=${E2E_DATA:-/data}
LIB=${E2E_LIB:-/corpus}
PORT=${E2E_PORT:-8080}
BASE=http://127.0.0.1:$PORT
E2E_USER=${E2E_USER:-admin}
E2E_PASS=${E2E_PASS:-secret123}
JAR=/tmp/e2e-ui.jar
WANT_BOOKS=${E2E_WANT_BOOKS:-5}

export GOSOPDS_DATA_DIR=$DATA
export GOSOPDS_ROOT_LIB=$LIB
export GOSOPDS_LISTEN_ADDR=:$PORT
export GOSOPDS_AUTH=true
export GOSOPDS_ADMIN_USER=$E2E_USER
export GOSOPDS_ADMIN_PASS=$E2E_PASS
export GOSOPDS_SCAN_START_DIRECTLY=true
export GOSOPDS_SCAN_WATCH=false
export GOSOPDS_SCAN_WORKERS=2
export GOSOPDS_TORRENT_MAGNET=
export GOSOPDS_BOOKTRACKER_ENABLE=false
export GOSOPDS_FB2TOEPUB=/usr/local/bin/fb2toepub.sh
export GOSOPDS_FB2TOMOBI=/usr/local/bin/fb2tomobi.sh
export E2E_BASE=$BASE
export E2E_USER=$E2E_USER
export E2E_PASS=$E2E_PASS

code() {
	curl -s -o /dev/null -w '%{http_code}' "$@"
}

num() {
	curl -s "$1" | grep -o "\"$2\":-\?[0-9]*" | head -1 | cut -d: -f2
}

mkdir -p "$DATA" "$LIB"
printf '== corpus ==\n'
gencorpus -out "$LIB" -manifest "$DATA/manifest.json"

start_serve() {
	gosopds serve >"$DATA/serve.log" 2>&1 &
	SRV=$!
	i=0
	h=""
	while [ $i -lt 120 ]; do
		h=$(code "$BASE/healthz" || true)
		[ "$h" = "200" ] && break
		i=$((i + 1))
		sleep 1
	done
	[ "$h" = "200" ] || {
		echo "server did not start"
		cat "$DATA/serve.log"
		exit 1
	}
}

stop_serve() {
	[ -n "${SRV:-}" ] || return 0
	kill "$SRV" 2>/dev/null || true
	wait "$SRV" 2>/dev/null || true
	SRV=""
}

trap 'stop_serve' EXIT INT TERM

printf '== scan ==\n'
start_serve
books=0
i=0
while [ $i -lt 240 ]; do
	books=$(num "$BASE/api/info" books || true)
	[ -n "$books" ] && [ "$books" -ge "$WANT_BOOKS" ] && break
	i=$((i + 1))
	sleep 1
done
[ "$books" -ge "$WANT_BOOKS" ] || {
	echo "scan imported only $books books"
	exit 1
}
printf 'scan: books=%s\n' "$books"
stop_serve

printf '== serve after scan ==\n'
start_serve

printf '== converters ==\n'
rm -f "$JAR"
login=$(code -c "$JAR" -X POST -H 'Content-Type: application/json' \
	-d "{\"username\":\"$E2E_USER\",\"password\":\"$E2E_PASS\"}" "$BASE/api/login")
[ "$login" = "200" ] || {
	echo "login failed: $login"
	exit 1
}
for pair in "GOSOPDS_FB2TOEPUB:/usr/local/bin/fb2toepub.sh" "GOSOPDS_FB2TOMOBI:/usr/local/bin/fb2tomobi.sh"; do
	key=${pair%%:*}
	path=${pair#*:}
	code -b "$JAR" -X PUT -H 'Content-Type: application/json' \
		-d "{\"key\":\"$key\",\"value\":\"$path\"}" "$BASE/api/admin/settings" >/dev/null
done
printf 'converters configured\n'

printf '== playwright ==\n'
cd /app/web/e2e
rc=0
npx playwright test "$@" || rc=$?
stop_serve
printf 'UI E2E exit=%s\n' "$rc"
exit "$rc"
