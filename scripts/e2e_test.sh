#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost}"
PROMETHEUS_URL="${PROMETHEUS_URL:-http://localhost:9090}"
GRAFANA_URL="${GRAFANA_URL:-http://localhost:3000}"
TEMPO_URL="${TEMPO_URL:-http://localhost:3200}"
LOKI_URL="${LOKI_URL:-http://localhost:3100}"

json_get() {
  python3 -c "import json,sys; d=json.load(sys.stdin); print(eval('d'+sys.argv[1]))" "$1"
}

assert_status() {
  local expected="$1"
  local actual="$2"
  local step="$3"
  if [[ "$actual" != "$expected" ]]; then
    echo "[FAIL] $step: expected HTTP $expected, got HTTP $actual"
    exit 1
  fi
  echo "[PASS] $step (HTTP $actual)"
}

echo "==> Checking edge & observability health..."
code=$(curl -s -o /dev/null -w "%{http_code}" "$BASE_URL/health")
assert_status "200" "$code" "nginx /health"

code=$(curl -s -o /dev/null -w "%{http_code}" "$PROMETHEUS_URL/-/ready")
assert_status "200" "$code" "prometheus /-/ready"

code=$(curl -s -o /dev/null -w "%{http_code}" "$GRAFANA_URL/api/health")
assert_status "200" "$code" "grafana /api/health"

code=$(curl -s -o /dev/null -w "%{http_code}" "$TEMPO_URL/ready")
assert_status "200" "$code" "tempo /ready"

code=$(curl -s -o /dev/null -w "%{http_code}" "$LOKI_URL/ready")
assert_status "200" "$code" "loki /ready"

SUFFIX=$(python3 -c "import random; print(f'{random.randint(1000000, 9999999)}')")
PHONE="+99890${SUFFIX}"
PASSWORD="E2ePassword123!"

echo "==> Registering & logging in user ($PHONE)..."
reg_resp=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/api/v1/auth/register" \
  -H "Content-Type: application/json" \
  -d "{\"phone\":\"$PHONE\",\"password\":\"$PASSWORD\"}")
reg_code=$(echo "$reg_resp" | tail -n1)
assert_status "201" "$reg_code" "POST /api/v1/auth/register"

login_resp=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/api/v1/auth/login" \
  -H "Content-Type: application/json" \
  -d "{\"phone\":\"$PHONE\",\"password\":\"$PASSWORD\"}")
login_code=$(echo "$login_resp" | tail -n1)
login_body=$(echo "$login_resp" | sed '$d')
assert_status "200" "$login_code" "POST /api/v1/auth/login"

ACCESS_TOKEN=$(echo "$login_body" | json_get "['access_token']")
REFRESH_TOKEN=$(echo "$login_body" | json_get "['refresh_token']")

me_code=$(curl -s -o /dev/null -w "%{http_code}" "$BASE_URL/api/v1/users/me" \
  -H "Authorization: Bearer $ACCESS_TOKEN")
assert_status "200" "$me_code" "GET /api/v1/users/me"

refresh_resp=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/api/v1/auth/refresh" \
  -H "Content-Type: application/json" \
  -d "{\"refresh_token\":\"$REFRESH_TOKEN\"}")
refresh_code=$(echo "$refresh_resp" | tail -n1)
refresh_body=$(echo "$refresh_resp" | sed '$d')
assert_status "200" "$refresh_code" "POST /api/v1/auth/refresh"
ACCESS_TOKEN=$(echo "$refresh_body" | json_get "['access_token']")

echo "==> Creating artist profile & album..."
artist_resp=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/api/v1/artists/become" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Content-Type: application/json" \
  -d "{\"name\":\"E2E Artist $SUFFIX\",\"bio\":\"Automated E2E test artist\"}")
artist_code=$(echo "$artist_resp" | tail -n1)
artist_body=$(echo "$artist_resp" | sed '$d')
assert_status "201" "$artist_code" "POST /api/v1/artists/become"
ARTIST_ID=$(echo "$artist_body" | json_get "['id']")

relogin_resp=$(curl -s -X POST "$BASE_URL/api/v1/auth/login" \
  -H "Content-Type: application/json" \
  -d "{\"phone\":\"$PHONE\",\"password\":\"$PASSWORD\"}")
ACCESS_TOKEN=$(echo "$relogin_resp" | json_get "['access_token']")

album_resp=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/api/v1/albums" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Content-Type: application/json" \
  -d "{\"artist_id\":\"$ARTIST_ID\",\"title\":\"E2E Album\",\"description\":\"Test\",\"cover_key\":\"covers/e2e.jpg\",\"price\":500,\"currency\":\"USD\"}")
album_code=$(echo "$album_resp" | tail -n1)
album_body=$(echo "$album_resp" | sed '$d')
assert_status "201" "$album_code" "POST /api/v1/albums"
ALBUM_ID=$(echo "$album_body" | json_get "['id']")

get_album_code=$(curl -s -o /dev/null -w "%{http_code}" "$BASE_URL/api/v1/albums/$ALBUM_ID")
assert_status "200" "$get_album_code" "GET /api/v1/albums/{id}"

echo "==> Initiating track upload & creating order..."
upload_resp=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/api/v1/tracks/upload" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Content-Type: application/json" \
  -d "{\"title\":\"E2E Track\",\"file_name\":\"track.wav\",\"album_id\":\"$ALBUM_ID\"}")
upload_code=$(echo "$upload_resp" | tail -n1)
assert_status "201" "$upload_code" "POST /api/v1/tracks/upload"

order_resp=$(curl -s -w "\n%{http_code}" -X POST "$BASE_URL/api/v1/orders" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Content-Type: application/json" \
  -d "{\"items\":[{\"item_type\":\"album\",\"item_id\":\"$ALBUM_ID\"}]}")
order_code=$(echo "$order_resp" | tail -n1)
order_body=$(echo "$order_resp" | sed '$d')
assert_status "201" "$order_code" "POST /api/v1/orders"
ORDER_ID=$(echo "$order_body" | json_get "['id']")
ORDER_STATUS=$(echo "$order_body" | json_get "['status']")
if [[ "$ORDER_STATUS" != "pending_payment" ]]; then
  echo "[FAIL] expected order status pending_payment, got $ORDER_STATUS"
  exit 1
fi
echo "[PASS] Order $ORDER_ID created in status=$ORDER_STATUS (artist=$ARTIST_ID)"

echo "==> Checking Prometheus targets..."
targets_up=$(curl -s "$PROMETHEUS_URL/api/v1/targets" | python3 -c "import json,sys; d=json.load(sys.stdin); active=d['data']['activeTargets']; up=[t['labels']['job'] for t in active if t.get('health')=='up']; print(len(up))")
echo "[PASS] Prometheus active UP targets: $targets_up"

echo "==> [OK] Full E2E smoke suite passed!"
