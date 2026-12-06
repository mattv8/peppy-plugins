#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/run/artifacts/whatsapp"
python3 - "$root/.github/workflows/release.yml" "$work" <<'PY'
import pathlib
import sys

lines = pathlib.Path(sys.argv[1]).read_text().splitlines()
for name, filename in [
    ("Publish package release", "publish.sh"),
    ("Require Peppy revision on production", "ancestor.sh"),
    ("Check archive hashes", "hashes.sh"),
]:
    start = lines.index(f"      - name: {name}")
    start = lines.index("        run: |", start) + 1
    script = []
    for line in lines[start:]:
        if line and not line.startswith("          "):
            break
        script.append(line[10:])
    (pathlib.Path(sys.argv[2]) / filename).write_text("\n".join(script) + "\n")
PY
cat > "$work/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$MOCK_LOG"
if [[ "$*" == *'/git/ref/tags/'* ]]; then
  if [[ -f "$MOCK_STATE/tag" ]]; then exit 0; fi
  echo 'HTTP 404' >&2
  exit 1
fi
if [[ "$*" == *'--method POST'* ]]; then
  touch "$MOCK_STATE/tag"
  [[ "$SCENARIO" != after-tag ]] || exit 1
elif [[ "$*" == release\ create* ]]; then
  if [[ "$SCENARIO" == partial-draft ]]; then
    touch "$MOCK_STATE/draft"
  else
    touch "$MOCK_STATE/published"
  fi
  exit 1
fi
MOCK
chmod +x "$work/bin/gh"
cd "$work/run/artifacts/whatsapp"
printf zip > whatsapp.zip
printf source > whatsapp-connector-source.tar.gz
openssl ecparam -name prime256v1 -genkey -noout -out "$work/key.pem"
openssl pkey -in "$work/key.pem" -pubout -out "$work/run/cosign.pub"
openssl dgst -sha256 -sign "$work/key.pem" -out "$work/signature.der" whatsapp.zip
openssl base64 -A -in "$work/signature.der" -out whatsapp.zip.sig
sha256sum whatsapp.zip > whatsapp.zip.sha256
sha256sum whatsapp-connector-source.tar.gz > whatsapp-connector-source.tar.gz.sha256
export EXPECTED_ZIP_SHA256
EXPECTED_ZIP_SHA256=$(sha256sum whatsapp.zip | cut -d ' ' -f 1)
GITHUB_WORKSPACE="$work/run" RUNNER_TEMP="$work" bash "$work/hashes.sh"
if EXPECTED_ZIP_SHA256="$(printf '%064d' 0)" bash "$work/hashes.sh" > "$work/output" 2>&1; then
  echo 'mismatched build digest accepted' >&2; exit 1
fi
cd "$work/run"
export PATH="$work/bin:$PATH" MOCK_STATE="$work" MOCK_LOG="$work/log"
export RUNNER_TEMP="$work" GITHUB_WORKSPACE="$work/run" GITHUB_REPOSITORY=owner/repo
export GITHUB_SHA=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
export PEPPY_REF=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
export VERSION=0.2.0 MIN_PEPPY_VERSION=1.2.3

# Construct a local production history without a Git index.
export GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.invalid
git init --bare -q "$work/origin.git"
tree=$(git --git-dir="$work/origin.git" mktree </dev/null)
ancestor=$(echo ancestor | git --git-dir="$work/origin.git" commit-tree "$tree")
tip=$(echo tip | git --git-dir="$work/origin.git" commit-tree "$tree" -p "$ancestor")
git --git-dir="$work/origin.git" update-ref refs/heads/production "$tip"
git clone -q --no-checkout "$work/origin.git" "$work/run/peppy"
PEPPY_REF="$ancestor" bash "$work/ancestor.sh"
unrelated=$(echo unrelated | git -C "$work/run/peppy" commit-tree "$tree")
git -C "$work/run/peppy" update-ref refs/tags/origin/production "$unrelated"
PEPPY_REF="$ancestor" bash "$work/ancestor.sh"
if PEPPY_REF="$unrelated" bash "$work/ancestor.sh" > "$work/output" 2>&1; then
  echo 'unrelated Peppy revision accepted' >&2; exit 1
fi
grep -q 'must be an ancestor' "$work/output"
echo 'production ancestry: accepted ancestor, rejected unrelated commit'

# An altered build digest must fail before publishing.
if EXPECTED_ZIP_SHA256="$(printf '%064d' 0)" bash "$work/publish.sh" > "$work/output" 2>&1; then
  echo 'release accepted a mismatched build digest' >&2; exit 1
fi
grep -q 'FAILED' "$work/output"

# Flip one byte; even matching sidecar/build hashes must not bypass signature verification.
printf Zip > artifacts/whatsapp/whatsapp.zip
sha256sum artifacts/whatsapp/whatsapp.zip | sed 's@artifacts/whatsapp/@@' > artifacts/whatsapp/whatsapp.zip.sha256
bad_hash=$(cut -d ' ' -f 1 artifacts/whatsapp/whatsapp.zip.sha256)
if EXPECTED_ZIP_SHA256="$bad_hash" bash "$work/publish.sh" > "$work/output" 2>&1; then
  echo 'modified ZIP signature accepted' >&2; exit 1
fi
test -s "$work/whatsapp.zip.sig.der"
if openssl dgst -sha256 -verify "$work/run/cosign.pub" -signature "$work/whatsapp.zip.sig.der" artifacts/whatsapp/whatsapp.zip > /dev/null 2>&1; then
  echo 'modified ZIP passed signature verification' >&2; exit 1
fi
if [[ -s "$work/log" ]]; then
  echo 'signature failure reached a GitHub operation' >&2; exit 1
fi
printf zip > artifacts/whatsapp/whatsapp.zip
sha256sum artifacts/whatsapp/whatsapp.zip | sed 's@artifacts/whatsapp/@@' > artifacts/whatsapp/whatsapp.zip.sha256
echo 'signature: rejected changed ZIP'

for SCENARIO in after-tag partial-draft lost-response; do
  export SCENARIO
  rm -f "$work/tag" "$work/draft" "$work/published" "$work/log"
  if bash "$work/publish.sh" > "$work/output" 2>&1; then
    echo "$SCENARIO unexpectedly succeeded" >&2; exit 1
  fi
  test -f "$work/tag"
  case "$SCENARIO" in
    partial-draft) test -f "$work/draft" ;;
    lost-response) test -f "$work/published" ;;
  esac
  : > "$work/log"
  if bash "$work/publish.sh" > "$work/output" 2>&1; then
    echo "$SCENARIO retry unexpectedly succeeded" >&2; exit 1
  fi
  grep -q 'already exists; refusing' "$work/output"
  if grep -Eq -- '--method POST|release create' "$work/log"; then
    echo "$SCENARIO retry attempted a write" >&2; exit 1
  fi
  echo "$SCENARIO: existing tag refused without writes"
done
