#!/bin/bash
# Saves the database once a day, keeps 14 days, and proves that each copy can be
# restored by loading it into a scratch database and adding up the ledger.
set -uo pipefail
umask 077

save() {
  local file="/backups/ads-$(date -u +%Y%m%dT%H%M%SZ).dump"
  pg_dump -Fc -f "$file.part" || return 1
  dropdb --if-exists --force backup_check && createdb backup_check || return 1
  pg_restore --exit-on-error --no-owner -d backup_check "$file.part" || return 1
  local wrong
  wrong=$(psql -d backup_check -Atc "select count(*) from advertisers a where balance_paise <>
    (select coalesce(sum(amount_paise), 0) from ledger where advertiser_id = a.id)") || return 1
  dropdb --force backup_check
  [ "$wrong" = 0 ] || { echo "$wrong wallets do not match the ledger in the copy"; return 1; }
  mv "$file.part" "$file" && echo "saved and checked $file"
  find /backups -name 'ads-*.dump' -mtime +14 -delete
}

if [ "${1:-}" = once ]; then save; exit; fi
while true; do
  save || echo "BACKUP FAILED" >&2
  sleep 86400
done
