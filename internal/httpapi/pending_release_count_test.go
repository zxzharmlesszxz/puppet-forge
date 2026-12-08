package httpapi

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zxzharmlesszxz/puppet-forge/internal/auth"
	"github.com/zxzharmlesszxz/puppet-forge/internal/domain"
	"github.com/zxzharmlesszxz/puppet-forge/internal/service"
)

func TestManagePendingReleaseCountBeforeAndAfterLazyLoad(t *testing.T) {
	t.Parallel()
	st := newHTTPAPITestStore(t)
	ctx := t.Context()
	for _, version := range []string{"1.0.0", "2.0.0", "3.0.0", "4.0.0"} {
		createV3CollectionRelease(t, st, "teamname", "demo", version)
	}
	for version, state := range map[string]domain.ResourceState{"2.0.0": domain.StatePending, "3.0.0": domain.StatePending, "4.0.0": domain.StateBlocked} {
		if err := st.SetResourceStatus(ctx, "teamname", "demo", version, domain.ResourceStatus{State: state, ChangedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	svc := service.NewModuleService(st, testArtifactStorage{}, "modules", nil)
	router := &Router{modules: svc, activeReleaseTTL: defaultActiveReleaseTTL}
	for _, tc := range []struct {
		name      string
		principal auth.Principal
		want      int
	}{
		{"global admin", auth.Principal{CanAdmin: true}, 2},
		{"own team admin", auth.Principal{CanRead: true, CanManageTeam: true, ManagedTeams: map[string]struct{}{"teamname": {}}}, 2},
		{"reader", auth.Principal{CanRead: true}, 0},
		{"other team admin", auth.Principal{CanRead: true, CanManageTeam: true, ManagedTeams: map[string]struct{}{"another": {}}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, total, err := router.loadManageModuleRows(ctx, tc.principal, map[string]struct{}{"teamname": {}}, "demo", 1, 20)
			if err != nil {
				t.Fatal(err)
			}
			if total != 1 || len(rows) != 1 {
				t.Fatalf("catalog rows=%d total=%d", len(rows), total)
			}
			row := rows[0]
			if row.PendingReleaseCount != tc.want || len(row.Versions) != 0 || row.VersionsLoaded {
				t.Fatalf("initial counter eagerly loaded or leaked versions: %#v", row)
			}
			card, err := router.loadManageModuleCard(ctx, tc.principal, "teamname", "demo")
			if err != nil {
				t.Fatal(err)
			}
			if card.PendingReleaseCount != tc.want || !card.VersionsLoaded {
				t.Fatalf("lazy card count mismatch: %#v", card)
			}
			for _, item := range []manageModuleRow{row, card} {
				var output bytes.Buffer
				if err := managePageTemplate.ExecuteTemplate(&output, "manage-module-card", item); err != nil {
					t.Fatal(err)
				}
				header, _, _ := strings.Cut(output.String(), "</summary>")
				if strings.Contains(header, `class="pending-release-count"`) != (tc.want > 0) {
					t.Fatalf("header pending indicator mismatch: %s", header)
				}
				if !strings.Contains(header, `aria-label="available"`) {
					t.Fatal("pending count replaced module availability")
				}
			}
		})
	}
	admin := auth.Principal{CanAdmin: true}
	for _, version := range []string{"2.0.0", "3.0.0"} {
		if err := svc.Moderate(ctx, admin, "teamname", "demo", version, "approve", "reviewed", "", "sha256"); err != nil {
			t.Fatal(err)
		}
	}
	card, err := router.loadManageModuleCard(ctx, admin, "teamname", "demo")
	if err != nil {
		t.Fatal(err)
	}
	if card.PendingReleaseCount != 0 {
		t.Fatal("approved releases remain in pending count")
	}
	if err := svc.RequireAvailable(ctx, "teamname", "demo", "1.0.0"); err != nil {
		t.Fatalf("existing available release was affected: %v", err)
	}
}

func TestPendingReleaseIndicatorLabels(t *testing.T) {
	t.Parallel()
	for _, count := range []int{0, 1, 2} {
		var output bytes.Buffer
		row := manageModuleRow{Module: domain.Module{Owner: "teamname", Name: "demo", Status: domain.ResourceStatus{State: domain.StatePending}}, PendingReleaseCount: count}
		if err := managePageTemplate.ExecuteTemplate(&output, "manage-module-card", row); err != nil {
			t.Fatal(err)
		}
		header, _, _ := strings.Cut(output.String(), "</summary>")
		if count == 0 {
			if strings.Contains(header, `class="pending-release-count"`) {
				t.Fatal("zero pending count is visible")
			}
			continue
		}
		noun := "release"
		if count != 1 {
			noun += "s"
		}
		for _, want := range []string{fmt.Sprintf(`aria-label="%d %s pending approval"`, count, noun), fmt.Sprintf(`title="%d %s pending approval"`, count, noun), fmt.Sprintf(`%d pending</span>`, count), `class="module-state state-pending" aria-hidden="true"`} {
			if !strings.Contains(header, want) {
				t.Errorf("indicator lacks %q", want)
			}
		}
	}
}
