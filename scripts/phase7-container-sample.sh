#!/usr/bin/env bash
set -euo pipefail
image="$1"
artifacts="${PHASE7_ARTIFACT_DIR:?Specify an evidence directory outside versioned files}"
name="db-manager-phase7-sample-$$"
cleanup() { docker rm -f -v "$name" >/dev/null 2>&1 || true; }
trap cleanup EXIT
start="$(date +%s%N)"
docker run --name "$name" -d --read-only --cap-drop ALL --security-opt no-new-privileges:true   --network none --memory 512m --cpus 1   --tmpfs /data:uid=10001,gid=10001,mode=0700 --tmpfs /tmp:size=64m   -e APP_LISTEN_ADDR=127.0.0.1:8080 -e APP_DATA_DIR=/data "$image" >/dev/null
healthy=false
for _ in $(seq 1 40); do
  if docker exec "$name" wget -qO- http://127.0.0.1:8080/api/v1/ready >/dev/null; then
    healthy=true
    break
  fi
  sleep .1
done
test "$healthy" = true
end="$(date +%s%N)"
printf 'startup_including_docker_create_ms=%s\n' "$(( (end-start)/1000000 ))" >"$artifacts/container.txt"
docker image inspect --format 'image_id={{.Id}} image_inspect_bytes={{.Size}}' "$image" >>"$artifacts/container.txt"
docker export "$name" | wc -c | awk '{print "uncompressed_rootfs_tar_bytes=" $1}' >>"$artifacts/container.txt"
docker exec "$name" awk '/^(VmRSS|VmHWM|Threads):/' /proc/1/status >>"$artifacts/container.txt"
docker stats --no-stream --format 'docker_cpu={{.CPUPerc}} docker_memory={{.MemUsage}}' "$name" >>"$artifacts/container.txt"
docker save "$image" | gzip -n | wc -c | awk '{print "gzip_docker_archive_bytes=" $1}' >>"$artifacts/container.txt"
cat "$artifacts/container.txt"
test "$(cat "$artifacts/workload-result")" = 0
