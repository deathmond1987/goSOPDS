#!/bin/sh
set -eu

DATA=${E2E_DATA:-/data}
LIB=${E2E_LIB:-/corpus}
PORT=${E2E_PORT:-8080}
BASE=http://127.0.0.1:$PORT
E2E_USER=${E2E_USER:-admin}
E2E_PASS=${E2E_PASS:-secret123}
JAR=$DATA/cookies.txt
WANT_BOOKS=${E2E_WANT_BOOKS:-5}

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

code() {
	curl -s -o /dev/null -w '%{http_code}' "$@"
}

ctype() {
	curl -s -o /dev/null -D - "$@" | tr -d '\r' | grep -i '^content-type:' | head -1 | cut -d' ' -f2 | cut -d';' -f1
}

num() {
	curl -s "$1" | grep -o "\"$2\":-\?[0-9]*" | head -1 | cut -d: -f2
}

str() {
	curl -s "$1" | grep -o "\"$2\":\"[^\"]*\"" | head -1 | cut -d'"' -f4
}

magic() {
	n=$1
	shift
	curl -s "$@" | head -c "$n" | od -An -tx1 | tr -d ' \n'
}

mkdir -p "$DATA" "$LIB"
printf '== corpus ==\n'
gencorpus -out "$LIB" -manifest "$DATA/manifest.json"

printf '== serve ==\n'
GOSOPDS_DATA_DIR=$DATA
GOSOPDS_ROOT_LIB=$LIB
GOSOPDS_LISTEN_ADDR=:$PORT
GOSOPDS_AUTH=true
GOSOPDS_ADMIN_USER=$E2E_USER
GOSOPDS_ADMIN_PASS=$E2E_PASS
GOSOPDS_SCAN_START_DIRECTLY=true
GOSOPDS_SCAN_WATCH=false
GOSOPDS_SCAN_WORKERS=2
GOSOPDS_TORRENT_MAGNET=
GOSOPDS_BOOKTRACKER_ENABLE=false
GOSOPDS_FB2TOEPUB=/usr/local/bin/fb2toepub.sh
GOSOPDS_FB2TOMOBI=/usr/local/bin/fb2tomobi.sh
export GOSOPDS_DATA_DIR GOSOPDS_ROOT_LIB GOSOPDS_LISTEN_ADDR GOSOPDS_AUTH GOSOPDS_ADMIN_USER \
	GOSOPDS_ADMIN_PASS GOSOPDS_SCAN_START_DIRECTLY GOSOPDS_SCAN_WATCH GOSOPDS_SCAN_WORKERS \
	GOSOPDS_TORRENT_MAGNET GOSOPDS_BOOKTRACKER_ENABLE \
	GOSOPDS_FB2TOEPUB GOSOPDS_FB2TOMOBI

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
}

stop_serve() {
	[ -n "${SRV:-}" ] || return 0
	kill "$SRV" 2>/dev/null || true
	wait "$SRV" 2>/dev/null || true
	SRV=""
}

trap 'stop_serve' EXIT INT TERM

start_serve
check "healthz" "200" "$h"

books=0
i=0
while [ $i -lt 240 ]; do
	books=$(num "$BASE/api/info" books || true)
	[ -n "$books" ] && [ "$books" -ge "$WANT_BOOKS" ] && break
	i=$((i + 1))
	sleep 1
done
ge "scan: books imported" "$books" "$WANT_BOOKS"
ge "scan: authors" "$(num "$BASE/api/info" authors)" 4
ge "scan: catalogs" "$(num "$BASE/api/info" catalogs)" 3
ge "scan: genres" "$(num "$BASE/api/info" genres)" 2
ge "scan: series" "$(num "$BASE/api/info" series)" 2
stop_serve

printf '== covers prewarm ==\n'
gosopds covers prewarm >"$DATA/prewarm.log" 2>&1
rc=$?
check "covers prewarm exit" "0" "$rc"
ge "covers cache files" "$(find "$DATA/cache/covers" -type f 2>/dev/null | wc -l | tr -d ' ')" 1
start_serve
check "healthz after prewarm" "200" "$h"

printf '== session ==\n'
rm -f "$JAR"
check "login" "200" "$(code -c "$JAR" -X POST -H 'Content-Type: application/json' -d "{\"username\":\"$E2E_USER\",\"password\":\"$E2E_PASS\"}" "$BASE/api/login")"
check "converter configured" "200" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_FB2TOEPUB","value":"/usr/local/bin/fb2toepub.sh"}' "$BASE/api/admin/settings")"
check "converter configured mobi" "200" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_FB2TOMOBI","value":"/usr/local/bin/fb2tomobi.sh"}' "$BASE/api/admin/settings")"

printf '== web api ==\n'
check "GET /api/books" "200" "$(code "$BASE/api/books?limit=5")"
ge "books total" "$(num "$BASE/api/books?limit=5" total)" "$WANT_BOOKS"
check "books page 2" "2" "$(curl -s "$BASE/api/books?limit=2&page=2" | grep -o '"page":[0-9]*' | head -1 | cut -d: -f2)"
check "books bad searchtype" "400" "$(code "$BASE/api/books?searchtype=zz")"
check "books non-numeric d" "400" "$(code "$BASE/api/books?searchtype=d&searchterms=abc")"
check "POST /api/books rejected" "405" "$(code -X POST "$BASE/api/books")"
check "DELETE /api/info rejected" "405" "$(code -X DELETE "$BASE/api/info")"
check "unknown api 404" "404" "$(code "$BASE/api/nope")"
check "GET /api/authors" "200" "$(code "$BASE/api/authors")"
check "GET /api/series" "200" "$(code "$BASE/api/series")"
check "GET /api/genres" "200" "$(code "$BASE/api/genres")"
check "GET /api/catalog" "200" "$(code "$BASE/api/catalog")"
check "GET /api/facets" "200" "$(code "$BASE/api/facets?kind=books")"
FACETS_UPPER=$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=books" --data-urlencode "lang=1" --data-urlencode "chars=М" | jq -c '.groups')
FACETS_LOWER=$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=books" --data-urlencode "lang=1" --data-urlencode "chars=м" | jq -c '.groups')
check "facets books lowercase==uppercase" "$FACETS_UPPER" "$FACETS_LOWER"
ge "facets books level1 groups" "$(curl -s "$BASE/api/facets?kind=books&lang=1" | jq '.groups | length')" 1
ge "facets books level2 groups" "$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=books" --data-urlencode "lang=1" --data-urlencode "chars=М" | jq '.groups | length')" 1
ge "facets books level4 groups" "$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=books" --data-urlencode "lang=1" --data-urlencode "chars=МАС" | jq '.groups | length')" 1
AUTH_UPPER=$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=authors" --data-urlencode "lang=1" --data-urlencode "chars=Б" | jq -c '.groups')
AUTH_LOWER=$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=authors" --data-urlencode "lang=1" --data-urlencode "chars=б" | jq -c '.groups')
check "facets authors lowercase==uppercase" "$AUTH_UPPER" "$AUTH_LOWER"
SER_UPPER=$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=series" --data-urlencode "lang=0" --data-urlencode "chars=Т" | jq -c '.groups')
SER_LOWER=$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=series" --data-urlencode "lang=0" --data-urlencode "chars=т" | jq -c '.groups')
check "facets series lowercase==uppercase" "$SER_UPPER" "$SER_LOWER"
ge "facets series groups" "$(curl -s --get "$BASE/api/facets" --data-urlencode "kind=series" --data-urlencode "lang=0" | jq '.groups | length')" 1
ge "prefix search uppercase term" "$(curl -s --get "$BASE/api/books" --data-urlencode "searchtype=b" --data-urlencode "searchterms=МАСТЕР" | jq '.total')" 1
check "GET / search found" "200" "$(code --get "$BASE/api/books" --data-urlencode "searchtype=m" --data-urlencode "searchterms=маргарита")"
ge "search total" "$(curl -s --get "$BASE/api/books" --data-urlencode "searchtype=m" --data-urlencode "searchterms=маргарита" | grep -o '"total":[0-9]*' | head -1 | cut -d: -f2)" 1
check "searchtype a authors" "200" "$(code --get "$BASE/api/books" --data-urlencode "searchtype=a" --data-urlencode "searchterms=булгаков")"

curl -s "$BASE/api/books?limit=60" >"$DATA/books.json"
UID_ANY=$(jq -r '.items[0].uid' "$DATA/books.json")
FB2_UID=$(jq -r '[.items[] | select(.ext == "fb2")][0].uid' "$DATA/books.json")
EPUB_UID=$(jq -r '[.items[] | select(.ext == "epub")][0].uid' "$DATA/books.json")
ge "covers advertised by api" "$(jq '[.items[] | select(.cover == true)] | length' "$DATA/books.json")" 1
COVER_UID=$(jq -r '[.items[] | select(.cover == true)][0].uid' "$DATA/books.json")
[ -n "$COVER_UID" ] && [ "$COVER_UID" != null ] || COVER_UID=$FB2_UID
NOCOVER_UID=$(jq -r '[.items[] | select(.cover == false)][0].uid' "$DATA/books.json")
ge "covers coverless advertised by api" "$(jq '[.items[] | select(.cover == false)] | length' "$DATA/books.json")" 1

check "book card" "200" "$(code "$BASE/api/book/$UID_ANY")"
ge "book card title length" "$(str "$BASE/api/book/$UID_ANY" title | wc -c)" 3
check "book card 404" "404" "$(code "$BASE/api/book/99999999")"
check "book annotation lazy" "200" "$(code "$BASE/api/book/$FB2_UID")"

printf '== web api content ==\n'
curl -s "$BASE/api/books?limit=60" >"$DATA/api-books.json"
MASTER_UID=$(jq -r '[.items[] | select(.title == "Мастер и Маргарита")][0].uid' "$DATA/api-books.json")
ge "api books items well-formed" "$(jq '[.items[] | select(.title != "" and .ext != "" and .uid > 0)] | length' "$DATA/api-books.json")" "$WANT_BOOKS"
check "api books search prefix" "Марс" "$(curl -s --get "$BASE/api/books" --data-urlencode "searchtype=b" --data-urlencode "searchterms=Мар" | jq -r '.items[0].title')"
check "api books search contains" "Мастер и Маргарита" "$(curl -s --get "$BASE/api/books" --data-urlencode "searchtype=m" --data-urlencode "searchterms=маргарита" | jq -r '.items[0].title')"
check "api books search author" "Война и мир" "$(curl -s --get "$BASE/api/books" --data-urlencode "searchtype=a" --data-urlencode "searchterms=Лев Толстой" | jq -r '.items[0].title')"
check "api books search series" "1" "$(curl -s --get "$BASE/api/books" --data-urlencode "searchtype=s" --data-urlencode "searchterms=Творения" | jq --argjson uid "$MASTER_UID" '[.items[] | select(.uid == $uid)] | length')"
ge "api books search genre" "$(curl -s --get "$BASE/api/books" --data-urlencode "searchtype=g" --data-urlencode "searchterms=classic" | jq -r '.total')" 2
U_FIRST=$(jq -r '.items[0].uid' "$DATA/api-books.json")
U_PAGE2=$(curl -s "$BASE/api/books?limit=2&page=2" | jq -r '.items[0].uid')
check "api books pagination distinct" "1" "$([ "$U_FIRST" != "$U_PAGE2" ] && echo 1 || echo 0)"
check "api books pagination echo" "2" "$(curl -s "$BASE/api/books?limit=2&page=2" | jq -r '.page')"
curl -s "$BASE/api/authors?limit=60" >"$DATA/api-authors.json"
ge "api authors total" "$(jq -r '.total' "$DATA/api-authors.json")" 4
ge "api authors with books" "$(jq '[.items[] | select(.book_count >= 1)] | length' "$DATA/api-authors.json")" 4
check "api authors search contains" "Лев Толстой" "$(curl -s --get "$BASE/api/authors" --data-urlencode "searchtype=m" --data-urlencode "searchterms=толстой" | jq -r '.items[0].name')"
check "api authors search exact" "1" "$(curl -s --get "$BASE/api/authors" --data-urlencode "searchtype=e" --data-urlencode "searchterms=Лев Толстой" | jq '[.items[] | select(.name == "Лев Толстой")] | length')"
curl -s "$BASE/api/series?limit=60" >"$DATA/api-series.json"
ge "api series total" "$(jq -r '.total' "$DATA/api-series.json")" 2
check "api series search prefix" "Творения" "$(curl -s --get "$BASE/api/series" --data-urlencode "searchtype=b" --data-urlencode "searchterms=Твор" | jq -r '.items[0].name')"
curl -s "$BASE/api/genres" >"$DATA/api-genres.json"
ge "api genres sections" "$(jq -r '.total' "$DATA/api-genres.json")" 1
ge "api genres section counts" "$(jq '[.items[] | select(.book_count >= 1)] | length' "$DATA/api-genres.json")" 1
curl -s "$BASE/api/catalog" >"$DATA/api-catalog.json"
check "api catalog root path" "." "$(jq -r '.cat.path' "$DATA/api-catalog.json")"
ge "api catalog root children" "$(jq '.children | length' "$DATA/api-catalog.json")" 2
ge "api catalog root books" "$(jq -r '.total_books' "$DATA/api-catalog.json")" 1
curl -s "$BASE/api/catalog?cat=scifi" >"$DATA/api-catalog-scifi.json"
check "api catalog drill path" "scifi" "$(jq -r '.cat.path' "$DATA/api-catalog-scifi.json")"
check "api catalog drill crumbs" "2" "$(jq '.breadcrumbs | length' "$DATA/api-catalog-scifi.json")"
ge "api catalog drill books" "$(jq -r '.total_books' "$DATA/api-catalog-scifi.json")" 1
check "api catalog unknown 404" "404" "$(code "$BASE/api/catalog?cat=nosuch")"
curl -s "$BASE/api/book/$MASTER_UID" >"$DATA/api-book.json"
check "api book card meta" "1" "$(jq '[.book | select(.title != "" and (.authors | length) >= 1 and .ext != "")] | length' "$DATA/api-book.json")"
check "api book card genre" "classic" "$(jq -r '.book.genres[0].slug' "$DATA/api-book.json")"
check "api book card series" "Творения" "$(jq -r '.book.series[0].ser' "$DATA/api-book.json")"
check "api book card download link" "1" "$(jq '[.book.links.download0 | select(startswith("/opds/v2/download/"))] | length' "$DATA/api-book.json")"
check "api book card convert links" "1" "$(jq '[.book.links | select(.convert_epub != null and .convert_mobi != null)] | length' "$DATA/api-book.json")"
check "api book card viewhtml link" "1" "$(jq '[.book.links.viewhtml | select(startswith("/opds/view_html/"))] | length' "$DATA/api-book.json")"
ge "api book card crumbs" "$(jq '.breadcrumbs | length' "$DATA/api-book.json")" 1
check "api book card annotation" "1" "$(jq '[.book | select(.annotation != "")] | length' "$DATA/api-book.json")"
curl -s "$BASE/api/info" >"$DATA/api-info.json"
ge "api info stat books" "$(jq -r '.stats.books' "$DATA/api-info.json")" "$WANT_BOOKS"
ge "api info stat authors" "$(jq -r '.stats.authors' "$DATA/api-info.json")" 4
ge "api info stat series" "$(jq -r '.stats.series' "$DATA/api-info.json")" 2
ge "api info stat catalogs" "$(jq -r '.stats.catalogs' "$DATA/api-info.json")" 3
check "api info converters" "true" "$(jq -r '.fb2toepub and .fb2tomobi' "$DATA/api-info.json")"
check "api info version" "1" "$(jq -r '[.version | select(. != "")] | length' "$DATA/api-info.json")"
ge "api info scripts" "$(jq '.scripts | length' "$DATA/api-info.json")" 1
check "api info random book" "1" "$(jq '[.random_book | select(.uid > 0 and .title != "")] | length' "$DATA/api-info.json")"

printf '== opds ==\n'
check "opds anon 401" "401" "$(code "$BASE/opds/v2/catalogs")"
check "opds basic" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/catalogs")"
check "opds main feed" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/")"
check "opds legacy redirect" "301" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds")"
check "opds well-known" "200" "$(code "$BASE/.well-known/opds")"
check "opds books facet" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/books")"
check "opds authors facet" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/authors")"
check "opds series facet" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/series")"
check "opds genres" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/genres")"
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/search/books/m/%D0%BC%D0%B0%D1%81%D1%82%D0%B5%D1%80" >"$DATA/feed.xml"
ge "opds feed entries" "$(grep -o '<entry>' "$DATA/feed.xml" | wc -l | tr -d ' ')" 1
ge "opds feed download link" "$(grep -o '/opds/v2/download/' "$DATA/feed.xml" | wc -l | tr -d ' ')" 1
ge "opds feed cover link" "$(grep -o '/opds/v2/cover/' "$DATA/feed.xml" | wc -l | tr -d ' ')" 1
ge "opds feed convert link" "$(grep -o '/opds/v2/convert/' "$DATA/feed.xml" | wc -l | tr -d ' ')" 1
check "opds search types" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/search/books")"
check "opds search books" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/search/books/m/%D0%BC%D0%B0%D1%80%D1%81")"
check "opds search authors" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/search/authors/m/%D0%B1%D1%83%D0%BB%D0%B3%D0%B0%D0%BA%D0%BE%D0%B2")"
check "opds search bad type" "404" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/search/books/zz/x")"
check "opds view_html" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/view_html/$FB2_UID/")"
check "opds view_html epub 404" "404" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/view_html/$EPUB_UID/")"
check "opds download" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/$FB2_UID/0/")"
check "opds download mime" "application/fb2+xml" "$(ctype -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/$FB2_UID/0/")"
check "opds download zip" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/$FB2_UID/1/")"
check "opds download zip type" "application/fb2+zip" "$(ctype -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/$FB2_UID/1/")"
check "opds download bad flag" "404" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/$FB2_UID/7/")"
check "opds download unknown uid" "404" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/99999999/0/")"
check "opds convert epub" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/epub/")"
check "opds convert epub type" "application/epub+zip" "$(ctype -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/epub/")"
check "opds convert mobi" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/mobi/")"
check "opds convert non-fb2 404" "404" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$EPUB_UID/epub/")"
check "opds convert bad format 404" "404" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/pdf/")"
check "opds v2 thumb" "200" "$(code -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/thumb/$COVER_UID/")"
check "opds thumb" "200" "$(code "$BASE/thumb/$COVER_UID")"
check "opds thumb mime" "image/jpeg" "$(ctype "$BASE/thumb/$COVER_UID")"
check "opds cover" "200" "$(code "$BASE/cover/$COVER_UID")"
check "opds thumb unknown 404" "404" "$(code "$BASE/thumb/99999999")"
check "opds cover unknown 404" "404" "$(code "$BASE/cover/99999999")"
check "opds thumb coverless 200" "200" "$(code "$BASE/thumb/$NOCOVER_UID")"
check "opds thumb coverless mime" "image/jpeg" "$(ctype "$BASE/thumb/$NOCOVER_UID")"
check "opds thumb coverless jpeg bytes" "ffd8ff" "$(magic 3 "$BASE/thumb/$NOCOVER_UID")"
check "opds cover coverless 404" "404" "$(code "$BASE/cover/$NOCOVER_UID")"

printf '== opds content ==\n'
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/books" >"$DATA/opds-books.xml"
check "opds books feed language" "1" "$(grep -c -e 'Cyrillic' "$DATA/opds-books.xml")"
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/books/1/" >"$DATA/opds-books-1.xml"
check "opds books facet letter M" "1" "$(grep -c '<title>М</title>' "$DATA/opds-books-1.xml")"
check "opds books facet letter V" "1" "$(grep -c '<title>В</title>' "$DATA/opds-books-1.xml")"
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/authors/1/" >"$DATA/opds-authors-1.xml"
ge "opds authors facet letters" "$(grep -o '<entry>' "$DATA/opds-authors-1.xml" | wc -l | tr -d ' ')" 1
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/series/1/" >"$DATA/opds-series-1.xml"
ge "opds series facet letters" "$(grep -o '<entry>' "$DATA/opds-series-1.xml" | wc -l | tr -d ' ')" 1
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/genres" >"$DATA/opds-genres.xml"
ge "opds genres feed entries" "$(grep -o '<entry>' "$DATA/opds-genres.xml" | wc -l | tr -d ' ')" 1
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/catalogs" >"$DATA/opds-catalogs.xml"
ge "opds catalogs feed scifi" "$(grep -c -e 'scifi' "$DATA/opds-catalogs.xml")" 1
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/catalogs/scifi/" >"$DATA/opds-catalog-scifi.xml"
ge "opds catalog scifi book" "$(grep -c -e 'Марс' "$DATA/opds-catalog-scifi.xml")" 1
curl -s -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/search/books/m/%D0%BC%D0%B0%D1%80%D1%81" >"$DATA/opds-search.xml"
check "opds search feed single entry" "1" "$(grep -o '<entry>' "$DATA/opds-search.xml" | wc -l | tr -d ' ')"
check "opds download fb2 bytes" "3c3f786d" "$(magic 4 -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/$FB2_UID/0/")"
check "opds download zip bytes" "504b" "$(magic 2 -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/download/$FB2_UID/1/")"
check "opds convert epub bytes" "504b" "$(magic 2 -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/epub/")"
check "opds convert mobi bytes" "424f4f4b4d4f4249" "$(magic 8 -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/mobi/")"
check "opds thumb jpeg bytes" "ffd8ff" "$(magic 3 "$BASE/thumb/$COVER_UID")"
check "opds cover jpeg bytes" "ffd8ff" "$(magic 3 "$BASE/cover/$COVER_UID")"

printf '== converter failure ==\n'
printf '#!/bin/sh\nexit 3\n' >/usr/local/bin/fb2tofail.sh
chmod +x /usr/local/bin/fb2tofail.sh
JAR_FAIL=$DATA/fail.txt
curl -s -c "$JAR_FAIL" -H 'Content-Type: application/json' \
	-d "{\"username\":\"$E2E_USER\",\"password\":\"$E2E_PASS\"}" \
	-o /dev/null "$BASE/api/login"
curl -s -b "$JAR_FAIL" -X PUT -H 'Content-Type: application/json' \
	-d '{"key":"GOSOPDS_FB2TOEPUB","value":"/usr/local/bin/fb2tofail.sh"}' \
	-o /dev/null "$BASE/api/admin/settings"
check "convert failing converter 404" "404" "$(code -b "$JAR_FAIL" -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/epub/")"
curl -s -b "$JAR_FAIL" -X PUT -H 'Content-Type: application/json' \
	-d '{"key":"GOSOPDS_FB2TOEPUB","value":"/usr/local/bin/fb2toepub.sh"}' \
	-o /dev/null "$BASE/api/admin/settings"
check "convert restored" "200" "$(code -b "$JAR_FAIL" -u "$E2E_USER:$E2E_PASS" "$BASE/opds/v2/convert/$FB2_UID/epub/")"

printf '== auth and shelves ==\n'
check "login bad password" "401" "$(code -X POST -H 'Content-Type: application/json' -d '{"username":"admin","password":"wrong"}' "$BASE/api/login")"
rm -f "$JAR"
check "login" "200" "$(code -c "$JAR" -X POST -H 'Content-Type: application/json' -d "{\"username\":\"$E2E_USER\",\"password\":\"$E2E_PASS\"}" "$BASE/api/login")"
check "session" "200" "$(code -b "$JAR" "$BASE/api/session")"
check "session anonymous" "200" "$(code "$BASE/api/session")"
check "shelves anon 401" "401" "$(code -X POST -H 'Content-Type: application/json' -d "{\"uid\":$UID_ANY}" "$BASE/api/shelves")"
check "shelves list" "200" "$(code -b "$JAR" "$BASE/api/shelves")"
check "shelf add" "200" "$(code -b "$JAR" -X POST -H 'Content-Type: application/json' -d "{\"uid\":$UID_ANY}" "$BASE/api/shelves")"
curl -s -b "$JAR" "$BASE/api/books?searchtype=u&limit=100" >"$DATA/shelf.json"
check "shelf listed" "1" "$(jq --argjson uid "$UID_ANY" '[.items[] | select(.uid == $uid and .on_shelf == true)] | length' "$DATA/shelf.json")"
check "shelf auto from convert" "1" "$(jq --argjson uid "$FB2_UID" '[.items[] | select(.uid == $uid and .on_shelf == true)] | length' "$DATA/shelf.json")"
check "shelf remove" "200" "$(code -b "$JAR" -X DELETE "$BASE/api/shelves/$UID_ANY")"
check "shelf removed" "0" "$(curl -s -b "$JAR" "$BASE/api/books?searchtype=u&limit=100" | jq --argjson uid "$UID_ANY" '[.items[] | select(.uid == $uid)] | length')"
check "shelf clear" "200" "$(code -b "$JAR" -X POST "$BASE/api/shelves/clear")"
check "shelf empty" "0" "$(curl -s -b "$JAR" "$BASE/api/books?searchtype=u&limit=100" | jq '[.items[] | select(.on_shelf == true)] | length')"

printf '== admin ==\n'
check "admin anon 401" "401" "$(code "$BASE/api/admin/settings")"
check "admin settings" "200" "$(code -b "$JAR" "$BASE/api/admin/settings")"
check "admin books" "200" "$(code -b "$JAR" "$BASE/api/admin/books")"
check "admin catalog" "200" "$(code -b "$JAR" "$BASE/api/admin/catalog")"
check "admin users" "200" "$(code -b "$JAR" "$BASE/api/admin/users")"
check "admin user item GET 405" "405" "$(code -b "$JAR" "$BASE/api/admin/users/$E2E_USER")"
check "admin unknown user DELETE 404" "404" "$(code -b "$JAR" -X DELETE "$BASE/api/admin/users/nosuchuser")"
check "admin create user" "200" "$(code -b "$JAR" -X POST -H 'Content-Type: application/json' -d '{"username":"e2euser","password":"secret1"}' "$BASE/api/admin/users")"
check "admin new user listed" "1" "$(curl -s -b "$JAR" "$BASE/api/admin/users" | jq '[.items[] | select(.username == "e2euser")] | length')"
check "admin new user duplicate 409" "409" "$(code -b "$JAR" -X POST -H 'Content-Type: application/json' -d '{"username":"e2euser","password":"secret1"}' "$BASE/api/admin/users")"
check "admin new user login" "200" "$(code -X POST -H 'Content-Type: application/json' -d '{"username":"e2euser","password":"secret1"}' "$BASE/api/login")"
check "admin delete user" "200" "$(code -b "$JAR" -X DELETE "$BASE/api/admin/users/e2euser")"
check "admin deleted user login 401" "401" "$(code -X POST -H 'Content-Type: application/json' -d '{"username":"e2euser","password":"secret1"}' "$BASE/api/login")"
check "settings put title" "200" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_TITLE","value":"E2E Corpus"}' "$BASE/api/admin/settings")"
check "title applied" "E2E Corpus" "$(str "$BASE/api/info" title)"
check "settings bad value" "400" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_COVER_THUMB_SIZE","value":"abc"}' "$BASE/api/admin/settings")"
check "settings unknown key" "400" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_NOPE","value":"1"}' "$BASE/api/admin/settings")"
check "settings reset" "200" "$(code -b "$JAR" -X DELETE "$BASE/api/admin/settings?key=GOSOPDS_TITLE")"
check "settings reset unknown key" "400" "$(code -b "$JAR" -X DELETE "$BASE/api/admin/settings?key=GOSOPDS_NOPE")"
check "settings telebot put" "200" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_TELEBOT_BOOKSPERPAGE","value":"7"}' "$BASE/api/admin/settings")"
check "settings telebot api base put" "200" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_TELEBOT_API_BASE","value":"http://127.0.0.1:1"}' "$BASE/api/admin/settings")"
check "settings telebot token put" "200" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_TELEBOT_API_TOKEN","value":"e2e-token"}' "$BASE/api/admin/settings")"
check "settings telebot token masked" "0" "$(curl -s -b "$JAR" "$BASE/api/admin/settings" | jq '[.items[] | select(.key=="GOSOPDS_TELEBOT_API_TOKEN")][0].value | length')"
check "settings telebot empty secret rejected" "400" "$(code -b "$JAR" -X PUT -H 'Content-Type: application/json' -d '{"key":"GOSOPDS_TELEBOT_API_TOKEN","value":""}' "$BASE/api/admin/settings")"
check "settings telebot token reset" "200" "$(code -b "$JAR" -X DELETE "$BASE/api/admin/settings?key=GOSOPDS_TELEBOT_API_TOKEN")"
check "settings telebot api base reset" "200" "$(code -b "$JAR" -X DELETE "$BASE/api/admin/settings?key=GOSOPDS_TELEBOT_API_BASE")"
check "settings telebot reset" "200" "$(code -b "$JAR" -X DELETE "$BASE/api/admin/settings?key=GOSOPDS_TELEBOT_BOOKSPERPAGE")"
check "title restored" "0" "$(str "$BASE/api/info" title | grep -c 'E2E Corpus')"

printf '== spa ==\n'
check "spa root" "200" "$(code "$BASE/")"
check "spa root type" "text/html" "$(ctype "$BASE/")"
ASSET=$(curl -s "$BASE/" | grep -o '/assets/[^"]*\.js' | head -1)
check "spa asset found" "1" "$([ -n "$ASSET" ] && echo 1 || echo 0)"
check "spa asset" "200" "$(code "$BASE$ASSET")"
check "spa history fallback" "200" "$(code "$BASE/search")"
check "spa book route" "200" "$(code "$BASE/book/$UID_ANY")"
check "spa admin route" "200" "$(code "$BASE/admin")"

printf '\nE2E RESULT: passed=%d failed=%d\n' "$passed" "$failed"
if [ "$failed" -gt 0 ]; then
	tail -40 "$DATA/serve.log" || true
	exit 1
fi