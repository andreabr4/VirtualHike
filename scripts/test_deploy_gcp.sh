#!/usr/bin/env bash
# Tests unitarios para scripts/deploy_gcp.sh.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
DEPLOY_SCRIPT="${SCRIPT_DIR}/deploy_gcp.sh"

TMP_TEST_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_TEST_DIR"' EXIT

pass_count=0
assert_eq() {
  local expected="$1"
  local actual="$2"
  local label="$3"
  if [[ "$expected" != "$actual" ]]; then
    echo "FAIL: ${label} (esperado='${expected}', actual='${actual}')" >&2
    exit 1
  fi
}

pass() {
  pass_count=$((pass_count + 1))
  echo "PASS: $1"
}

# 1. Validación de sintaxis
bash -n "$DEPLOY_SCRIPT"
pass "syntax check (bash -n)"

# Cargar funciones del script
# shellcheck source=/dev/null
source "$DEPLOY_SCRIPT"

# 2. parse_env_file
cat > "${TMP_TEST_DIR}/.env" <<'EOF'
# comentario

FOO=bar
QUOTED="hello world"
SINGLE='abc=123'
export EXPORTED=val
INVALID_LINE
EOF
assert_eq "bar" "$(parse_env_file "${TMP_TEST_DIR}/.env" "FOO")" "parse FOO"
assert_eq "hello world" "$(parse_env_file "${TMP_TEST_DIR}/.env" "QUOTED")" "parse QUOTED"
assert_eq "abc=123" "$(parse_env_file "${TMP_TEST_DIR}/.env" "SINGLE")" "parse SINGLE"
assert_eq "val" "$(parse_env_file "${TMP_TEST_DIR}/.env" "EXPORTED")" "parse EXPORTED"
assert_eq "" "$(parse_env_file "${TMP_TEST_DIR}/.env" "MISSING")" "parse MISSING"
pass "parse_env_file"

# 3. create_source_tarball en backend/ y frontend/
for component in backend frontend; do
  tar_path="${TMP_TEST_DIR}/${component}.tar.gz"
  create_source_tarball "${REPO_ROOT}/${component}" "$tar_path"
  listing="$(tar -tzf "$tar_path")"
  if ! grep -qxE '(\./)?Dockerfile' <<<"$listing"; then
    echo "FAIL: falta Dockerfile en tarball de ${component}" >&2
    exit 1
  fi
  if grep -qE '(^|/)node_modules(/|$)' <<<"$listing"; then
    echo "FAIL: node_modules incluido en tarball de ${component}" >&2
    exit 1
  fi
  if grep -qE '(^|/)\.git(/|$)' <<<"$listing"; then
    echo "FAIL: .git incluido en tarball de ${component}" >&2
    exit 1
  fi
done
pass "create_source_tarball (backend & frontend)"

# 4. sign_rs256_jwt + verificación real con openssl
priv_pem="${TMP_TEST_DIR}/priv.pem"
pub_pem="${TMP_TEST_DIR}/pub.pem"
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$priv_pem" >/dev/null 2>&1
openssl pkey -in "$priv_pem" -pubout -out "$pub_pem" >/dev/null 2>&1

jwt="$(sign_rs256_jwt "deployer@test-proj.iam.gserviceaccount.com" "$priv_pem" "https://oauth2.googleapis.com/token" 1700000000)"
IFS='.' read -r h_b64 c_b64 s_b64 <<<"$jwt"
[[ -n "$h_b64" && -n "$c_b64" && -n "$s_b64" ]]

b64url_decode() {
  local s="$1"
  local rem=$(( ${#s} % 4 ))
  if (( rem == 2 )); then s="${s}=="; elif (( rem == 3 )); then s="${s}="; fi
  printf '%s' "$s" | tr '_-' '/+' | base64 -d
}

header_json="$(b64url_decode "$h_b64")"
claims_json="$(b64url_decode "$c_b64")"
assert_eq "RS256" "$(jq -r '.alg' <<<"$header_json")" "jwt alg"
assert_eq "deployer@test-proj.iam.gserviceaccount.com" "$(jq -r '.iss' <<<"$claims_json")" "jwt iss"
assert_eq "1700003600" "$(jq -r '.exp' <<<"$claims_json")" "jwt exp"

sig_bin="${TMP_TEST_DIR}/sig.bin"
b64url_decode "$s_b64" > "$sig_bin"
printf '%s.%s' "$h_b64" "$c_b64" | openssl dgst -sha256 -verify "$pub_pem" -signature "$sig_bin" >/dev/null
pass "sign_rs256_jwt + openssl verify"

# 5. build_cloud_run_service_body
svc_json="$(build_cloud_run_service_body \
  "virtualhike-run@demo.iam.gserviceaccount.com" \
  "demo:europe-west1:virtualhike-db" \
  "europe-west1-docker.pkg.dev/demo/virtualhike/frontend:abc" \
  "europe-west1-docker.pkg.dev/demo/virtualhike/backend:abc" \
  "https://virtualhike-xyz.a.run.app/" \
  "12345.apps.googleusercontent.com")"

jq -e '
  .ingress == "INGRESS_TRAFFIC_ALL" and
  .template.serviceAccount == "virtualhike-run@demo.iam.gserviceaccount.com" and
  .template.volumes[0].cloudSqlInstance.instances[0] == "demo:europe-west1:virtualhike-db" and
  (.template.containers | map(.name) == ["frontend", "backend"]) and
  (.template.containers[0].ports[0].containerPort == 8080) and
  (.template.containers[0].dependsOn == ["backend"]) and
  (.template.containers[1].startupProbe.httpGet == {path: "/ping", port: 8081}) and
  (.template.containers[1].env | map(select(.name == "APP_URL"))[0].value == "https://virtualhike-xyz.a.run.app") and
  (.template.containers[1].env | map(select(.name == "GOOGLE_REDIRECT_URL"))[0].value == "https://virtualhike-xyz.a.run.app/api/auth/google/callback") and
  (.template.containers[1].env | map(select(.name == "DATABASE_URL"))[0].valueSource.secretKeyRef == {secret: "vh-database-url", version: "latest"}) and
  (.template.containers[1].env | map(select(.name == "GOOGLE_CLIENT_SECRET"))[0].valueSource.secretKeyRef == {secret: "vh-google-client-secret", version: "latest"}) and
  (.template.containers[1].env | map(select(.name == "SESSION_SECRET"))[0].valueSource.secretKeyRef == {secret: "vh-session-secret", version: "latest"})
' <<<"$svc_json" >/dev/null
pass "build_cloud_run_service_body"

# 6. merge_iam_binding (idempotente)
base_policy='{"version":1,"etag":"Bw==","bindings":[{"role":"roles/viewer","members":["user:a@example.com"]}]}'
m1="$(merge_iam_binding "$base_policy" "roles/cloudsql.client" "serviceAccount:sa@p.iam.gserviceaccount.com")"
assert_eq "true" "$(jq -r '.changed' <<<"$m1")" "merge changed=true"
assert_eq "Bw==" "$(jq -r '.policy.etag' <<<"$m1")" "merge preserves etag"
assert_eq "2" "$(jq -r '.policy.bindings | length' <<<"$m1")" "merge binding count"

p1="$(jq -c '.policy' <<<"$m1")"
m2="$(merge_iam_binding "$p1" "roles/cloudsql.client" "serviceAccount:sa@p.iam.gserviceaccount.com")"
assert_eq "false" "$(jq -r '.changed' <<<"$m2")" "merge idempotent changed=false"
pass "merge_iam_binding"

# 6b. remove_iam_binding (idempotente y elimina bindings vacíos)
rm_base='{"version":1,"etag":"Bw==","bindings":[{"role":"roles/viewer","members":["user:a@example.com"]},{"role":"roles/cloudsql.client","members":["serviceAccount:sa1@p.iam.gserviceaccount.com"]}]}'
r1="$(remove_iam_binding "$rm_base" "roles/cloudsql.client" "serviceAccount:sa1@p.iam.gserviceaccount.com")"
assert_eq "true" "$(jq -r '.changed' <<<"$r1")" "remove sole member changed=true"
assert_eq "Bw==" "$(jq -r '.policy.etag' <<<"$r1")" "remove preserves etag"
assert_eq "1" "$(jq -r '.policy.bindings | length' <<<"$r1")" "remove drops empty binding"

rm_two='{"version":1,"etag":"Cw==","bindings":[{"role":"roles/cloudsql.client","members":["serviceAccount:sa1@p.iam.gserviceaccount.com","serviceAccount:sa2@p.iam.gserviceaccount.com"]}]}'
r2="$(remove_iam_binding "$rm_two" "roles/cloudsql.client" "serviceAccount:sa1@p.iam.gserviceaccount.com")"
assert_eq "true" "$(jq -r '.changed' <<<"$r2")" "remove one of two changed=true"
assert_eq "1" "$(jq -r '.policy.bindings[0].members | length' <<<"$r2")" "remove keeps remaining member"
assert_eq "serviceAccount:sa2@p.iam.gserviceaccount.com" "$(jq -r '.policy.bindings[0].members[0]' <<<"$r2")" "remove remaining member value"

r3="$(remove_iam_binding "$(jq -c '.policy' <<<"$r2")" "roles/cloudsql.client" "serviceAccount:missing@p.iam.gserviceaccount.com")"
assert_eq "false" "$(jq -r '.changed' <<<"$r3")" "remove missing member changed=false"
pass "remove_iam_binding"

# 7. generate_db_password
pw="$(generate_db_password)"
if [[ ! "$pw" =~ ^[A-Za-z0-9]{24}$ ]]; then
  echo "FAIL: generate_db_password no generó 24 caracteres alfanuméricos: '${pw}'" >&2
  exit 1
fi
pass "generate_db_password"

# 8. CLI --list-steps, --dry-run, --destroy --dry-run y validación de flags
list_out="$("$DEPLOY_SCRIPT" --list-steps)"
for s in "${STEPS[@]}"; do
  grep -q "$s" <<<"$list_out"
done

mock_key="${TMP_TEST_DIR}/mock-key.json"
jq -cn '{
  type: "service_account",
  project_id: "demo-project",
  client_email: "deployer@demo-project.iam.gserviceaccount.com",
  private_key: "-----BEGIN PRIVATE KEY-----\nMOCK\n-----END PRIVATE KEY-----\n"
}' > "$mock_key"

dry_out="$("$DEPLOY_SCRIPT" --dry-run --key "$mock_key")"
grep -q "demo-project" <<<"$dry_out"

destroy_dry_out="$("$DEPLOY_SCRIPT" --destroy --dry-run --key "$mock_key")"
grep -q "virtualhike-db" <<<"$destroy_dry_out"
grep -q "demo-project-virtualhike-deploy" <<<"$destroy_dry_out"
grep -q "virtualhike-run@demo-project.iam.gserviceaccount.com" <<<"$destroy_dry_out"

if "$DEPLOY_SCRIPT" --destroy --steps db --key "$mock_key" >/dev/null 2>&1; then
  echo "FAIL: --destroy --steps db debería fallar" >&2
  exit 1
fi
pass "CLI --list-steps, --dry-run, --destroy --dry-run and conflict check"

echo ""
echo "ALL ${pass_count} TESTS PASSED"
