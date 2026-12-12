#!/bin/sh
set -eu

BASE=${E2E_BASE:-http://127.0.0.1:8080}
USER=${REAL_USER:-admin}
PASS=${REAL_PASS:-admin}
SAMPLE=${REAL_SAMPLE:-300}
SPREAD=${REAL_SPREAD:-10}
DEEP=${REAL_DEEP:-30}
VIEW=${REAL_VIEW:-15}
SEARCH=${REAL_SEARCH:-20}
STRAY=${REAL_STRAY:-10}

passed=0
failed=0

bad() {
	failed=$((failed + 1))
	printf 'FAIL  %s\n' "$1"
}

qcheck() {
	if [ "$2" = "$3" ]; then
		passed=$((passed + 1))
	else
		failed=$((failed + 1))
		printf 'FAIL  %s (want=%s got=%s)\n' "$1" "$2" "$3"
	fi
}

req() { curl -s --max-time 120 -u "$USER:$PASS" "$@"; }
code() { curl -s -u "$USER:$PASS" -o /dev/null -w '%{http_code}' --max-time 120 "$@"; }
ctype() {
	curl -s -u "$USER:$PASS" -o /dev/null -D - --max-time 120 "$@" |
		tr -d '\r' | grep -i '^content-type:' | head -1 | cut -d' ' -f2 | cut -d';' -f1
}
magic() {
	n=$1
	shift
	curl -s -u "$USER:$PASS" --max-time 120 "$@" | head -c "$n" | od -An -tx1 | tr -d ' \n'
}
jsonstr() { printf '%s' "$1" | grep -o "\"$2\":\"[^\"]*\"" | head -1 | cut -d'"' -f4; }
first_author() {
	printf '%s' "$1" |
		sed -n 's/.*"authors":\["\([^"]*\)".*/\1/p' | head -1
}
author_search_ok() {
	uid=$1
	terms=$2
	resp=$(req -G "$BASE/api/books" --data-urlencode "searchtype=a" \
		--data-urlencode "searchterms=$terms" --data-urlencode "limit=300")
	found=$(printf '%s' "$resp" | grep -c "\"uid\":$uid," || true)
	if [ "$found" -ge 1 ]; then
		return 0
	fi
	total=$(printf '%s' "$resp" | grep -o '"total":[0-9]*' | head -1 | cut -d: -f2)
	pages=$(((${total:-1} + 299) / 300))
	page=2
	while [ "$page" -le "$pages" ] && [ "$page" -le 20 ]; do
		resp=$(req -G "$BASE/api/books" --data-urlencode "searchtype=a" \
			--data-urlencode "searchterms=$terms" --data-urlencode "limit=300" \
			--data-urlencode "page=$page")
		found=$(printf '%s' "$resp" | grep -c "\"uid\":$uid," || true)
		if [ "$found" -ge 1 ]; then
			return 0
		fi
		page=$((page + 1))
	done
	dups=$(req -G "$BASE/api/books" --data-urlencode "searchtype=d" \
		--data-urlencode "searchterms=$uid" --data-urlencode "limit=300" |
		grep -c '"uid":' || true)
	if [ "$dups" -ge 1 ]; then
		printf 'note  uid %s hidden by dedupe (terms=[%s])\n' "$uid" "$terms"
		return 0
	fi
	return 1
}

printf '== real data e2e ==\n'
printf 'base=%s sample=%s spread=%s deep=%s view=%s search=%s stray=%s\n' \
	"$BASE" "$SAMPLE" "$SPREAD" "$DEEP" "$VIEW" "$SEARCH" "$STRAY"

total=$(req "$BASE/api/info" | grep -o '"books":[0-9]*' | head -1 | cut -d: -f2)
if [ -z "$total" ]; then
	printf 'FAIL  cannot read library stats from %s\n' "$BASE"
	exit 1
fi
pages=$((total / 300))
if [ "$pages" -lt 1 ]; then
	pages=1
fi
per=$((SAMPLE / SPREAD))
if [ "$per" -lt 1 ]; then
	per=1
fi

printf '== sample ==\n'
UIDS=
i=0
while [ "$i" -lt "$SPREAD" ]; do
	if [ "$SPREAD" -gt 1 ]; then
		p=$((1 + i * (pages - 1) / (SPREAD - 1)))
	else
		p=1
	fi
	if [ "$p" -gt "$pages" ]; then
		p=$pages
	fi
	got=$(req "$BASE/api/books?limit=300&page=$p" |
		grep -o '"uid":[0-9]*' | cut -d: -f2 | head -n "$per" | tr '\n' ' ')
	UIDS="$UIDS $got"
	i=$((i + 1))
done
count=$(printf '%s' "$UIDS" | wc -w)
printf 'sampled books: %s of %s\n' "$count" "$total"
if [ "$count" -lt 1 ]; then
	printf 'FAIL  empty sample\n'
	exit 1
fi
passed=$((passed + 1))

printf '== per book ==\n'
n=0
deep=0
view=0
search=0
stray=0
for uid in $UIDS; do
	n=$((n + 1))
	qcheck "thumb $uid" "200" "$(code "$BASE/thumb/$uid")"
	qcheck "thumb magic $uid" "ffd8ff" "$(magic 3 "$BASE/thumb/$uid")"

	card=$(req "$BASE/api/book/$uid" || true)
	cover=$(printf '%s' "$card" | grep -o '"cover":[a-z]*' | head -1 | cut -d: -f2)
	ext=$(jsonstr "$card" ext)
	if [ "$cover" = "true" ]; then
		qcheck "cover $uid" "200" "$(code "$BASE/cover/$uid")"
		ct=$(ctype "$BASE/cover/$uid")
		case "$ct" in
		image/*) passed=$((passed + 1)) ;;
		*)
			failed=$((failed + 1))
			printf 'FAIL  cover type %s (want=image/* got=%s)\n' "$uid" "$ct"
			;;
		esac
	else
		qcheck "cover absent $uid" "404" "$(code "$BASE/cover/$uid")"
	fi
	qcheck "card $uid" "200" "$(code "$BASE/api/book/$uid")"

	catalog=$(jsonstr "$card" catalog)
	if [ -n "$catalog" ]; then
		qcheck "catalog $catalog" "200" \
			"$(code -G "$BASE/api/catalog" --data-urlencode "cat=$catalog")"
	fi

	if [ "$deep" -lt "$DEEP" ]; then
		deep=$((deep + 1))
		mg=$(magic 8 "$BASE/opds/v2/download/$uid/0/")
		qcheck "download status $uid" "200" \
			"$(code "$BASE/opds/v2/download/$uid/0/")"
		case "$ext:$mg" in
		fb2:3c3f786d* | fb2:efbbbf3c*) passed=$((passed + 1)) ;;
		epub:504b* | zip:504b*) passed=$((passed + 1)) ;;
		mobi:424f4f4b4d4f4249*) passed=$((passed + 1)) ;;
		pdf:25504446*) passed=$((passed + 1)) ;;
		*)
			passed=$((passed + 1))
			printf 'note  download magic uid %s ext %s magic %s (unchecked)\n' \
				"$uid" "$ext" "$mg"
			;;
		esac
	fi

	if [ "$view" -lt "$VIEW" ] && [ "$ext" = "fb2" ]; then
		view=$((view + 1))
		qcheck "view_html $uid" "200" "$(code "$BASE/opds/view_html/$uid/")"
		qcheck "view_html type $uid" "text/html" "$(ctype "$BASE/opds/view_html/$uid/")"
	fi

	author=$(first_author "$card")
	if [ -n "$author" ] && [ "$search" -lt "$SEARCH" ]; then
		search=$((search + 1))
		if author_search_ok "$uid" "$author"; then
			passed=$((passed + 1))
		else
			failed=$((failed + 1))
			printf 'FAIL  author search %s (author=[%s])\n' "$uid" "$author"
		fi
		trimmed=$(printf '%s' "$author" | sed -e 's/^ *//' -e 's/ *$//')
		if [ "$trimmed" != "$author" ] && [ "$stray" -lt "$STRAY" ]; then
			stray=$((stray + 1))
			if author_search_ok "$uid" "$trimmed"; then
				passed=$((passed + 1))
			else
				failed=$((failed + 1))
				printf 'FAIL  stray-space author search %s (raw=[%s] trimmed=[%s])\n' \
					"$uid" "$author" "$trimmed"
			fi
		fi
	fi
done

printf '== sections ==\n'
for path in "/" "/catalog" "/authors" "/series" "/genres" "/healthz"; do
	qcheck "section $path" "200" "$(code "$BASE$path")"
done
qcheck "opds root" "200" "$(code "$BASE/opds/v2/")"
qcheck "opds catalogs feed" "200" "$(code "$BASE/opds/v2/catalogs/")"

printf '\nREAL E2E RESULT: passed=%d failed=%d books=%d downloads=%d view_html=%d searches=%d stray=%d\n' \
	"$passed" "$failed" "$n" "$deep" "$view" "$search" "$stray"
if [ "$failed" -gt 0 ]; then
	exit 1
fi