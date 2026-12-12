#!/bin/sh
set -eu

BASE=${SMOKE_BASE:-http://127.0.0.1:8080}
USER=${SMOKE_USER:-admin}
PASS=${SMOKE_PASS:-}
MAX_INFO_MS=${SMOKE_MAX_INFO_MS:-2000}
MAX_BOOKS_MS=${SMOKE_MAX_BOOKS_MS:-5000}

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT INT TERM

passed=0
failed=0

ok() {
	passed=$((passed + 1))
	printf 'ok    %s\n' "$1"
}

bad() {
	failed=$((failed + 1))
	printf 'FAIL  %s\n' "$1"
}

check() {
	if [ "$2" = "$3" ]; then
		ok "$1"
	else
		bad "$1 (want=$2 got=$3)"
	fi
}

ge() {
	if [ "${2:-}" -ge "$3" ] 2>/dev/null; then
		ok "$1 ($2 >= $3)"
	else
		bad "$1 (want >= $3, got ${2:-none})"
	fi
}

req() {
	if [ -n "$PASS" ]; then
		curl -u "$USER:$PASS" "$@"
	else
		curl "$@"
	fi
}

code() {
	req -s -o /dev/null -w '%{http_code}' "$@"
}

ctype() {
	req -s -o /dev/null -D - "$@" | tr -d '\r' | grep -i '^content-type:' | head -1 | cut -d' ' -f2 | cut -d';' -f1
}

get() {
	req -s "$@"
}

num() {
	get "$1" | grep -o "\"$2\":-\?[0-9]*" | head -1 | cut -d: -f2
}

lat() {
	t=$(req -s -o /dev/null -w '%{time_total}' "$@")
	awk -v t="$t" 'BEGIN { printf "%d", t * 1000 }'
}

printf '== smoke %s ==\n' "$BASE"

check "healthz" "200" "$(code "$BASE/healthz")"

printf '== spa ==\n'
check "spa root" "200" "$(code "$BASE/")"
check "spa root type" "text/html" "$(ctype "$BASE/")"
ASSET=$(get "$BASE/" | grep -o '/assets/[^"]*\.js' | head -1)
check "spa asset found" "1" "$([ -n "$ASSET" ] && echo 1 || echo 0)"
check "spa asset" "200" "$(code "$BASE$ASSET")"
check "spa history fallback" "200" "$(code "$BASE/search")"

printf '== web api ==\n'
info_ms=$(lat "$BASE/api/info")
check "api info" "200" "$(code "$BASE/api/info")"
ge "api info books" "$(num "$BASE/api/info" books)" 1
ge "api info authors" "$(num "$BASE/api/info" authors)" 1
if [ "$info_ms" -le "$MAX_INFO_MS" ]; then
	ok "api info latency (${info_ms}ms <= ${MAX_INFO_MS}ms)"
else
	bad "api info latency (${info_ms}ms > ${MAX_INFO_MS}ms)"
fi
books_ms=$(lat "$BASE/api/books?limit=20")
check "api books" "200" "$(code "$BASE/api/books?limit=20")"
ge "api books total" "$(num "$BASE/api/books?limit=20" total)" 1
check "api books page" "1" "$(num "$BASE/api/books?limit=20" page)"
if [ "$books_ms" -le "$MAX_BOOKS_MS" ]; then
	ok "api books latency (${books_ms}ms <= ${MAX_BOOKS_MS}ms)"
else
	bad "api books latency (${books_ms}ms > ${MAX_BOOKS_MS}ms)"
fi
check "api books page 2" "200" "$(code "$BASE/api/books?limit=2&page=2")"
check "api books bad searchtype" "400" "$(code "$BASE/api/books?searchtype=zz")"
check "api authors" "200" "$(code "$BASE/api/authors")"
check "api series" "200" "$(code "$BASE/api/series")"
check "api genres" "200" "$(code "$BASE/api/genres")"
check "api catalog" "200" "$(code "$BASE/api/catalog")"
check "api facets" "200" "$(code "$BASE/api/facets?kind=books")"
FACETS_UPPER=$(get "$BASE/api/facets?kind=books&lang=1&chars=%D0%9C" | grep -o '"total":[0-9]*' | head -1 | cut -d: -f2)
FACETS_LOWER=$(get "$BASE/api/facets?kind=books&lang=1&chars=%D0%BC" | grep -o '"total":[0-9]*' | head -1 | cut -d: -f2)
check "api facets lowercase==uppercase" "$FACETS_UPPER" "$FACETS_LOWER"
ge "api facets level2 groups" "$FACETS_UPPER" 1
ge "api facets splititems" "$(num "$BASE/api/facets?kind=books&lang=1" splititems)" 1
AUTH_UPPER=$(get "$BASE/api/facets?kind=authors&lang=1&chars=%D0%91" | grep -o '"total":[0-9]*' | head -1 | cut -d: -f2)
AUTH_LOWER=$(get "$BASE/api/facets?kind=authors&lang=1&chars=%D0%B1" | grep -o '"total":[0-9]*' | head -1 | cut -d: -f2)
check "api facets authors lowercase==uppercase" "$AUTH_UPPER" "$AUTH_LOWER"
check "api session" "200" "$(code "$BASE/api/session")"
check "api unknown" "404" "$(code "$BASE/api/nope")"

UID_ANY=$(get "$BASE/api/books?limit=1" | grep -o '"uid":[0-9]*' | head -1 | cut -d: -f2)
check "api book card" "200" "$(code "$BASE/api/book/$UID_ANY")"
check "api book unknown" "404" "$(code "$BASE/api/book/99999999")"
check "thumb" "200" "$(code "$BASE/thumb/$UID_ANY")"
check "thumb mime" "image/jpeg" "$(ctype "$BASE/thumb/$UID_ANY")"

printf '== opds ==\n'
check "opds legacy redirect" "301" "$(code "$BASE/opds")"
check "opds well-known" "200" "$(code "$BASE/.well-known/opds")"
if [ -n "$PASS" ]; then
	check "opds authed root" "200" "$(code "$BASE/opds/v2/")"
	check "opds catalogs" "200" "$(code "$BASE/opds/v2/catalogs")"
	check "opds books facet" "200" "$(code "$BASE/opds/v2/books")"
else
	check "opds anon root" "401" "$(code "$BASE/opds/v2/")"
fi

printf '== functional content ==\n'
AUTHOR=$(get "$BASE/api/books?limit=20" | grep -o '"authors":\["[^"]*"' | head -1 | sed 's/^"authors":\["//; s/"$//')
if [ -n "$AUTHOR" ]; then
	req -s -G "$BASE/api/books" --data-urlencode "searchtype=a" --data-urlencode "searchterms=$AUTHOR" >"$TMP/books-author.json"
	ge "api books search author total" "$(grep -o '"total":[0-9]*' "$TMP/books-author.json" | head -1 | cut -d: -f2)" 1
	check "api books search author echo" "$AUTHOR" "$(grep -o '"searchterms":"[^"]*"' "$TMP/books-author.json" | head -1 | cut -d'"' -f4)"
	check "api books search author match" "1" "$(grep -F -c "$AUTHOR" "$TMP/books-author.json")"
else
	bad "api books have no authors"
fi
SPACED=$(get "$BASE/api/authors?limit=300" | grep -o '"name":"[^"]*"' | sed 's/^"name":"//; s/"$//' | awk '{ t = $0; sub(/^[ \t]+/, "", t); sub(/[ \t]+$/, "", t); if (t != "" && t != $0 && index(t, "\\") == 0) { print t; exit } }')
if [ -n "$SPACED" ]; then
	ge "api books author stray space" "$(req -s -G "$BASE/api/books" --data-urlencode "searchtype=a" --data-urlencode "searchterms=$SPACED" | grep -o '"total":[0-9]*' | head -1 | cut -d: -f2)" 1
else
	ok "api books author stray space (нет автора с лишними пробелами, пропущено)"
fi
req -s "$BASE/api/book/$UID_ANY" >"$TMP/book.json"
check "api book card title" "1" "$(grep -c '"title":"[^"]' "$TMP/book.json")"
check "api book card download link" "1" "$(grep -c '/opds/v2/download/' "$TMP/book.json")"
check "api book card viewhtml link" "1" "$(grep -c '/opds/view_html/' "$TMP/book.json")"
check "thumb jpeg magic" "ffd8ff" "$(req -s "$BASE/thumb/$UID_ANY" | head -c 3 | od -An -tx1 | tr -d ' \n')"
check "cover jpeg magic" "ffd8ff" "$(req -s "$BASE/cover/$UID_ANY" | head -c 3 | od -An -tx1 | tr -d ' \n')"
req -s "$BASE/api/catalog" >"$TMP/catalog.json"
CAT=$(grep -o '"children":\[[^]]*' "$TMP/catalog.json" | grep -o '"path":"[^"]*"' | head -1 | cut -d'"' -f4)
if [ -n "$CAT" ]; then
	check "api catalog drill" "200" "$(code -G "$BASE/api/catalog" --data-urlencode "cat=$CAT")"
	req -s -G "$BASE/api/catalog" --data-urlencode "cat=$CAT" >"$TMP/catalog-drill.json"
	check "api catalog drill echo" "$CAT" "$(grep -o '"path":"[^"]*"' "$TMP/catalog-drill.json" | head -1 | cut -d'"' -f4)"
else
	bad "api catalog root has no children"
fi
KEY=$(get "$BASE/api/facets?kind=books&lang=1&chars=%D0%9C" | grep -o '"key":"[^"]*"' | head -1 | cut -d'"' -f4)
if [ -n "$KEY" ]; then
	req -s -G "$BASE/api/books" --data-urlencode "searchtype=b" --data-urlencode "searchterms=$KEY" >"$TMP/books-drill.json"
	ge "api facets drill books" "$(grep -o '"total":[0-9]*' "$TMP/books-drill.json" | head -1 | cut -d: -f2)" 1
else
	bad "api facets returned no groups"
fi
ge "api genres sections" "$(num "$BASE/api/genres" total)" 1
ge "api authors entries" "$(get "$BASE/api/authors?limit=20" | grep -o '"name":"' | wc -l | tr -d ' ')" 1
ge "api series entries" "$(get "$BASE/api/series?limit=20" | grep -o '"name":"' | wc -l | tr -d ' ')" 1
check "api facets groups" "1" "$(get "$BASE/api/facets?kind=books&lang=1&chars=%D0%9C" | grep -c '"key":"')"
if [ -n "$PASS" ]; then
	req -s "$BASE/opds/v2/catalogs" >"$TMP/opds-catalogs.xml"
	ge "opds catalogs entries" "$(grep -o '<entry>' "$TMP/opds-catalogs.xml" | wc -l | tr -d ' ')" 1
	req -s "$BASE/opds/v2/search/books/m/%D0%90" >"$TMP/opds-search.xml"
	ge "opds search entries" "$(grep -o '<entry>' "$TMP/opds-search.xml" | wc -l | tr -d ' ')" 1
	ge "opds search atom type" "$(grep -c 'application/atom+xml' "$TMP/opds-search.xml")" 1
	req -s "$BASE/opds/v2/download/$UID_ANY/0/" >"$TMP/dl.out"
	M=$(head -c 4 "$TMP/dl.out" | od -An -tx1 | tr -d ' \n')
	case "$M" in
		3c3f786d*|efbbbf3c*|504b*) ok "opds download magic ($M)" ;;
		*) bad "opds download magic ($M)" ;;
	esac
fi

printf '\nSMOKE RESULT: passed=%d failed=%d\n' "$passed" "$failed"
if [ "$failed" -gt 0 ]; then
	exit 1
fi
