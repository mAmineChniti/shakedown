### shakedown migration report

| Migration | Result | Duration | Rows | Findings |
|---|---|---|---|---|
| `migrations/001_add_age.sql` | ok | 123ms | 50000 | 2 |
| `migrations/002_drop.sql` | **FAILED**: ERROR: column "missing" does not exist (SQLSTATE 42703) | 4ms | 0 | 1 |

**`migrations/001_add_age.sql`**

- 🟡 **warning**: CREATE INDEX idx_users_age takes a SHARE lock that blocks writes (statement 2) (no CONCURRENTLY in statement)
  - Suggestion: use CREATE INDEX CONCURRENTLY
- statement 1: 0 rows (`ALTER TABLE users ADD COLUMN age int`)
- statement 2: 50000 rows (`UPDATE users SET age = age + 1 WHERE age IS NOT NULL`)
- lock observed: `AccessExclusiveLock` on `users` (waited 0.42s)
- lock samples: 37 polls (immediate + adaptive 1ms-to-10ms interval + final sweep)
- 🔵 **rollback/info**: down migration restores the pre-migration schema (normalized schema diff is empty)

**`migrations/002_drop.sql`**

- 🔴 **critical**: dropping column name discards 50000 non-null values (non-null count = 50000)

