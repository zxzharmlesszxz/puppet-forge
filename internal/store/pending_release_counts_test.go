package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/zxzharmlesszxz/puppet-forge/internal/domain"
)

func TestStoreParityPendingReleaseCounts(t *testing.T) {
	for _, tc := range parityStoreCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			st := tc.open(t)
			t.Cleanup(st.Close)
			ctx := t.Context()
			module, err := st.UpsertModule(ctx, "teamname", "mixed")
			if err != nil {
				t.Fatal(err)
			}
			empty, err := st.UpsertModule(ctx, "teamname", "empty")
			if err != nil {
				t.Fatal(err)
			}
			states := st.(LifecycleStore)
			for i, state := range []domain.ResourceState{domain.StateAvailable, domain.StatePending, domain.StatePending, domain.StateBlocked, domain.StateDeprecated} {
				version := fmt.Sprintf("1.0.%d", i)
				if _, err := st.CreateRelease(ctx, NewRelease(module.ID, module.Owner, module.Name, version, "", "", "module.tar.gz", "application/gzip", "md5", "sha", "modules/"+version, 1, nil)); err != nil {
					t.Fatal(err)
				}
				if err := states.SetResourceStatus(ctx, module.Owner, module.Name, version, domain.ResourceStatus{State: state, ChangedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
			}
			selected := []domain.Module{module, empty, {Owner: "missing", Name: "module"}}
			assertCounts := func(ctx context.Context, wantPending, wantTotal int) {
				t.Helper()
				counts, err := st.CountReleasesForModules(ctx, selected)
				if err != nil {
					t.Fatal(err)
				}
				if len(counts) != 3 {
					t.Fatalf("selected counts = %#v", counts)
				}
				for _, count := range counts {
					if count.Owner == module.Owner && count.Name == module.Name {
						if count.Pending != wantPending || count.Count != wantTotal {
							t.Fatalf("mixed counts = %#v want total=%d pending=%d", count, wantTotal, wantPending)
						}
					} else if count.Count != 0 || count.Pending != 0 {
						t.Fatalf("empty/missing module has counts: %#v", count)
					}
				}
			}
			assertCounts(ctx, 2, 5)
			assertCounts(ReadableCatalogContext(ctx), 0, 5)
			if err := states.SetResourceStatus(ctx, module.Owner, module.Name, "1.0.1", domain.ResourceStatus{State: domain.StateAvailable, ChangedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
			assertCounts(ctx, 1, 5)
			if err := st.DeleteRelease(ctx, module.Owner, module.Name, "1.0.2"); err != nil {
				t.Fatal(err)
			}
			assertCounts(ctx, 0, 4)
			if counts, err := st.CountReleasesForModules(ctx, nil); err != nil || len(counts) != 0 {
				t.Fatalf("empty selection = %#v, %v", counts, err)
			}
		})
	}
}
