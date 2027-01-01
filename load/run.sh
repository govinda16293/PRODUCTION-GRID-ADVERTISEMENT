#!/bin/sh
# DATABASE_URL=... sh load/run.sh: a speed test of the ad server, in about 75 seconds.
# Needs k6, psql, Go, Rust, Python with
# ml/requirements.txt (PYTHON=... picks one), and an empty throwaway Postgres database.
set -eu
cd "$(dirname "$0")/.."
[ "$(psql "$DATABASE_URL" -Atc "select count(*) from pg_tables where schemaname = 'public'")" = 0 ] || { echo "the database is not empty"; exit 1; }
(cd adserver && cargo build --release --locked)
(cd api && RAZORPAY_KEY_ID=rzp_test_fake go run ./cmd/demoseed)
psql "$DATABASE_URL" -q -v ON_ERROR_STOP=1 -f load/seed.sql -c "analyze"
MODEL_PATH="${TMPDIR:-/tmp}/load-model.json"
"${PYTHON:-python3}" ml/train.py --out "$MODEL_PATH" > /dev/null
one() { psql "$DATABASE_URL" -Atc "$1"; }
SHOP=$(one "select id from publishers where domain = 'phone-wala.example'")
SLOT=$(one "select id from slots where publisher_id = '$SHOP'")
SHOPPER_SECRET=$(head -c 32 /dev/urandom | od -An -v -tx1 | tr -d ' \n')
TOKEN_SECRET=$(head -c 32 /dev/urandom | od -An -v -tx1 | tr -d ' \n')
export SHOP SLOT SHOPPER_SECRET TOKEN_SECRET MODEL_PATH DATABASE_URL
TRUST_PROXY=true LISTEN_ADDR=127.0.0.1:8081 PUBLIC_URL=http://127.0.0.1:8081 adserver/target/release/adserver > "${TMPDIR:-/tmp}/load-adserver.log" &
trap 'kill $!' EXIT
sleep 8 # campaigns and patterns are read in the background
k6 run --quiet --no-usage-report -e SHOP="$SHOP" -e SLOT="$SLOT" -e SHOPPER_SECRET="$SHOPPER_SECRET" ${K6_ARGS:-} load/load.js
one "select count(*) filter (where personal) || ' views with a known shopper, ' || (select count(*) from clicks where billed and created_at > now() - interval '5 minutes') || ' charged clicks, '
  || (select count(*) from advertisers a where balance_paise <> (select coalesce(sum(amount_paise), 0) from ledger where advertiser_id = a.id)) || ' wallets that do not match the ledger'
  from impressions where created_at > now() - interval '5 minutes'"
