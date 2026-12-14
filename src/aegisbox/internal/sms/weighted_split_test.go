package sms

import (
	"context"
	"testing"

	"github.com/thrillee/aegisbox/internal/database"
)

func splitRow(assignmentID, mnoID, connID, weight int32) database.GetAllApplicableRoutesForRoutingRow {
	return database.GetAllApplicableRoutesForRoutingRow{
		RoutingAssignmentID: assignmentID,
		MnoID:               mnoID,
		MnoConnectionID:     &connID,
		Weight:              &weight,
		RouteIsAvailable:    true,
	}
}

// An MNO with two active connections comes back from the route lookup as two rows. It must count
// once in the weighted pick, or a 50/50 split between it and another route becomes 67/33.
func TestFilterViableCandidates_OneCandidatePerRoute(t *testing.T) {
	r := &IntelligentRouter{}
	rows := []database.GetAllApplicableRoutesForRoutingRow{
		splitRow(1, 8, 5, 50), // Simpu OTP, account 1
		splitRow(1, 8, 8, 50), // Simpu OTP, account 2 on the same MNO
		splitRow(2, 7, 6, 50), // Simpu promo
	}
	got := r.filterViableCandidates(context.Background(), rows, "", database.RoutingConfig{})
	if len(got) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(got))
	}
	if got[0].RoutingAssignmentID != 1 || *got[0].ConnectionID != 5 || got[1].RoutingAssignmentID != 2 {
		t.Fatalf("unexpected candidates %+v", got)
	}

	counts := map[int32]int{}
	const draws = 20000
	for range draws {
		counts[r.selectBestRoute(context.Background(), got, "priority_weighted").MNOID]++
	}
	for mno, n := range counts {
		share := float64(n) / draws
		if share < 0.46 || share > 0.54 {
			t.Fatalf("MNO %d got %.1f%% of traffic, want about 50%%", mno, share*100)
		}
	}
}

// Weight 0 takes a route out of the pick while keeping it as a failover candidate.
func TestSelectBestRoute_ZeroWeightGetsNoTraffic(t *testing.T) {
	r := &IntelligentRouter{}
	rows := []database.GetAllApplicableRoutesForRoutingRow{
		splitRow(1, 8, 5, 100),
		splitRow(2, 7, 6, 0),
	}
	got := r.filterViableCandidates(context.Background(), rows, "", database.RoutingConfig{})
	if len(got) != 2 {
		t.Fatalf("expected the zero-weight route to stay a candidate, got %d", len(got))
	}
	for range 2000 {
		if r.selectBestRoute(context.Background(), got, "priority_weighted").MNOID != 8 {
			t.Fatalf("a route with weight 0 was picked")
		}
	}
}
