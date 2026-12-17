#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"
version="${DB_MANAGER_RELEASE_VERSION:-1.0.0-rc.1}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]]; then
  echo "Expected a version such as 1.0.0-rc.1" >&2
  exit 2
fi
artifacts="${PHASE8_ARTIFACT_DIR:?Set an output directory outside tracked source files}"
mkdir -p "$artifacts"
artifacts="$(realpath "$artifacts")"
case "$artifacts" in
  "$ROOT_DIR/.afk"|"$ROOT_DIR/.afk"/*) ;;
  "$ROOT_DIR"|"$ROOT_DIR"/*) echo "Place package artifacts outside the Git checkout or under .afk" >&2; exit 2 ;;
esac
scratch="$(mktemp -d)"
builder="db-manager-release-${scratch##*/}"
builder="${builder,,}"
archive="$artifacts/db-manager-${version}.oci.tar"
archive_tmp="$artifacts/.db-manager-${version}-${builder}.tar"
chmod 0755 "$scratch"
umask 077
scanner="${PHASE8_TRIVY_IMAGE:-aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36}"
status=0
volume="$builder-state"
scanner_volume="$builder-trivy"
container="$builder-smoke"
revision="$(git rev-parse HEAD)"
if [[ -n "$(git status --porcelain)" ]]; then
  revision="${revision}-dirty"
fi

cleanup() {
  docker rm -f -v "$container" >/dev/null 2>&1 || true
  docker volume rm "$volume" "$scanner_volume" >/dev/null 2>&1 || true
  docker image rm "$builder:amd64" "$builder:arm64" >/dev/null 2>&1 || true
  docker buildx rm "$builder" >/dev/null 2>&1 || true
  rm -rf "$scratch"
  rm -f "$archive_tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

rm -f "$artifacts/SHA256SUMS" "$artifacts/SHA256SUMS.sig"

docker buildx create --name "$builder" --driver docker-container >/dev/null
args=(--builder "$builder" --build-arg "APP_BUILD_VERSION=$version" --build-arg "APP_BUILD_REVISION=$revision")
BUILDX_METADATA_PROVENANCE=min docker buildx build "${args[@]}" \
  --platform linux/amd64,linux/arm64 --provenance=mode=min \
  --sbom=generator=docker/buildkit-syft-scanner:stable-1@sha256:a190379321cf51fba8c284a1834555b55e7bf58d577d574db23370461defc430 \
  -t "db-manager:$version" --metadata-file "$artifacts/build-metadata.json" \
  --output "type=oci,dest=$archive_tmp" .
mv -f "$archive_tmp" "$archive"
tar -xOf "$archive" index.json >"$artifacts/oci-index.json"

mkdir -p "$artifacts/licenses"
cp LICENSE "$artifacts/licenses/LICENSE"
go list -m -json all >"$artifacts/go-modules.json"
npm --prefix web ls --omit=dev --all --json >"$artifacts/web-dependencies.json"

# Derive test archives from the candidate's exact config and layers.
python3 - "$archive" "$scratch" "$builder" "$version" <<'PYTHON'
import hashlib
import io
import json
from pathlib import Path
import sys
import tarfile

archive, scratch, builder, version = sys.argv[1:]
platforms = {"amd64", "arm64"}
with tarfile.open(archive) as candidate:
    def member(name):
        return candidate.extractfile(name).read()

    def blob(descriptor):
        digest = descriptor["digest"]
        algorithm, value = digest.split(":", 1)
        if algorithm != "sha256" or len(value) != 64:
            raise ValueError(f"Unsupported OCI descriptor {digest}")
        name = f"blobs/sha256/{value}"
        data = member(name)
        if len(data) != descriptor["size"] or hashlib.sha256(data).hexdigest() != value:
            raise ValueError(f"OCI content mismatch for {digest}")
        return name, data

    def index(manifests):
        for descriptor in manifests:
            _, data = blob(descriptor)
            document = json.loads(data)
            if "manifests" in document:
                yield from index(document["manifests"])
            else:
                yield descriptor, document

    documents = list(index(json.loads(member("index.json"))["manifests"]))
    targets = {
        item[0].get("platform", {}).get("architecture"): item
        for item in documents
        if item[0].get("platform", {}).get("os") == "linux"
    }
    if targets.keys() != platforms:
        raise ValueError(f"Unexpected candidate platforms: {targets.keys()}")
    for arch, (descriptor, manifest) in targets.items():
        attested_types = set()
        for ref, attestation in documents:
            annotations = ref.get("annotations", {})
            if annotations.get("vnd.docker.reference.digest") != descriptor["digest"]:
                continue
            for layer in attestation["layers"]:
                _, attestation_data = blob(layer)
                attested_types.add(json.loads(attestation_data)["predicateType"])
        if not any("spdx" in item for item in attested_types) or not any("slsa.dev/provenance/" in item for item in attested_types):
            raise ValueError(f"Missing provenance or SBOM for {arch}: {attested_types}")

        def add(output, name, data):
            entry = tarfile.TarInfo(name)
            entry.size = len(data)
            output.addfile(entry, io.BytesIO(data))

        config_name, config_data = blob(manifest["config"])
        config = json.loads(config_data)
        if (config["os"], config["architecture"]) != ("linux", arch):
            raise ValueError(f"Wrong config platform for {descriptor['digest']}")
        if config["config"]["Labels"]["org.opencontainers.image.version"] != version:
            raise ValueError(f"Incorrect package version for {arch}")
        destination = Path(scratch) / f"{arch}.tar"
        with tarfile.open(destination, "w") as output:
            add(output, config_name, config_data)
            layers = []
            for layer in manifest["layers"]:
                name, data = blob(layer)
                add(output, name, data)
                layers.append(name)
            manifest_json = [{"Config": config_name, "RepoTags": [f"{builder}:{arch}"], "Layers": layers}]
            add(output, "manifest.json", json.dumps(manifest_json).encode())
        destination.chmod(0o644)
        print(f"Validated OCI manifest linux/{arch} {descriptor['digest']}", flush=True)
PYTHON

docker volume create "$scanner_volume" >/dev/null
docker run --rm -v "$scanner_volume:/cache" "$scanner" image \
  --cache-dir /cache --download-db-only --skip-version-check --no-progress

for arch in amd64 arm64; do
  image="$builder:$arch"
  docker load --input "$scratch/$arch.tar" >/dev/null
  docker volume create "$volume" >/dev/null
  for attempt in first restart; do
    docker run --name "$container" --rm --platform "linux/$arch" --network none --read-only \
      --cap-drop ALL --security-opt no-new-privileges:true --tmpfs /tmp:size=32m \
      -v "$volume:/data" -e APP_LISTEN_ADDR=127.0.0.1:8080 -e APP_DATA_DIR=/data \
      --entrypoint sh "$image" -eu -c '
        test "$(id -u)" = 10001
        test -r /etc/ssl/certs/ca-certificates.crt
        if command -v node >/dev/null; then exit 1; fi
        if [ "$1" = restart ]; then test -s /data/app.db; fi
        /usr/local/bin/db-manager >/tmp/server.log 2>&1 &
        process=$!
        for n in $(seq 1 60); do
          if body="$(wget -qO- http://127.0.0.1:8080/api/v1/health 2>/dev/null)" &&
             printf "%s" "$body" | grep -F "\"version\":\"$2\"" >/dev/null &&
             wget -qO /dev/null http://127.0.0.1:8080/api/v1/ready; then
            kill -TERM "$process"
            wait "$process"
            exit 0
          fi
          sleep .25
        done
        cat /tmp/server.log
        exit 1
      ' sh "$attempt" "$version"
  done
  docker volume rm "$volume" >/dev/null
  if ! docker run --rm --network none -v "$scratch:/evidence:ro" \
    -v "$scanner_volume:/cache" "$scanner" image \
    --input "/evidence/$arch.tar" --cache-dir /cache --skip-db-update \
    --scanners vuln --severity HIGH,CRITICAL \
    --skip-version-check --exit-code 1 --format json >"$artifacts/image-${arch}-vulnerabilities.json"; then
    status=1
  fi
done

(
  cd "$artifacts"
  sha256sum "db-manager-${version}.oci.tar" oci-index.json build-metadata.json \
    go-modules.json web-dependencies.json licenses/LICENSE \
    image-{amd64,arm64}-vulnerabilities.json >SHA256SUMS
  sha256sum -c SHA256SUMS
)
if [[ "$status" == 0 && -n "${PHASE8_SIGNING_KEY_FILE:-}" ]]; then
  openssl pkeyutl -sign -rawin -inkey "$PHASE8_SIGNING_KEY_FILE" -in "$artifacts/SHA256SUMS" -out "$artifacts/SHA256SUMS.sig"
fi
exit "$status"
