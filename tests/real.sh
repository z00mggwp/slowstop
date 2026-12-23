#!/usr/bin/env bash
# Starts real containers, asks slowstop, and then stops them and measures. Everything is named slowstop-test-*
set -uo pipefail
cd "$(dirname "$0")/.."
T=$(mktemp -d); P=slowstop-test; FAILED=0
clean() { docker ps -aq --filter "name=^$P-" | xargs -r docker rm -f > /dev/null; }
trap clean EXIT; clean
start() { # name, then what docker run gets
  local n=$1; shift
  docker run -d --stop-timeout 6 --name "$P-$n" "$@" > /dev/null 2> "$T/$n.err" || { echo "FAIL cannot start $n"; cat "$T/$n.err"; FAILED=1; }
}
JS='require("http").createServer((q, r) => r.end("x")).listen(8000)'
cat > "$T/entry.sh" <<'S'
#!/bin/sh
echo prepare
"$@"
echo done
S
cat > "$T/good.sh" <<'S'
#!/bin/sh
exec "$@"
S
cat > "$T/trap-wait.sh" <<'S'
#!/bin/bash
trap 'exit 0' TERM
sleep 1000 & wait $!
S
cat > "$T/trap-front.sh" <<'S'
#!/bin/bash
trap 'exit 0' TERM
sleep 1000
S
chmod +x "$T"/*.sh; V="-v $T:/t:ro"
while read -r image; do docker pull -q "$image" > /dev/null & done <<< "nginx:alpine
redis:alpine
postgres:alpine
httpd:alpine
node:alpine
python:3.13-alpine
ruby:alpine
php:cli-alpine
debian:stable-slim
eclipse-temurin:21-jre-alpine
busybox:1.37"
wait

start nginx nginx:alpine
start redis redis:alpine
start postgres -e POSTGRES_PASSWORD=x postgres:alpine
start httpd httpd:alpine
start node node:alpine node -e "$JS"
start node-init --init node:alpine node -e "$JS"
start node-handler node:alpine node -e "$JS; process.on('SIGTERM', () => process.exit(0))"
start python python:3.13-alpine python -m http.server
start python-int --stop-signal SIGINT python:3.13-alpine python -m http.server
start python-init --init python:3.13-alpine python -m http.server
start ruby ruby:alpine ruby -e 'sleep'
start php php:cli-alpine php -S 0.0.0.0:80
start sh-form python:3.13-alpine sh -c 'python -m http.server 80; echo end'
start sh-exec redis:alpine sh -c 'echo start; exec redis-server --port 7000'
start entry $V --entrypoint /t/entry.sh redis:alpine redis-server --port 7000
start entry-good $V --entrypoint /t/good.sh redis:alpine redis-server --port 7000
start loop debian:stable-slim bash -c 'while true; do sleep 1; done'
start loop-init --init debian:stable-slim bash -c 'while true; do sleep 1; done'
start tail debian:stable-slim tail -f /dev/null
start shell -it debian:stable-slim bash
start shell-hup -it --stop-signal SIGHUP debian:stable-slim bash
start trap-wait $V debian:stable-slim /t/trap-wait.sh
start trap-front $V debian:stable-slim /t/trap-front.sh
start kill --stop-signal SIGKILL debian:stable-slim sleep 1000
start hostpid --pid host debian:stable-slim sleep 1000
sleep 6

names=$(docker ps --filter "name=^$P-" --format '{{.Names}}' | sort)
echo "$(wc -w <<< "$names") containers"
./slowstop $names > "$T/said"; cat "$T/said"
./slowstop --json $names > "$T/direct.json" || { echo "FAIL json"; FAILED=1; }
./slowstop --json --use-helper $names > "$T/helper.json" || { echo "FAIL helper"; FAILED=1; }
diff <(jq -S . "$T/direct.json") <(jq -S . "$T/helper.json") || { echo "FAIL the helper sees something else"; FAILED=1; }
./slowstop --fail $names > /dev/null; [ $? = 1 ] || { echo "FAIL --fail"; FAILED=1; }
./slowstop --fail $P-nginx > /dev/null || { echo "FAIL --fail with a good one"; FAILED=1; }

for n in $names; do
  ( a=$(date +%s%N); docker stop "$n" > /dev/null; b=$(date +%s%N); echo $(( (b - a) / 1000000 )) > "$T/$n.ms" ) &
done
wait
echo; echo "container  slowstop says  measured"
for n in $names; do
  said=$(jq -r --arg n "$n" '.[] | select(.container == $n) | .verdict' "$T/direct.json"); ms=$(cat "$T/$n.ms"); ok=ok
  [ "$said" = stops ] && [ "$ms" -ge 5000 ] && ok=WRONG
  [ "$said" = waits ] && [ "$ms" -lt 6000 ] && ok=WRONG
  [ -n "$said" ] || ok=WRONG
  [ $ok = ok ] || FAILED=1
  printf '%-28s %-8s %6d ms  %s\n' "$n" "$said" "$ms" "$ok"
done

# The next time it knows how long the last stop took
docker start $P-python $P-redis > /dev/null; sleep 2
./slowstop $P-python $P-redis | tee "$T/again"
grep -q 'was killed after 6' "$T/again" || { echo "FAIL the last stop of python"; FAILED=1; }
grep -q 'Last time it took [0-3]\.' "$T/again" || { echo "FAIL the last stop of redis"; FAILED=1; }
[ $FAILED = 0 ] && echo "ALL GOOD"
exit $FAILED
