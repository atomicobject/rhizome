set -e
sqlite3 .rhizome/db.sqlite "update rzm_migration_state set version = version + 1"
