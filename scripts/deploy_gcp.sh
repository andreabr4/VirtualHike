#!/usr/bin/env bash
# Despliega VirtualHike en GCP usando solo APIs REST (sin gcloud, Docker ni psql).
#
# Requisitos locales:
#   - bash 4+, curl, jq, openssl, tar, base64
#   - Una clave JSON de Service Account (por defecto ./gcp-key.json)
#
# Uso habitual:
#   ./scripts/deploy_gcp.sh --dry-run
#   ./scripts/deploy_gcp.sh
#   ./scripts/deploy_gcp.sh --steps build,deploy,verify
#   ./scripts/deploy_gcp.sh --from-step db
#   ./scripts/deploy_gcp.sh --destroy --dry-run
#   ./scripts/deploy_gcp.sh --destroy

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

STEPS=(
  "apis"
  "iam"
  "bucket"
  "db"
  "secrets"
  "registry"
  "build"
  "deploy"
  "verify"
)

REQUIRED_APIS=(
  "run.googleapis.com"
  "sqladmin.googleapis.com"
  "artifactregistry.googleapis.com"
  "cloudbuild.googleapis.com"
  "secretmanager.googleapis.com"
  "storage.googleapis.com"
  "cloudresourcemanager.googleapis.com"
  "iam.googleapis.com"
)

SECRET_DB_URL="vh-database-url"
SECRET_GOOGLE_CLIENT_SECRET="vh-google-client-secret"
SECRET_SESSION_SECRET="vh-session-secret"
PLACEHOLDER_APP_URL="https://placeholder.run.app"

# Estado global de ejecución
TMP_DIR=""
ACCESS_TOKEN=""
TOKEN_EXPIRES_AT=0
HTTP_STATUS=""
HTTP_BODY=""

KEY_CLIENT_EMAIL=""
KEY_PROJECT_ID=""
KEY_TOKEN_URI=""

CONNECTION_NAME=""
SQL_SA_EMAIL=""
GENERATED_DB_PASSWORD=""
IMAGE_TAG="latest"
FINAL_APP_URL=""

# ---------------------------------------------------------------------------
# Utilidades generales
# ---------------------------------------------------------------------------

die() {
  echo "" >&2
  echo "ERROR: $*" >&2
  exit 1
}

step_description() {
  case "$1" in
    apis)     echo "Habilita las APIs necesarias de GCP mediante Service Usage" ;;
    iam)      echo "Crea la Service Account de runtime y asigna roles/cloudsql.client" ;;
    bucket)   echo "Crea el bucket de Cloud Storage para artefactos y scripts SQL" ;;
    db)       echo "Crea Cloud SQL PostgreSQL 17, BD, usuario e importa esquema y rutas" ;;
    secrets)  echo "Crea los secretos en Secret Manager y da acceso al runtime" ;;
    registry) echo "Crea el repositorio Docker en Artifact Registry" ;;
    build)    echo "Empaqueta backend/frontend y los construye en Cloud Build" ;;
    deploy)   echo "Despliega Cloud Run multi-container (frontend + backend) y lo hace público" ;;
    verify)   echo "Comprueba /api/routes y muestra los valores de OAuth" ;;
    *)        echo "Paso desconocido" ;;
  esac
}

is_valid_step() {
  local needle="$1" s
  for s in "${STEPS[@]}"; do
    if [[ "$s" == "$needle" ]]; then
      return 0
    fi
  done
  return 1
}

cleanup() {
  if [[ -n "$TMP_DIR" && -d "$TMP_DIR" ]]; then
    rm -rf "$TMP_DIR"
  fi
}

init_tmp_dir() {
  if [[ -z "$TMP_DIR" ]]; then
    TMP_DIR="$(mktemp -d)"
    chmod 700 "$TMP_DIR"
    trap cleanup EXIT
  fi
}

require_tools() {
  local tool missing=()
  for tool in curl jq openssl tar base64; do
    if ! command -v "$tool" >/dev/null 2>&1; then
      missing+=("$tool")
    fi
  done
  if (( ${#missing[@]} > 0 )); then
    die "Faltan herramientas requeridas en el PATH: ${missing[*]}"
  fi
}

b64url() {
  base64 | tr -d '\r\n' | tr '+/' '-_' | tr -d '='
}

urlencode() {
  jq -rn --arg v "$1" '$v | @uri'
}

generate_db_password() {
  # Captura la salida completa antes de recortar para evitar SIGPIPE con pipefail.
  local raw
  raw="$(openssl rand -base64 64 | tr -dc 'A-Za-z0-9')"
  printf '%s\n' "${raw:0:24}"
}

generate_session_secret() {
  openssl rand 32 | b64url
}

trim() {
  local s="$1"
  s="${s#"${s%%[![:space:]]*}"}"
  s="${s%"${s##*[![:space:]]}"}"
  printf '%s' "$s"
}

parse_env_file() {
  local env_path="$1"
  local target_key="$2"
  [[ -f "$env_path" ]] || return 0

  local raw_line line key val found=""
  while IFS= read -r raw_line || [[ -n "$raw_line" ]]; do
    raw_line="${raw_line%$'\r'}"
    line="$(trim "$raw_line")"
    [[ -z "$line" || "$line" == \#* ]] && continue
    if [[ "$line" == export\ * ]]; then
      line="$(trim "${line#export }")"
    fi
    [[ "$line" != *=* ]] && continue
    key="$(trim "${line%%=*}")"
    val="$(trim "${line#*=}")"
    if (( ${#val} >= 2 )); then
      if [[ "${val:0:1}" == '"' && "${val: -1}" == '"' ]]; then
        val="${val:1:${#val}-2}"
      elif [[ "${val:0:1}" == "'" && "${val: -1}" == "'" ]]; then
        val="${val:1:${#val}-2}"
      fi
    fi
    if [[ "$key" == "$target_key" ]]; then
      found="$val"
    fi
  done < "$env_path"

  printf '%s' "$found"
}

# ---------------------------------------------------------------------------
# Autenticación OAuth2 (Service Account JWT RS256)
# ---------------------------------------------------------------------------

load_key_metadata() {
  local key_path="$1"
  if [[ ! -f "$key_path" ]]; then
    die "No se encontró el archivo de clave: $key_path
Descarga la clave JSON de tu Service Account y guárdala ahí (o usa --key / GCP_KEY_FILE)."
  fi
  if ! jq -e . "$key_path" >/dev/null 2>&1; then
    die "El archivo de clave $key_path no es JSON válido."
  fi

  KEY_CLIENT_EMAIL="$(jq -r '.client_email // empty' "$key_path")"
  KEY_PROJECT_ID="$(jq -r '.project_id // empty' "$key_path")"
  KEY_TOKEN_URI="$(jq -r '.token_uri // "https://oauth2.googleapis.com/token"' "$key_path")"
  local has_pk
  has_pk="$(jq -r '.private_key // empty' "$key_path")"

  local missing=()
  [[ -z "$KEY_CLIENT_EMAIL" ]] && missing+=("client_email")
  [[ -z "$KEY_PROJECT_ID" ]] && missing+=("project_id")
  [[ -z "$has_pk" ]] && missing+=("private_key")
  if (( ${#missing[@]} > 0 )); then
    die "Al archivo de clave $key_path le faltan campos obligatorios: ${missing[*]}"
  fi
}

sign_rs256_jwt() {
  local client_email="$1"
  local private_key_pem_file="$2"
  local token_uri="$3"
  local now_epoch="${4:-$(date +%s)}"
  local exp_epoch=$((now_epoch + 3600))
  local scope="https://www.googleapis.com/auth/cloud-platform"

  local header_b64 claims_b64 signing_input sig_b64
  header_b64="$(jq -cn '{alg:"RS256",typ:"JWT"}' | tr -d '\n' | b64url)"
  claims_b64="$(
    jq -cn \
      --arg iss "$client_email" \
      --arg scope "$scope" \
      --arg aud "$token_uri" \
      --argjson iat "$now_epoch" \
      --argjson exp "$exp_epoch" \
      '{iss:$iss,scope:$scope,aud:$aud,iat:$iat,exp:$exp}' \
    | tr -d '\n' | b64url
  )"
  signing_input="${header_b64}.${claims_b64}"
  sig_b64="$(printf '%s' "$signing_input" | openssl dgst -sha256 -sign "$private_key_pem_file" | b64url)"
  printf '%s.%s\n' "$signing_input" "$sig_b64"
}

# Debe llamarse en el shell principal (no dentro de $(...)) para conservar el caché.
ensure_access_token() {
  init_tmp_dir
  local now
  now="$(date +%s)"
  if [[ -n "$ACCESS_TOKEN" ]] && (( now < TOKEN_EXPIRES_AT - 300 )); then
    return 0
  fi

  local pem_file="$TMP_DIR/sa.pem"
  local resp_file="$TMP_DIR/token.json"
  (
    umask 077
    jq -r '.private_key' "$KEY_FILE" > "$pem_file"
  )
  chmod 600 "$pem_file"

  local jwt status
  jwt="$(sign_rs256_jwt "$KEY_CLIENT_EMAIL" "$pem_file" "$KEY_TOKEN_URI" "$now")"
  rm -f "$pem_file"

  status="$(
    curl -sS -o "$resp_file" -w '%{http_code}' \
      -X POST "$KEY_TOKEN_URI" \
      --data-urlencode "grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer" \
      --data-urlencode "assertion=${jwt}"
  )" || die "Error de red al obtener el token OAuth2."

  if [[ "$status" != 2* ]]; then
    local body
    body="$(cat "$resp_file")"
    die "No se pudo obtener access token (HTTP $status): $(format_gcp_error "$body")"
  fi

  ACCESS_TOKEN="$(jq -r '.access_token // empty' "$resp_file")"
  if [[ -z "$ACCESS_TOKEN" ]]; then
    die "Respuesta inesperada de OAuth2 sin access_token: $(cat "$resp_file")"
  fi
  local expires_in
  expires_in="$(jq -r '.expires_in // 3600' "$resp_file")"
  TOKEN_EXPIRES_AT=$((now + expires_in))
}

# ---------------------------------------------------------------------------
# Cliente HTTP REST de GCP y pollers
# ---------------------------------------------------------------------------

format_gcp_error() {
  local raw="${1:-}"
  if [[ -z "$raw" ]]; then
    echo "Error sin cuerpo en la respuesta"
    return 0
  fi
  if jq -e . >/dev/null 2>&1 <<<"$raw"; then
    local parsed
    parsed="$(
      jq -r '
        if (.error | type) == "object" then
          [
            (.error.status // empty),
            (.error.message // empty),
            (if .error.details then "details=" + (.error.details | tojson) else empty end)
          ] | join(" - ")
        elif (.error | type) == "string" then
          if .error_description then "\(.error): \(.error_description)" else .error end
        else
          empty
        end
      ' <<<"$raw"
    )"
    if [[ -n "$parsed" ]]; then
      echo "$parsed"
      return 0
    fi
  fi
  echo "$raw"
}

gcp_request() {
  local method="$1"
  local url="$2"
  local json_body="${3-}"

  ensure_access_token
  local resp_file="$TMP_DIR/resp.body"

  if [[ -n "$json_body" ]]; then
    local req_file="$TMP_DIR/req.body"
    printf '%s' "$json_body" > "$req_file"
    HTTP_STATUS="$(
      curl -sS --max-time 60 -o "$resp_file" -w '%{http_code}' \
        -X "$method" "$url" \
        -H "Authorization: Bearer ${ACCESS_TOKEN}" \
        -H "Accept: application/json" \
        -H "Content-Type: application/json" \
        --data-binary "@${req_file}"
    )" || die "Error de red llamando a $method $url"
  else
    HTTP_STATUS="$(
      curl -sS --max-time 60 -o "$resp_file" -w '%{http_code}' \
        -X "$method" "$url" \
        -H "Authorization: Bearer ${ACCESS_TOKEN}" \
        -H "Accept: application/json"
    )" || die "Error de red llamando a $method $url"
  fi

  HTTP_BODY="$(cat "$resp_file")"
}

gcp_request_ok() {
  local method="$1"
  local url="$2"
  local json_body="${3-}"
  gcp_request "$method" "$url" "$json_body"
  if [[ "$HTTP_STATUS" != 2* ]]; then
    die "HTTP ${HTTP_STATUS} en ${method} ${url}: $(format_gcp_error "$HTTP_BODY")"
  fi
}

gcp_upload() {
  local url="$1"
  local file_path="$2"
  local content_type="$3"

  ensure_access_token
  local resp_file="$TMP_DIR/resp.body"
  HTTP_STATUS="$(
    curl -sS --max-time 180 -o "$resp_file" -w '%{http_code}' \
      -X POST "$url" \
      -H "Authorization: Bearer ${ACCESS_TOKEN}" \
      -H "Accept: application/json" \
      -H "Content-Type: ${content_type}" \
      --data-binary "@${file_path}"
  )" || die "Error de red subiendo archivo a $url"

  HTTP_BODY="$(cat "$resp_file")"
  if [[ "$HTTP_STATUS" != 2* ]]; then
    die "HTTP ${HTTP_STATUS} subiendo ${file_path}: $(format_gcp_error "$HTTP_BODY")"
  fi
}

is_transient_status() {
  case "$1" in
    400|403|429|500|502|503|504) return 0 ;;
    *) return 1 ;;
  esac
}

retry_request_ok() {
  local label="$1"
  local method="$2"
  local url="$3"
  local json_body="${4-}"
  local max_attempts=6
  local attempt delay

  for (( attempt = 1; attempt <= max_attempts; attempt++ )); do
    gcp_request "$method" "$url" "$json_body"
    if [[ "$HTTP_STATUS" == 2* ]]; then
      return 0
    fi
    if ! is_transient_status "$HTTP_STATUS" || (( attempt == max_attempts )); then
      die "HTTP ${HTTP_STATUS} en ${label}: $(format_gcp_error "$HTTP_BODY")"
    fi
    delay=$((4 * attempt))
    echo "  Reintentando ${label} tras error transitorio (HTTP ${HTTP_STATUS}); intento ${attempt}/${max_attempts}, esperando ${delay}s..."
    sleep "$delay"
  done
}

poll_lro() {
  local op_url="$1"
  local label="$2"
  local timeout="${3:-600}"
  local interval="${4:-5}"
  local deadline=$(( $(date +%s) + timeout ))

  while true; do
    gcp_request_ok "GET" "$op_url"
    if [[ "$(jq -r '.done // false' <<<"$HTTP_BODY")" == "true" ]]; then
      local has_err
      has_err="$(jq -r 'if .error then "yes" else "no" end' <<<"$HTTP_BODY")"
      if [[ "$has_err" == "yes" ]]; then
        die "Falló ${label}: $(jq -c '.error' <<<"$HTTP_BODY")"
      fi
      return 0
    fi
    if (( $(date +%s) >= deadline )); then
      die "Tiempo agotado (${timeout}s) esperando ${label}."
    fi
    sleep "$interval"
  done
}

poll_sql_op() {
  local project="$1"
  local op_name="$2"
  local label="$3"
  local timeout="${4:-900}"
  local interval="${5:-10}"
  local url="https://sqladmin.googleapis.com/v1/projects/$(urlencode "$project")/operations/$(urlencode "$op_name")"
  local deadline=$(( $(date +%s) + timeout ))

  while true; do
    gcp_request_ok "GET" "$url"
    local status
    status="$(jq -r '.status // empty' <<<"$HTTP_BODY")"
    if [[ "$status" == "DONE" ]]; then
      local has_err
      has_err="$(jq -r 'if .error then "yes" else "no" end' <<<"$HTTP_BODY")"
      if [[ "$has_err" == "yes" ]]; then
        die "Falló ${label}: $(jq -c '.error' <<<"$HTTP_BODY")"
      fi
      return 0
    fi
    if (( $(date +%s) >= deadline )); then
      die "Tiempo agotado (${timeout}s) esperando ${label} (último estado: ${status})."
    fi
    sleep "$interval"
  done
}

poll_build() {
  local project="$1"
  local region="$2"
  local build_id="$3"
  local label="$4"
  local timeout="${5:-1200}"
  local interval="${6:-10}"
  local url="https://cloudbuild.googleapis.com/v1/projects/$(urlencode "$project")/locations/$(urlencode "$region")/builds/$(urlencode "$build_id")"
  local deadline=$(( $(date +%s) + timeout ))
  local last_status=""

  while true; do
    gcp_request_ok "GET" "$url"
    local status log_url
    status="$(jq -r '.status // empty' <<<"$HTTP_BODY")"
    log_url="$(jq -r '.logUrl // "(sin logUrl)"' <<<"$HTTP_BODY")"
    if [[ "$status" != "$last_status" ]]; then
      echo "  [${label}] estado: ${status}"
      last_status="$status"
    fi
    case "$status" in
      SUCCESS)
        return 0
        ;;
      FAILURE|INTERNAL_ERROR|TIMEOUT|CANCELLED)
        die "Build ${label} terminó en estado ${status}. Logs: ${log_url}"
        ;;
    esac
    if (( $(date +%s) >= deadline )); then
      die "Tiempo agotado (${timeout}s) esperando build ${label}. Logs: ${log_url}"
    fi
    sleep "$interval"
  done
}

# ---------------------------------------------------------------------------
# Helpers puros (fáciles de testear)
# ---------------------------------------------------------------------------

merge_iam_binding() {
  local policy_json="$1"
  local role="$2"
  local member="$3"
  [[ -z "$policy_json" ]] && policy_json='{}'

  jq -cn \
    --argjson policy "$policy_json" \
    --arg role "$role" \
    --arg member "$member" \
    '
    ($policy.bindings // []) as $bindings |
    ([range(0; $bindings | length) | select($bindings[.].role == $role and ($bindings[.].condition == null))] | first) as $idx |
    if $idx == null then
      {
        changed: true,
        policy: ($policy + {bindings: ($bindings + [{role: $role, members: [$member]}])})
      }
    elif (($bindings[$idx].members // []) | index($member)) != null then
      {
        changed: false,
        policy: ($policy + {bindings: $bindings})
      }
    else
      {
        changed: true,
        policy: ($policy + {bindings: ($bindings | .[$idx].members = ((.[$idx].members // []) + [$member]))})
      }
    end
    '
}

remove_iam_binding() {
  local policy_json="$1"
  local role="$2"
  local member="$3"
  [[ -z "$policy_json" ]] && policy_json='{}'

  jq -cn \
    --argjson policy "$policy_json" \
    --arg role "$role" \
    --arg member "$member" \
    '
    ($policy.bindings // []) as $bindings |
    ([range(0; $bindings | length) | select($bindings[.].role == $role and ($bindings[.].condition == null))] | first) as $idx |
    if $idx == null then
      {
        changed: false,
        policy: ($policy + {bindings: $bindings})
      }
    elif (($bindings[$idx].members // []) | index($member)) == null then
      {
        changed: false,
        policy: ($policy + {bindings: $bindings})
      }
    else
      (($bindings[$idx].members // []) | map(select(. != $member))) as $remaining |
      (
        if ($remaining | length) == 0 then
          ($bindings[0:$idx] + $bindings[($idx + 1):])
        else
          ($bindings | .[$idx].members = $remaining)
        end
      ) as $new_bindings |
      {
        changed: true,
        policy: ($policy + {bindings: $new_bindings})
      }
    end
    '
}

create_source_tarball() {
  local src_dir="$1"
  local dest_tar_gz="$2"
  # Conserva siempre Dockerfile y .dockerignore; excluye dependencias y temporales.
  tar -czf "$dest_tar_gz" \
    --exclude='node_modules' \
    --exclude='dist' \
    --exclude='dist-ssr' \
    --exclude='.git' \
    --exclude='tmp' \
    --exclude='bin' \
    --exclude='.env' \
    --exclude='gcp-key.json' \
    --exclude='*-gcp-key.json' \
    --exclude='*.log' \
    --exclude='*.local' \
    --exclude='*.exe' \
    -C "$src_dir" .
}

build_image_tag() {
  local repo_root="$1"
  local stamp
  stamp="$(date -u +%Y%m%d%H%M%S)"
  if command -v git >/dev/null 2>&1; then
    local sha
    if sha="$(git -C "$repo_root" rev-parse --short HEAD 2>/dev/null)" && [[ -n "$sha" ]]; then
      echo "${sha}-${stamp}"
      return 0
    fi
  fi
  echo "$stamp"
}

build_cloud_run_service_body() {
  local runtime_sa_email="$1"
  local connection_name="$2"
  local frontend_image="$3"
  local backend_image="$4"
  local app_url="${5%/}"
  local google_client_id="$6"

  jq -n \
    --arg sa "$runtime_sa_email" \
    --arg conn "$connection_name" \
    --arg fe_img "$frontend_image" \
    --arg be_img "$backend_image" \
    --arg app_url "$app_url" \
    --arg redirect_url "${app_url}/api/auth/google/callback" \
    --arg client_id "$google_client_id" \
    --arg sec_db "$SECRET_DB_URL" \
    --arg sec_google "$SECRET_GOOGLE_CLIENT_SECRET" \
    --arg sec_session "$SECRET_SESSION_SECRET" \
    '{
      ingress: "INGRESS_TRAFFIC_ALL",
      template: {
        serviceAccount: $sa,
        scaling: {
          minInstanceCount: 0,
          maxInstanceCount: 3
        },
        volumes: [
          {
            name: "cloudsql",
            cloudSqlInstance: {
              instances: [$conn]
            }
          }
        ],
        containers: [
          {
            name: "frontend",
            image: $fe_img,
            ports: [
              {
                name: "http1",
                containerPort: 8080
              }
            ],
            env: [
              {name: "NGINX_PORT", value: "8080"},
              {name: "BACKEND_UPSTREAM", value: "http://127.0.0.1:8081"}
            ],
            dependsOn: ["backend"],
            resources: {
              limits: {
                cpu: "1",
                memory: "256Mi"
              }
            },
            startupProbe: {
              tcpSocket: {port: 8080},
              initialDelaySeconds: 1,
              periodSeconds: 3,
              failureThreshold: 10
            }
          },
          {
            name: "backend",
            image: $be_img,
            env: [
              {name: "PORT", value: "8081"},
              {name: "GIN_MODE", value: "release"},
              {name: "TZ", value: "UTC"},
              {name: "APP_URL", value: $app_url},
              {name: "GOOGLE_CLIENT_ID", value: $client_id},
              {name: "GOOGLE_REDIRECT_URL", value: $redirect_url},
              {
                name: "DATABASE_URL",
                valueSource: {
                  secretKeyRef: {
                    secret: $sec_db,
                    version: "latest"
                  }
                }
              },
              {
                name: "GOOGLE_CLIENT_SECRET",
                valueSource: {
                  secretKeyRef: {
                    secret: $sec_google,
                    version: "latest"
                  }
                }
              },
              {
                name: "SESSION_SECRET",
                valueSource: {
                  secretKeyRef: {
                    secret: $sec_session,
                    version: "latest"
                  }
                }
              }
            ],
            volumeMounts: [
              {
                name: "cloudsql",
                mountPath: "/cloudsql"
              }
            ],
            resources: {
              limits: {
                cpu: "1",
                memory: "512Mi"
              }
            },
            startupProbe: {
              httpGet: {
                path: "/ping",
                port: 8081
              },
              initialDelaySeconds: 2,
              periodSeconds: 3,
              failureThreshold: 20
            }
          }
        ]
      }
    }'
}

image_ref() {
  local component="$1"
  local tag="$2"
  echo "${REGION}-docker.pkg.dev/${PROJECT}/${REPO}/${component}:${tag}"
}

# ---------------------------------------------------------------------------
# Helpers de APIs específicas
# ---------------------------------------------------------------------------

secret_has_version() {
  local secret_id="$1"
  local url="https://secretmanager.googleapis.com/v1/projects/$(urlencode "$PROJECT")/secrets/$(urlencode "$secret_id")/versions/latest"
  gcp_request "GET" "$url"
  if [[ "$HTTP_STATUS" == 2* ]]; then
    local name
    name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
    [[ -n "$name" ]]
    return $?
  fi
  if [[ "$HTTP_STATUS" == "404" || "$HTTP_STATUS" == "403" ]]; then
    return 1
  fi
  die "HTTP ${HTTP_STATUS} comprobando secreto '${secret_id}': $(format_gcp_error "$HTTP_BODY")"
}

ensure_secret() {
  local secret_id="$1"
  local get_url="https://secretmanager.googleapis.com/v1/projects/$(urlencode "$PROJECT")/secrets/$(urlencode "$secret_id")"
  gcp_request "GET" "$get_url"
  if [[ "$HTTP_STATUS" == 2* ]]; then
    echo "  Secreto '${secret_id}' ya existe."
    return 0
  fi
  if [[ "$HTTP_STATUS" != "404" ]]; then
    die "HTTP ${HTTP_STATUS} leyendo secreto '${secret_id}': $(format_gcp_error "$HTTP_BODY")"
  fi

  local create_url="https://secretmanager.googleapis.com/v1/projects/$(urlencode "$PROJECT")/secrets?secretId=$(urlencode "$secret_id")"
  gcp_request_ok "POST" "$create_url" '{"replication":{"automatic":{}}}'
  echo "  Secreto '${secret_id}' creado."
}

add_secret_version() {
  local secret_id="$1"
  local value="$2"
  local url="https://secretmanager.googleapis.com/v1/projects/$(urlencode "$PROJECT")/secrets/$(urlencode "$secret_id"):addVersion"
  local encoded payload
  encoded="$(printf '%s' "$value" | base64 | tr -d '\r\n')"
  payload="$(jq -cn --arg data "$encoded" '{payload:{data:$data}}')"
  gcp_request_ok "POST" "$url" "$payload"
  echo "  Nueva versión añadida al secreto '${secret_id}'."
}

ensure_secret_accessor() {
  local secret_id="$1"
  local sa_email="$2"
  local member="serviceAccount:${sa_email}"
  local role="roles/secretmanager.secretAccessor"
  local base_url="https://secretmanager.googleapis.com/v1/projects/$(urlencode "$PROJECT")/secrets/$(urlencode "$secret_id")"

  gcp_request_ok "GET" "${base_url}:getIamPolicy"
  local merged changed updated_policy
  merged="$(merge_iam_binding "$HTTP_BODY" "$role" "$member")"
  changed="$(jq -r '.changed' <<<"$merged")"
  if [[ "$changed" != "true" ]]; then
    echo "  ${sa_email} ya tiene ${role} en '${secret_id}'."
    return 0
  fi
  updated_policy="$(jq -c '{policy: .policy}' <<<"$merged")"
  gcp_request_ok "POST" "${base_url}:setIamPolicy" "$updated_policy"
  echo "  Asignado ${role} a ${sa_email} en '${secret_id}'."
}

# ---------------------------------------------------------------------------
# Pasos de despliegue (todos idempotentes)
# ---------------------------------------------------------------------------

step_apis() {
  echo "  Habilitando ${#REQUIRED_APIS[@]} APIs en el proyecto '${PROJECT}'..."
  local body op_name done_flag
  body="$(printf '%s\n' "${REQUIRED_APIS[@]}" | jq -R . | jq -sc '{serviceIds: .}')"
  gcp_request_ok "POST" \
    "https://serviceusage.googleapis.com/v1/projects/$(urlencode "$PROJECT")/services:batchEnable" \
    "$body"
  op_name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
  done_flag="$(jq -r '.done // false' <<<"$HTTP_BODY")"
  if [[ -n "$op_name" && "$done_flag" != "true" ]]; then
    poll_lro "https://serviceusage.googleapis.com/v1/${op_name}" "habilitación de APIs" 300 5
  fi
  echo "  APIs habilitadas. Esperando 5s para propagación..."
  sleep 5
}

step_iam() {
  local sa_email="${RUNTIME_SA}@${PROJECT}.iam.gserviceaccount.com"
  local get_url="https://iam.googleapis.com/v1/projects/$(urlencode "$PROJECT")/serviceAccounts/$(urlencode "$sa_email")"
  gcp_request "GET" "$get_url"
  if [[ "$HTTP_STATUS" == 2* ]]; then
    echo "  Service Account de runtime '${sa_email}' ya existe."
  elif [[ "$HTTP_STATUS" == "404" ]]; then
    local create_body
    create_body="$(
      jq -cn --arg id "$RUNTIME_SA" '{
        accountId: $id,
        serviceAccount: {
          displayName: "VirtualHike Cloud Run Runtime",
          description: "Cuenta de servicio usada por Cloud Run para VirtualHike"
        }
      }'
    )"
    gcp_request "POST" \
      "https://iam.googleapis.com/v1/projects/$(urlencode "$PROJECT")/serviceAccounts" \
      "$create_body"
    if [[ "$HTTP_STATUS" == 2* ]]; then
      echo "  Service Account de runtime '${sa_email}' creada."
    elif [[ "$HTTP_STATUS" == "409" ]]; then
      echo "  Service Account de runtime '${sa_email}' ya existe (409)."
    else
      die "HTTP ${HTTP_STATUS} creando Service Account '${sa_email}': $(format_gcp_error "$HTTP_BODY")"
    fi
  else
    die "HTTP ${HTTP_STATUS} consultando Service Account '${sa_email}': $(format_gcp_error "$HTTP_BODY")"
  fi

  local member="serviceAccount:${sa_email}"
  local role="roles/cloudsql.client"
  local crm_base="https://cloudresourcemanager.googleapis.com/v3/projects/$(urlencode "$PROJECT")"
  gcp_request_ok "POST" "${crm_base}:getIamPolicy" '{}'

  local merged changed payload
  merged="$(merge_iam_binding "$HTTP_BODY" "$role" "$member")"
  changed="$(jq -r '.changed' <<<"$merged")"
  if [[ "$changed" != "true" ]]; then
    echo "  ${sa_email} ya tiene ${role} en el proyecto."
    return 0
  fi
  payload="$(jq -c '{policy: .policy}' <<<"$merged")"
  retry_request_ok "asignación de ${role}" "POST" "${crm_base}:setIamPolicy" "$payload"
  echo "  Asignado ${role} a ${sa_email}."
}

step_bucket() {
  gcp_request "GET" "https://storage.googleapis.com/storage/v1/b/$(urlencode "$BUCKET")"
  if [[ "$HTTP_STATUS" == 2* ]]; then
    echo "  Bucket '${BUCKET}' ya existe."
    return 0
  fi
  if [[ "$HTTP_STATUS" != "404" ]]; then
    die "HTTP ${HTTP_STATUS} comprobando bucket '${BUCKET}': $(format_gcp_error "$HTTP_BODY")"
  fi

  local upper_region body
  upper_region="$(printf '%s' "$REGION" | tr '[:lower:]' '[:upper:]')"
  body="$(
    jq -cn --arg name "$BUCKET" --arg loc "$upper_region" '{
      name: $name,
      location: $loc,
      iamConfiguration: {
        uniformBucketLevelAccess: {enabled: true}
      }
    }'
  )"
  gcp_request_ok "POST" \
    "https://storage.googleapis.com/storage/v1/b?project=$(urlencode "$PROJECT")" \
    "$body"
  echo "  Bucket '${BUCKET}' creado en ${upper_region}."
}

step_db() {
  local sql_base="https://sqladmin.googleapis.com/v1/projects/$(urlencode "$PROJECT")/instances"
  local inst_url="${sql_base}/$(urlencode "$DB_INSTANCE")"
  gcp_request "GET" "$inst_url"
  if [[ "$HTTP_STATUS" == "404" ]]; then
    echo "  Creando instancia Cloud SQL '${DB_INSTANCE}' (PostgreSQL 17, ${DB_TIER}, ${REGION}). Esto suele tardar 5-10 minutos..."
    local create_body op_name
    create_body="$(
      jq -cn \
        --arg name "$DB_INSTANCE" \
        --arg region "$REGION" \
        --arg tier "$DB_TIER" \
        '{
          name: $name,
          databaseVersion: "POSTGRES_17",
          region: $region,
          settings: {
            tier: $tier,
            edition: "ENTERPRISE",
            availabilityType: "ZONAL",
            dataDiskType: "PD_SSD",
            dataDiskSizeGb: "10",
            storageAutoResize: true,
            backupConfiguration: {enabled: true}
          }
        }'
    )"
    gcp_request_ok "POST" "$sql_base" "$create_body"
    op_name="$(jq -r '.name' <<<"$HTTP_BODY")"
    poll_sql_op "$PROJECT" "$op_name" "creación de ${DB_INSTANCE}" 1200 10
    gcp_request_ok "GET" "$inst_url"
    echo "  Instancia Cloud SQL '${DB_INSTANCE}' creada."
  elif [[ "$HTTP_STATUS" == 2* ]]; then
    echo "  Instancia Cloud SQL '${DB_INSTANCE}' ya existe."
  else
    die "HTTP ${HTTP_STATUS} consultando Cloud SQL '${DB_INSTANCE}': $(format_gcp_error "$HTTP_BODY")"
  fi

  CONNECTION_NAME="$(jq -r '.connectionName' <<<"$HTTP_BODY")"
  SQL_SA_EMAIL="$(jq -r '.serviceAccountEmailAddress' <<<"$HTTP_BODY")"
  echo "  Connection name: ${CONNECTION_NAME}"

  # Base de datos
  local dbs_url="${inst_url}/databases"
  gcp_request_ok "GET" "$dbs_url"
  if jq -e --arg db "$DB_NAME" '(.items // []) | any(.name == $db)' <<<"$HTTP_BODY" >/dev/null; then
    echo "  Base de datos '${DB_NAME}' ya existe."
  else
    local db_body op_name
    db_body="$(jq -cn --arg name "$DB_NAME" '{name: $name, charset: "UTF8"}')"
    gcp_request_ok "POST" "$dbs_url" "$db_body"
    op_name="$(jq -r '.name' <<<"$HTTP_BODY")"
    poll_sql_op "$PROJECT" "$op_name" "creación de BD ${DB_NAME}"
    echo "  Base de datos '${DB_NAME}' creada."
  fi

  # Usuario y sincronización de contraseña con Secret Manager
  local users_url="${inst_url}/users"
  gcp_request_ok "GET" "$users_url"
  local user_exists=false
  if jq -e --arg u "$DB_USER" '(.items // []) | any(.name == $u)' <<<"$HTTP_BODY" >/dev/null; then
    user_exists=true
  fi

  local has_db_secret=false
  if secret_has_version "$SECRET_DB_URL"; then
    has_db_secret=true
  fi

  if [[ "$user_exists" == "false" ]]; then
    local pw user_body op_name
    pw="$(generate_db_password)"
    user_body="$(jq -cn --arg name "$DB_USER" --arg pw "$pw" '{name: $name, password: $pw}')"
    gcp_request_ok "POST" "$users_url" "$user_body"
    op_name="$(jq -r '.name' <<<"$HTTP_BODY")"
    poll_sql_op "$PROJECT" "$op_name" "creación de usuario ${DB_USER}"
    GENERATED_DB_PASSWORD="$pw"
    echo "  Usuario '${DB_USER}' creado con contraseña aleatoria."
  elif [[ "$has_db_secret" == "false" ]]; then
    local pw user_body op_name
    pw="$(generate_db_password)"
    user_body="$(jq -cn --arg name "$DB_USER" --arg pw "$pw" '{name: $name, password: $pw}')"
    gcp_request_ok "PUT" "${users_url}?name=$(urlencode "$DB_USER")" "$user_body"
    op_name="$(jq -r '.name' <<<"$HTTP_BODY")"
    poll_sql_op "$PROJECT" "$op_name" "actualización de contraseña de ${DB_USER}"
    GENERATED_DB_PASSWORD="$pw"
    echo "  Usuario '${DB_USER}' existía pero '${SECRET_DB_URL}' no tenía versión; contraseña regenerada."
  else
    echo "  Usuario '${DB_USER}' y secreto '${SECRET_DB_URL}' ya existen; se conserva la contraseña actual."
  fi

  # Permiso de lectura en el bucket para la SA de Cloud SQL
  local bucket_iam_url="https://storage.googleapis.com/storage/v1/b/$(urlencode "$BUCKET")/iam"
  gcp_request_ok "GET" "$bucket_iam_url"
  local merged changed updated_bucket_policy
  merged="$(merge_iam_binding "$HTTP_BODY" "roles/storage.objectViewer" "serviceAccount:${SQL_SA_EMAIL}")"
  changed="$(jq -r '.changed' <<<"$merged")"
  if [[ "$changed" == "true" ]]; then
    updated_bucket_policy="$(jq -c '.policy' <<<"$merged")"
    gcp_request_ok "PUT" "$bucket_iam_url" "$updated_bucket_policy"
    echo "  Asignado roles/storage.objectViewer en '${BUCKET}' a ${SQL_SA_EMAIL}."
    echo "  Esperando 10s para propagación de IAM en Cloud Storage..."
    sleep 10
  fi

  # Subir e importar scripts SQL como DB_USER para que sea dueño de las tablas
  local import_url="${inst_url}/import"
  local filename sql_path obj_name gcs_uri import_body op_name
  for filename in "01_schema.sql" "02_seed_routes.sql"; do
    sql_path="${REPO_ROOT}/db/init/${filename}"
    [[ -f "$sql_path" ]] || die "No se encontró el archivo SQL: ${sql_path}"
    obj_name="sql/${filename}"
    gcs_uri="gs://${BUCKET}/${obj_name}"
    gcp_upload \
      "https://storage.googleapis.com/upload/storage/v1/b/$(urlencode "$BUCKET")/o?uploadType=media&name=$(urlencode "$obj_name")" \
      "$sql_path" \
      "application/sql"
    echo "  Subido ${filename} -> ${gcs_uri}"

    import_body="$(
      jq -cn \
        --arg uri "$gcs_uri" \
        --arg db "$DB_NAME" \
        --arg user "$DB_USER" \
        '{importContext: {fileType: "SQL", uri: $uri, database: $db, importUser: $user}}'
    )"
    retry_request_ok "importación de ${filename}" "POST" "$import_url" "$import_body"
    op_name="$(jq -r '.name' <<<"$HTTP_BODY")"
    poll_sql_op "$PROJECT" "$op_name" "importación de ${filename}"
    echo "  Importado ${filename} en '${DB_NAME}' como usuario '${DB_USER}'."
  done
}

step_secrets() {
  # 1. vh-database-url
  ensure_secret "$SECRET_DB_URL"
  if [[ -n "$GENERATED_DB_PASSWORD" ]]; then
    if [[ -z "$CONNECTION_NAME" ]]; then
      gcp_request_ok "GET" \
        "https://sqladmin.googleapis.com/v1/projects/$(urlencode "$PROJECT")/instances/$(urlencode "$DB_INSTANCE")"
      CONNECTION_NAME="$(jq -r '.connectionName' <<<"$HTTP_BODY")"
    fi
    local dsn
    dsn="postgres://$(urlencode "$DB_USER"):$(urlencode "$GENERATED_DB_PASSWORD")@/$(urlencode "$DB_NAME")?host=/cloudsql/${CONNECTION_NAME}&sslmode=disable"
    add_secret_version "$SECRET_DB_URL" "$dsn"
  elif ! secret_has_version "$SECRET_DB_URL"; then
    die "El secreto '${SECRET_DB_URL}' no tiene ninguna versión y no se generó contraseña en 'db'. Ejecuta '--steps db,secrets'."
  else
    echo "  Secreto '${SECRET_DB_URL}' ya tiene versión activa."
  fi

  # 2. vh-google-client-secret
  ensure_secret "$SECRET_GOOGLE_CLIENT_SECRET"
  local has_google=false
  if secret_has_version "$SECRET_GOOGLE_CLIENT_SECRET"; then
    has_google=true
  fi
  if [[ "$has_google" == "false" ]] || [[ "$UPDATE_SECRETS" == "true" && -n "$GOOGLE_CLIENT_SECRET" ]]; then
    local val="$GOOGLE_CLIENT_SECRET"
    if [[ -z "$val" ]]; then
      if [[ "$NON_INTERACTIVE" == "true" || ! -t 0 ]]; then
        die "Falta GOOGLE_CLIENT_SECRET para crear '${SECRET_GOOGLE_CLIENT_SECRET}'. Pásalo con --google-client-secret, por entorno o en .env."
      fi
      read -r -s -p "Introduce GOOGLE_CLIENT_SECRET: " val
      echo ""
      val="$(trim "$val")"
      [[ -n "$val" ]] || die "GOOGLE_CLIENT_SECRET no puede estar vacío."
    fi
    add_secret_version "$SECRET_GOOGLE_CLIENT_SECRET" "$val"
  else
    echo "  Secreto '${SECRET_GOOGLE_CLIENT_SECRET}' ya tiene versión activa."
  fi

  # 3. vh-session-secret
  ensure_secret "$SECRET_SESSION_SECRET"
  local has_session=false
  if secret_has_version "$SECRET_SESSION_SECRET"; then
    has_session=true
  fi
  if [[ "$has_session" == "false" ]] || [[ "$UPDATE_SECRETS" == "true" && -n "$SESSION_SECRET" ]]; then
    local sval="$SESSION_SECRET"
    if [[ -z "$sval" ]]; then
      sval="$(generate_session_secret)"
    fi
    add_secret_version "$SECRET_SESSION_SECRET" "$sval"
  else
    echo "  Secreto '${SECRET_SESSION_SECRET}' ya tiene versión activa."
  fi

  local runtime_sa_email="${RUNTIME_SA}@${PROJECT}.iam.gserviceaccount.com"
  local secret_id
  for secret_id in "$SECRET_DB_URL" "$SECRET_GOOGLE_CLIENT_SECRET" "$SECRET_SESSION_SECRET"; do
    ensure_secret_accessor "$secret_id" "$runtime_sa_email"
  done
}

step_registry() {
  local base_url="https://artifactregistry.googleapis.com/v1/projects/$(urlencode "$PROJECT")/locations/$(urlencode "$REGION")/repositories"
  gcp_request "GET" "${base_url}/$(urlencode "$REPO")"
  if [[ "$HTTP_STATUS" == 2* ]]; then
    echo "  Repositorio Artifact Registry '${REPO}' ya existe en ${REGION}."
    return 0
  fi
  if [[ "$HTTP_STATUS" != "404" ]]; then
    die "HTTP ${HTTP_STATUS} consultando repositorio '${REPO}': $(format_gcp_error "$HTTP_BODY")"
  fi

  gcp_request_ok "POST" "${base_url}?repositoryId=$(urlencode "$REPO")" \
    '{"format":"DOCKER","description":"Imágenes Docker de VirtualHike"}'
  local op_name done_flag
  op_name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
  done_flag="$(jq -r '.done // false' <<<"$HTTP_BODY")"
  if [[ -n "$op_name" && "$done_flag" != "true" ]]; then
    poll_lro "https://artifactregistry.googleapis.com/v1/${op_name}" "creación del repositorio ${REPO}" 300 5
  fi
  echo "  Repositorio Artifact Registry '${REPO}' creado."
}

step_build() {
  init_tmp_dir
  IMAGE_TAG="$(build_image_tag "$REPO_ROOT")"
  local builds_url="https://cloudbuild.googleapis.com/v1/projects/$(urlencode "$PROJECT")/locations/$(urlencode "$REGION")/builds"
  local deployer_sa="projects/${PROJECT}/serviceAccounts/${KEY_CLIENT_EMAIL}"

  local components=("backend" "frontend")
  local build_ids=()
  local component tar_path obj_name img_tagged img_latest build_body bid log_url

  for component in "${components[@]}"; do
    tar_path="${TMP_DIR}/${component}.tar.gz"
    create_source_tarball "${REPO_ROOT}/${component}" "$tar_path"
    obj_name="sources/${component}-${IMAGE_TAG}.tar.gz"
    gcp_upload \
      "https://storage.googleapis.com/upload/storage/v1/b/$(urlencode "$BUCKET")/o?uploadType=media&name=$(urlencode "$obj_name")" \
      "$tar_path" \
      "application/gzip"
    echo "  Subido ${component} -> gs://${BUCKET}/${obj_name}"

    img_tagged="$(image_ref "$component" "$IMAGE_TAG")"
    img_latest="$(image_ref "$component" "latest")"
    build_body="$(
      jq -cn \
        --arg bucket "$BUCKET" \
        --arg obj "$obj_name" \
        --arg img_tag "$img_tagged" \
        --arg img_latest "$img_latest" \
        --arg sa "$deployer_sa" \
        '{
          source: {storageSource: {bucket: $bucket, object: $obj}},
          steps: [
            {
              name: "gcr.io/cloud-builders/docker",
              args: ["build", "-t", $img_tag, "-t", $img_latest, "."]
            }
          ],
          images: [$img_tag, $img_latest],
          serviceAccount: $sa,
          options: {logging: "CLOUD_LOGGING_ONLY"}
        }'
    )"
    gcp_request_ok "POST" "$builds_url" "$build_body"
    bid="$(jq -r '.metadata.build.id // empty' <<<"$HTTP_BODY")"
    log_url="$(jq -r '.metadata.build.logUrl // "(sin logUrl)"' <<<"$HTTP_BODY")"
    [[ -n "$bid" ]] || die "Cloud Build no devolvió build ID para ${component}: ${HTTP_BODY}"
    echo "  Build [${component}] lanzado (id=${bid}). Logs: ${log_url}"
    build_ids+=("$bid")
  done

  # Ambos builds se ejecutan en paralelo en Cloud Build; aquí esperamos a ambos.
  local i
  for i in "${!components[@]}"; do
    poll_build "$PROJECT" "$REGION" "${build_ids[$i]}" "${components[$i]}" 1200 10
    echo "  Build [${components[$i]}] completado con éxito."
  done
}

step_deploy() {
  if [[ -z "$CONNECTION_NAME" ]]; then
    gcp_request "GET" \
      "https://sqladmin.googleapis.com/v1/projects/$(urlencode "$PROJECT")/instances/$(urlencode "$DB_INSTANCE")"
    if [[ "$HTTP_STATUS" != 2* ]]; then
      die "No se encontró la instancia Cloud SQL '${DB_INSTANCE}'. Ejecuta antes el paso 'db'."
    fi
    CONNECTION_NAME="$(jq -r '.connectionName' <<<"$HTTP_BODY")"
  fi

  local base_url="https://run.googleapis.com/v2/projects/$(urlencode "$PROJECT")/locations/$(urlencode "$REGION")/services"
  local service_url="${base_url}/$(urlencode "$SERVICE")"
  local exists=false
  local existing_uri=""

  gcp_request "GET" "$service_url"
  if [[ "$HTTP_STATUS" == 2* ]]; then
    exists=true
    existing_uri="$(jq -r '.uri // empty' <<<"$HTTP_BODY")"
    existing_uri="${existing_uri%/}"
  elif [[ "$HTTP_STATUS" != "404" ]]; then
    die "HTTP ${HTTP_STATUS} consultando servicio Cloud Run '${SERVICE}': $(format_gcp_error "$HTTP_BODY")"
  fi

  local effective_app_url
  if [[ -n "$APP_URL" ]]; then
    effective_app_url="${APP_URL%/}"
  elif [[ -n "$existing_uri" ]]; then
    effective_app_url="$existing_uri"
  else
    effective_app_url="$PLACEHOLDER_APP_URL"
  fi

  local runtime_sa_email="${RUNTIME_SA}@${PROJECT}.iam.gserviceaccount.com"
  local fe_image be_image body op_name done_flag
  fe_image="$(image_ref "frontend" "$IMAGE_TAG")"
  be_image="$(image_ref "backend" "$IMAGE_TAG")"
  body="$(build_cloud_run_service_body "$runtime_sa_email" "$CONNECTION_NAME" "$fe_image" "$be_image" "$effective_app_url" "$GOOGLE_CLIENT_ID")"

  if [[ "$exists" == "false" ]]; then
    echo "  Creando servicio Cloud Run '${SERVICE}' en ${REGION}..."
    gcp_request_ok "POST" "${base_url}?serviceId=$(urlencode "$SERVICE")" "$body"
  else
    echo "  Actualizando servicio Cloud Run '${SERVICE}' en ${REGION}..."
    gcp_request_ok "PATCH" "${service_url}?updateMask=ingress,template" "$body"
  fi

  op_name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
  done_flag="$(jq -r '.done // false' <<<"$HTTP_BODY")"
  if [[ -n "$op_name" && "$done_flag" != "true" ]]; then
    poll_lro "https://run.googleapis.com/v2/${op_name}" "despliegue de Cloud Run ${SERVICE}" 600 5
  fi

  gcp_request_ok "GET" "$service_url"
  local service_uri
  service_uri="$(jq -r '.uri // empty' <<<"$HTTP_BODY")"
  service_uri="${service_uri%/}"
  [[ -n "$service_uri" ]] || die "No se pudo obtener la URL del servicio Cloud Run desplegado."

  if [[ -z "$APP_URL" && "$effective_app_url" != "$service_uri" ]]; then
    echo "  Actualizando APP_URL y GOOGLE_REDIRECT_URL con la URL asignada: ${service_uri}"
    body="$(build_cloud_run_service_body "$runtime_sa_email" "$CONNECTION_NAME" "$fe_image" "$be_image" "$service_uri" "$GOOGLE_CLIENT_ID")"
    gcp_request_ok "PATCH" "${service_url}?updateMask=ingress,template" "$body"
    op_name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
    done_flag="$(jq -r '.done // false' <<<"$HTTP_BODY")"
    if [[ -n "$op_name" && "$done_flag" != "true" ]]; then
      poll_lro "https://run.googleapis.com/v2/${op_name}" "actualización de APP_URL en ${SERVICE}" 600 5
    fi
  fi

  FINAL_APP_URL="${APP_URL:-$service_uri}"
  FINAL_APP_URL="${FINAL_APP_URL%/}"

  # Hacer el servicio público
  gcp_request_ok "GET" "${service_url}:getIamPolicy"
  local merged changed payload
  merged="$(merge_iam_binding "$HTTP_BODY" "roles/run.invoker" "allUsers")"
  changed="$(jq -r '.changed' <<<"$merged")"
  if [[ "$changed" == "true" ]]; then
    payload="$(jq -c '{policy: .policy}' <<<"$merged")"
    gcp_request_ok "POST" "${service_url}:setIamPolicy" "$payload"
    echo "  Servicio Cloud Run configurado como público (roles/run.invoker -> allUsers)."
  else
    echo "  Servicio Cloud Run ya permitía acceso público."
  fi
}

step_verify() {
  init_tmp_dir
  if [[ -z "$FINAL_APP_URL" ]]; then
    if [[ -n "$APP_URL" ]]; then
      FINAL_APP_URL="${APP_URL%/}"
    else
      local service_url="https://run.googleapis.com/v2/projects/$(urlencode "$PROJECT")/locations/$(urlencode "$REGION")/services/$(urlencode "$SERVICE")"
      gcp_request_ok "GET" "$service_url"
      FINAL_APP_URL="$(jq -r '.uri // empty' <<<"$HTTP_BODY")"
      FINAL_APP_URL="${FINAL_APP_URL%/}"
      [[ -n "$FINAL_APP_URL" ]] || die "No se encontró la URL del servicio Cloud Run '${SERVICE}'."
    fi
  fi

  local check_url="${FINAL_APP_URL}/api/routes"
  local resp_file="$TMP_DIR/verify.json"
  local attempt status=""
  echo "  Comprobando ${check_url} ..."
  for (( attempt = 1; attempt <= 6; attempt++ )); do
    if status="$(curl -sS --max-time 30 -o "$resp_file" -w '%{http_code}' -H 'Accept: application/json' "$check_url" 2>/dev/null)"; then
      if [[ "$status" == "200" ]] && jq -e 'type == "array"' "$resp_file" >/dev/null 2>&1; then
        break
      fi
    fi
    if (( attempt == 6 )); then
      die "No se pudo verificar ${check_url} tras 6 intentos (último HTTP: ${status:-error})."
    fi
    sleep 5
  done

  local count
  count="$(jq 'length' "$resp_file")"
  echo "  OK: ${check_url} respondió HTTP 200 con ${count} rutas."
  if (( count != 5 )); then
    echo "  AVISO: se esperaban 5 rutas del seed inicial, pero se recibieron ${count}."
  fi

  echo ""
  echo "========================================================================"
  echo "DESPLIEGUE COMPLETADO"
  echo "========================================================================"
  echo "URL pública: ${FINAL_APP_URL}"
  echo ""
  echo "Último paso manual en Google Cloud Console:"
  echo "  APIs & Services -> Credentials -> tu OAuth 2.0 Client ID (Web application)"
  echo "  - Authorized JavaScript origins: ${FINAL_APP_URL}"
  echo "  - Authorized redirect URIs:      ${FINAL_APP_URL}/api/auth/google/callback"
  if [[ -z "$GOOGLE_CLIENT_ID" ]]; then
    echo ""
    echo "AVISO: GOOGLE_CLIENT_ID estaba vacío; configúralo y vuelve a ejecutar"
    echo "       './scripts/deploy_gcp.sh --steps deploy,verify' para activar el login."
  fi
  echo "========================================================================"
}

# ---------------------------------------------------------------------------
# Eliminación de recursos (--destroy, en orden inverso e idempotente)
# ---------------------------------------------------------------------------

print_destroy_plan() {
  local proj="$1"
  local deployer_info="${2:-<clave JSON>}"
  local bucket_name="${BUCKET:-${proj}-virtualhike-deploy}"
  local runtime_sa_email="${RUNTIME_SA}@${proj}.iam.gserviceaccount.com"

  echo "Recursos que se ELIMINARÁN en proyecto '${proj}' (${REGION}):"
  echo "  1. Cloud Run service:     ${SERVICE}"
  echo "  2. Artifact Registry:     ${REPO} (y todas sus imágenes Docker)"
  echo "  3. Secret Manager:        ${SECRET_DB_URL}, ${SECRET_GOOGLE_CLIENT_SECRET}, ${SECRET_SESSION_SECRET}"
  echo "  4. Cloud SQL instance:    ${DB_INSTANCE} (incluye BD '${DB_NAME}', usuario '${DB_USER}' y sus datos)"
  echo "  5. Cloud Storage bucket:  gs://${bucket_name} (y todos sus objetos/versiones)"
  echo "  6. IAM Runtime SA:        ${runtime_sa_email} (y su binding roles/cloudsql.client)"
  echo ""
  echo "NO se eliminará:"
  echo "  - Service Account deployer: ${deployer_info}"
  echo "  - APIs habilitadas en el proyecto '${proj}'"
  echo "  - Cliente OAuth 2.0 en Google Cloud Console"
}

destroy_cloud_run() {
  local url="https://run.googleapis.com/v2/projects/$(urlencode "$PROJECT")/locations/$(urlencode "$REGION")/services/$(urlencode "$SERVICE")"
  gcp_request "DELETE" "$url"
  if [[ "$HTTP_STATUS" == "404" ]]; then
    echo "  Servicio Cloud Run '${SERVICE}' no existe."
    return 0
  fi
  if [[ "$HTTP_STATUS" != 2* ]]; then
    die "HTTP ${HTTP_STATUS} eliminando servicio Cloud Run '${SERVICE}': $(format_gcp_error "$HTTP_BODY")"
  fi
  local op_name done_flag
  op_name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
  done_flag="$(jq -r '.done // false' <<<"$HTTP_BODY")"
  if [[ -n "$op_name" && "$done_flag" != "true" ]]; then
    poll_lro "https://run.googleapis.com/v2/${op_name}" "eliminación de Cloud Run ${SERVICE}" 600 5
  fi
  echo "  Servicio Cloud Run '${SERVICE}' eliminado."
}

destroy_registry() {
  local url="https://artifactregistry.googleapis.com/v1/projects/$(urlencode "$PROJECT")/locations/$(urlencode "$REGION")/repositories/$(urlencode "$REPO")"
  gcp_request "DELETE" "$url"
  if [[ "$HTTP_STATUS" == "404" ]]; then
    echo "  Repositorio Artifact Registry '${REPO}' no existe."
    return 0
  fi
  if [[ "$HTTP_STATUS" != 2* ]]; then
    die "HTTP ${HTTP_STATUS} eliminando repositorio '${REPO}': $(format_gcp_error "$HTTP_BODY")"
  fi
  local op_name done_flag
  op_name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
  done_flag="$(jq -r '.done // false' <<<"$HTTP_BODY")"
  if [[ -n "$op_name" && "$done_flag" != "true" ]]; then
    poll_lro "https://artifactregistry.googleapis.com/v1/${op_name}" "eliminación del repositorio ${REPO}" 600 5
  fi
  echo "  Repositorio Artifact Registry '${REPO}' eliminado."
}

destroy_secrets() {
  local secret_id url
  for secret_id in "$SECRET_DB_URL" "$SECRET_GOOGLE_CLIENT_SECRET" "$SECRET_SESSION_SECRET"; do
    url="https://secretmanager.googleapis.com/v1/projects/$(urlencode "$PROJECT")/secrets/$(urlencode "$secret_id")"
    gcp_request "DELETE" "$url"
    if [[ "$HTTP_STATUS" == "404" ]]; then
      echo "  Secreto '${secret_id}' no existe."
    elif [[ "$HTTP_STATUS" == 2* ]]; then
      echo "  Secreto '${secret_id}' eliminado."
    else
      die "HTTP ${HTTP_STATUS} eliminando secreto '${secret_id}': $(format_gcp_error "$HTTP_BODY")"
    fi
  done
}

destroy_db() {
  local url="https://sqladmin.googleapis.com/v1/projects/$(urlencode "$PROJECT")/instances/$(urlencode "$DB_INSTANCE")"
  gcp_request "DELETE" "$url"
  if [[ "$HTTP_STATUS" == "404" ]]; then
    echo "  Instancia Cloud SQL '${DB_INSTANCE}' no existe."
    return 0
  fi
  if [[ "$HTTP_STATUS" != 2* ]]; then
    die "HTTP ${HTTP_STATUS} eliminando Cloud SQL '${DB_INSTANCE}': $(format_gcp_error "$HTTP_BODY")"
  fi
  local op_name
  op_name="$(jq -r '.name // empty' <<<"$HTTP_BODY")"
  if [[ -n "$op_name" ]]; then
    poll_sql_op "$PROJECT" "$op_name" "eliminación de ${DB_INSTANCE}" 1200 10
  fi
  echo "  Instancia Cloud SQL '${DB_INSTANCE}' eliminada."
}

destroy_bucket() {
  local bucket_url="https://storage.googleapis.com/storage/v1/b/$(urlencode "$BUCKET")"
  gcp_request "GET" "$bucket_url"
  if [[ "$HTTP_STATUS" == "404" ]]; then
    echo "  Bucket '${BUCKET}' no existe."
    return 0
  fi
  if [[ "$HTTP_STATUS" != 2* ]]; then
    die "HTTP ${HTTP_STATUS} comprobando bucket '${BUCKET}': $(format_gcp_error "$HTTP_BODY")"
  fi

  local page_token="" list_url items_raw gen obj_name del_url deleted=0
  while true; do
    list_url="${bucket_url}/o?versions=true"
    if [[ -n "$page_token" ]]; then
      list_url="${list_url}&pageToken=$(urlencode "$page_token")"
    fi
    gcp_request_ok "GET" "$list_url"
    items_raw="$(jq -r '.items[]? | "\(.generation)\t\(.name)"' <<<"$HTTP_BODY")"
    page_token="$(jq -r '.nextPageToken // empty' <<<"$HTTP_BODY")"

    if [[ -n "$items_raw" ]]; then
      while IFS=$'\t' read -r gen obj_name; do
        [[ -n "$obj_name" ]] || continue
        del_url="${bucket_url}/o/$(urlencode "$obj_name")?generation=$(urlencode "$gen")"
        gcp_request "DELETE" "$del_url"
        if [[ "$HTTP_STATUS" == 2* ]]; then
          deleted=$((deleted + 1))
        elif [[ "$HTTP_STATUS" != "404" ]]; then
          die "HTTP ${HTTP_STATUS} eliminando objeto '${obj_name}' de '${BUCKET}': $(format_gcp_error "$HTTP_BODY")"
        fi
      done <<<"$items_raw"
    fi

    [[ -z "$page_token" ]] && break
  done
  echo "  Objetos/versiones eliminados de '${BUCKET}': ${deleted}."

  gcp_request "DELETE" "$bucket_url"
  if [[ "$HTTP_STATUS" == "404" ]]; then
    echo "  Bucket '${BUCKET}' ya no existe."
  elif [[ "$HTTP_STATUS" == 2* ]]; then
    echo "  Bucket '${BUCKET}' eliminado."
  else
    die "HTTP ${HTTP_STATUS} eliminando bucket '${BUCKET}': $(format_gcp_error "$HTTP_BODY")"
  fi
}

destroy_iam() {
  local sa_email="${RUNTIME_SA}@${PROJECT}.iam.gserviceaccount.com"
  local member="serviceAccount:${sa_email}"
  local role="roles/cloudsql.client"
  local crm_base="https://cloudresourcemanager.googleapis.com/v3/projects/$(urlencode "$PROJECT")"

  gcp_request_ok "POST" "${crm_base}:getIamPolicy" '{}'
  local merged changed payload
  merged="$(remove_iam_binding "$HTTP_BODY" "$role" "$member")"
  changed="$(jq -r '.changed' <<<"$merged")"
  if [[ "$changed" == "true" ]]; then
    payload="$(jq -c '{policy: .policy}' <<<"$merged")"
    retry_request_ok "eliminación de ${role}" "POST" "${crm_base}:setIamPolicy" "$payload"
    echo "  Eliminado binding ${role} de ${sa_email}."
  else
    echo "  ${sa_email} no tenía binding ${role} en el proyecto."
  fi

  local sa_url="https://iam.googleapis.com/v1/projects/$(urlencode "$PROJECT")/serviceAccounts/$(urlencode "$sa_email")"
  gcp_request "DELETE" "$sa_url"
  if [[ "$HTTP_STATUS" == "404" ]]; then
    echo "  Service Account '${sa_email}' no existe."
  elif [[ "$HTTP_STATUS" == 2* ]]; then
    echo "  Service Account '${sa_email}' eliminada."
  else
    die "HTTP ${HTTP_STATUS} eliminando Service Account '${sa_email}': $(format_gcp_error "$HTTP_BODY")"
  fi
}

destroy_all() {
  print_destroy_plan "$PROJECT" "$KEY_CLIENT_EMAIL"
  echo ""

  if [[ "$YES_FLAG" != "true" ]]; then
    if [[ "$NON_INTERACTIVE" == "true" || ! -t 0 ]]; then
      die "Modo no interactivo: añade --yes para confirmar la eliminación definitiva."
    fi
    local confirm=""
    read -r -p "Escribe '${PROJECT}' para confirmar la eliminación definitiva: " confirm
    if [[ "$confirm" != "$PROJECT" ]]; then
      die "Confirmación cancelada; no se eliminó ningún recurso."
    fi
    echo ""
  fi

  echo "[destroy 1/6] Cloud Run..."
  destroy_cloud_run
  echo "[destroy 2/6] Artifact Registry..."
  destroy_registry
  echo "[destroy 3/6] Secret Manager..."
  destroy_secrets
  echo "[destroy 4/6] Cloud SQL (puede tardar 1-3 minutos)..."
  destroy_db
  echo "[destroy 5/6] Cloud Storage..."
  destroy_bucket
  echo "[destroy 6/6] IAM Runtime Service Account..."
  destroy_iam

  echo ""
  echo "========================================================================"
  echo "ELIMINACIÓN COMPLETADA"
  echo "========================================================================"
  echo "NOTA: Cloud SQL reserva el nombre '${DB_INSTANCE}' durante hasta 7 días."
  echo "Si vuelves a desplegar antes, usa: --db-instance ${DB_INSTANCE}-2"
  echo "========================================================================"
}

# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------

print_help() {
  cat <<'EOF'
Uso: ./scripts/deploy_gcp.sh [opciones]

Despliega VirtualHike en GCP usando solo APIs REST (sin gcloud, Docker ni psql).

Opciones:
  --key RUTA                  Clave JSON de Service Account (defecto: gcp-key.json)
  --project ID                ID del proyecto GCP (defecto: project_id de la clave)
  --region REGION             Región de GCP (defecto: europe-west1)
  --service NOMBRE            Nombre del servicio Cloud Run (defecto: virtualhike)
  --db-instance NOMBRE        Instancia Cloud SQL (defecto: virtualhike-db)
  --db-tier TIER              Tier Cloud SQL (defecto: db-f1-micro)
  --db-name NOMBRE            Base de datos PostgreSQL (defecto: virtualhike)
  --db-user USUARIO           Usuario PostgreSQL (defecto: virtualhike)
  --repo NOMBRE               Repositorio Artifact Registry (defecto: virtualhike)
  --bucket NOMBRE             Bucket GCS de staging (defecto: {project}-virtualhike-deploy)
  --runtime-sa ID             Service Account de runtime (defecto: virtualhike-run)
  --google-client-id ID       OAuth GOOGLE_CLIENT_ID (fallback: env o .env)
  --google-client-secret SEC  OAuth GOOGLE_CLIENT_SECRET (fallback: env o .env)
  --session-secret SEC        SESSION_SECRET JWT (fallback: env, .env o aleatorio)
  --app-url URL               URL pública personalizada (opcional)
  --steps LISTA               Pasos separados por comas (p. ej. build,deploy,verify)
  --from-step PASO            Reanuda desde el paso indicado
  --list-steps                Muestra los pasos ordenados y sale
  --update-secrets            Añade nueva versión a secretos de Google/sesión si se indican
  --destroy                   Elimina todos los recursos creados por el script (en orden inverso)
  -y, --yes                   Omite la confirmación interactiva en --destroy
  --non-interactive           Falla si falta GOOGLE_CLIENT_SECRET en lugar de pedirlo
  --dry-run                   Valida requisitos locales y muestra el plan sin llamar a GCP
  -h, --help                  Muestra esta ayuda
EOF
}

validate_local_files() {
  local rel missing=()
  for rel in \
    "backend/Dockerfile" \
    "frontend/Dockerfile" \
    "db/init/01_schema.sql" \
    "db/init/02_seed_routes.sql"
  do
    [[ -f "${REPO_ROOT}/${rel}" ]] || missing+=("$rel")
  done
  if (( ${#missing[@]} > 0 )); then
    die "Faltan archivos del proyecto: ${missing[*]}"
  fi
}

main() {
  KEY_FILE="${GCP_KEY_FILE:-gcp-key.json}"
  PROJECT="${GCP_PROJECT_ID:-}"
  REGION="${GCP_REGION:-europe-west1}"
  SERVICE="${CLOUD_RUN_SERVICE:-virtualhike}"
  DB_INSTANCE="${CLOUD_SQL_INSTANCE:-virtualhike-db}"
  DB_TIER="${CLOUD_SQL_TIER:-db-f1-micro}"
  DB_NAME="${DB_NAME:-virtualhike}"
  DB_USER="${DB_USER:-virtualhike}"
  REPO="${ARTIFACT_REPO:-virtualhike}"
  BUCKET="${DEPLOY_BUCKET:-}"
  RUNTIME_SA="virtualhike-run"
  GOOGLE_CLIENT_ID="${GOOGLE_CLIENT_ID:-}"
  GOOGLE_CLIENT_SECRET="${GOOGLE_CLIENT_SECRET:-}"
  SESSION_SECRET="${SESSION_SECRET:-}"
  APP_URL="${APP_URL:-}"
  UPDATE_SECRETS=false
  NON_INTERACTIVE=false
  DRY_RUN=false
  LIST_STEPS=false
  DESTROY_MODE=false
  YES_FLAG=false
  local steps_arg="" from_step=""

  while (( $# > 0 )); do
    case "$1" in
      --key)                  KEY_FILE="$2"; shift 2 ;;
      --project)              PROJECT="$2"; shift 2 ;;
      --region)               REGION="$2"; shift 2 ;;
      --service)              SERVICE="$2"; shift 2 ;;
      --db-instance)          DB_INSTANCE="$2"; shift 2 ;;
      --db-tier)              DB_TIER="$2"; shift 2 ;;
      --db-name)              DB_NAME="$2"; shift 2 ;;
      --db-user)              DB_USER="$2"; shift 2 ;;
      --repo)                 REPO="$2"; shift 2 ;;
      --bucket)               BUCKET="$2"; shift 2 ;;
      --runtime-sa)           RUNTIME_SA="$2"; shift 2 ;;
      --google-client-id)     GOOGLE_CLIENT_ID="$2"; shift 2 ;;
      --google-client-secret) GOOGLE_CLIENT_SECRET="$2"; shift 2 ;;
      --session-secret)       SESSION_SECRET="$2"; shift 2 ;;
      --app-url)              APP_URL="$2"; shift 2 ;;
      --steps)                steps_arg="$2"; shift 2 ;;
      --from-step)            from_step="$2"; shift 2 ;;
      --list-steps)           LIST_STEPS=true; shift ;;
      --update-secrets)       UPDATE_SECRETS=true; shift ;;
      --destroy)              DESTROY_MODE=true; shift ;;
      -y|--yes)               YES_FLAG=true; shift ;;
      --non-interactive)      NON_INTERACTIVE=true; shift ;;
      --dry-run)              DRY_RUN=true; shift ;;
      -h|--help)              print_help; exit 0 ;;
      *)                      die "Opción desconocida: $1 (usa --help)" ;;
    esac
  done

  if [[ "$LIST_STEPS" == "true" ]]; then
    local i s
    for i in "${!STEPS[@]}"; do
      s="${STEPS[$i]}"
      printf '%d. %-10s - %s\n' "$((i + 1))" "$s" "$(step_description "$s")"
    done
    exit 0
  fi

  if [[ "$DESTROY_MODE" == "true" && ( -n "$steps_arg" || -n "$from_step" ) ]]; then
    die "No puedes combinar --destroy con --steps ni --from-step."
  fi

  if [[ -n "$steps_arg" && -n "$from_step" ]]; then
    die "No puedes usar --steps y --from-step al mismo tiempo."
  fi

  local selected_steps=()
  if [[ -n "$steps_arg" ]]; then
    local IFS=',' raw_steps item
    read -r -a raw_steps <<<"$steps_arg"
    for item in "${raw_steps[@]}"; do
      item="$(trim "$item")"
      [[ -z "$item" ]] && continue
      is_valid_step "$item" || die "Paso desconocido: ${item}. Válidos: ${STEPS[*]}"
      selected_steps+=("$item")
    done
  elif [[ -n "$from_step" ]]; then
    is_valid_step "$from_step" || die "Paso desconocido en --from-step: ${from_step}. Válidos: ${STEPS[*]}"
    local found=false s
    for s in "${STEPS[@]}"; do
      [[ "$s" == "$from_step" ]] && found=true
      [[ "$found" == "true" ]] && selected_steps+=("$s")
    done
  else
    selected_steps=("${STEPS[@]}")
  fi

  # Fallback solo para credenciales OAuth/sesión desde .env (nunca APP_URL ni GOOGLE_REDIRECT_URL).
  local env_file="${REPO_ROOT}/.env"
  [[ -z "$GOOGLE_CLIENT_ID" ]] && GOOGLE_CLIENT_ID="$(parse_env_file "$env_file" "GOOGLE_CLIENT_ID")"
  [[ -z "$GOOGLE_CLIENT_SECRET" ]] && GOOGLE_CLIENT_SECRET="$(parse_env_file "$env_file" "GOOGLE_CLIENT_SECRET")"
  [[ -z "$SESSION_SECRET" ]] && SESSION_SECRET="$(parse_env_file "$env_file" "SESSION_SECRET")"

  if [[ "$KEY_FILE" != /* ]]; then
    KEY_FILE="${PWD}/${KEY_FILE}"
  fi

  require_tools

  if [[ "$DESTROY_MODE" == "true" ]]; then
    if [[ "$DRY_RUN" == "true" ]]; then
      echo "=== DRY RUN DESTROY (sin llamadas de red) ==="
      local deployer_display="<pendiente de clave JSON>"
      if [[ -f "$KEY_FILE" ]]; then
        load_key_metadata "$KEY_FILE"
        PROJECT="${PROJECT:-$KEY_PROJECT_ID}"
        deployer_display="$KEY_CLIENT_EMAIL"
      fi
      local proj_display="${PROJECT:-<TU_PROJECT_ID>}"
      print_destroy_plan "$proj_display" "$deployer_display"
      exit 0
    fi

    load_key_metadata "$KEY_FILE"
    PROJECT="${PROJECT:-$KEY_PROJECT_ID}"
    BUCKET="${BUCKET:-${PROJECT}-virtualhike-deploy}"
    init_tmp_dir
    destroy_all
    exit 0
  fi

  validate_local_files

  if [[ "$DRY_RUN" == "true" ]]; then
    echo "=== DRY RUN (sin llamadas de red) ==="
    echo "Herramientas locales (curl, jq, openssl, tar, base64): OK"
    echo "Archivos locales del proyecto: OK"
    if [[ -f "$KEY_FILE" ]]; then
      load_key_metadata "$KEY_FILE"
      PROJECT="${PROJECT:-$KEY_PROJECT_ID}"
      echo "Clave JSON válida: ${KEY_FILE} (${KEY_CLIENT_EMAIL})"
    else
      echo "Clave JSON no encontrada en ${KEY_FILE} (aviso en --dry-run)"
    fi
    local proj_display="${PROJECT:-<TU_PROJECT_ID>}"
    local bucket_display="${BUCKET:-${proj_display}-virtualhike-deploy}"
    echo ""
    echo "Proyecto:          ${proj_display}"
    echo "Región:            ${REGION}"
    echo "Bucket:            ${bucket_display}"
    echo "Cloud SQL:         ${DB_INSTANCE} (${DB_TIER}, BD=${DB_NAME}, user=${DB_USER})"
    echo "Artifact Registry: ${REGION}-docker.pkg.dev/${proj_display}/${REPO}"
    echo "Cloud Run:         ${SERVICE} (runtime SA: ${RUNTIME_SA}@${proj_display}.iam.gserviceaccount.com)"
    echo "GOOGLE_CLIENT_ID:  $([[ -n "$GOOGLE_CLIENT_ID" ]] && echo 'configurado' || echo 'vacío')"
    echo "GOOGLE_CLIENT_SECRET: $([[ -n "$GOOGLE_CLIENT_SECRET" ]] && echo 'configurado' || echo 'vacío (se pedirá o usará existente)')"
    echo "SESSION_SECRET:    $([[ -n "$SESSION_SECRET" ]] && echo 'configurado' || echo 'se generará si no existe')"
    echo ""
    echo "Pasos planificados:"
    local s
    for s in "${selected_steps[@]}"; do
      printf '  - %-10s: %s\n' "$s" "$(step_description "$s")"
    done
    exit 0
  fi

  load_key_metadata "$KEY_FILE"
  PROJECT="${PROJECT:-$KEY_PROJECT_ID}"
  BUCKET="${BUCKET:-${PROJECT}-virtualhike-deploy}"
  init_tmp_dir

  echo "Desplegando VirtualHike en proyecto '${PROJECT}' (${REGION})"
  echo "Service Account deployer: ${KEY_CLIENT_EMAIL}"
  echo "Pasos a ejecutar: ${selected_steps[*]}"
  echo ""

  local s
  for s in "${selected_steps[@]}"; do
    echo "[${s}] $(step_description "$s")..."
    "step_${s}"
    echo "[${s}] OK"
    echo ""
  done
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
