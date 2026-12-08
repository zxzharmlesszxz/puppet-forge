package store

import (
	"testing"
	"time"
)

func TestStoreParityOIDCUsernameMigrationPreservesSessions(t *testing.T) {
	for _, tc := range parityStoreCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			st := tc.open(t)
			t.Cleanup(st.Close)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Microsecond)
			session := OIDCSession{
				SessionHash: "legacy-session", Subject: "stable-subject", Name: "Legacy User",
				Email: "legacy@example.com", EmailVerified: true, Groups: []string{"readers"},
				CSRFSecret: "legacy-csrf", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour),
			}
			if err := st.CreateOIDCSession(ctx, session); err != nil {
				t.Fatal(err)
			}
			// Simulate the published schema, which has no preferred_username column.
			const legacySchema = `alter table oidc_sessions drop column preferred_username; update schema_metadata set version = 11 where id = 1;`
			var migrate func() error
			switch typed := st.(type) {
			case *SQLiteStore:
				if _, err := typed.db.ExecContext(ctx, legacySchema); err != nil {
					t.Fatal(err)
				}
				migrate = func() error { return migrateSQLiteSchema(typed.db, typed.tokenHasher) }
			case *PostgresStore:
				if _, err := typed.pool.Exec(ctx, legacySchema); err != nil {
					t.Fatal(err)
				}
				migrate = func() error { return typed.ensureOperationalTables(ctx) }
			default:
				t.Fatalf("unsupported store %T", st)
			}
			for range 2 {
				if err := migrate(); err != nil {
					t.Fatal(err)
				}
				got, err := st.GetOIDCSession(ctx, session.SessionHash, now)
				if err != nil {
					t.Fatal(err)
				}
				if got.PreferredUsername != "" || got.Subject != session.Subject || got.Name != session.Name || got.Email != session.Email || !got.EmailVerified || got.CSRFSecret != session.CSRFSecret || len(got.Groups) != 1 || got.Groups[0] != "readers" || !got.ExpiresAt.Equal(session.ExpiresAt) {
					t.Fatalf("migration changed a legacy session: %#v", got)
				}
			}
		})
	}
}
