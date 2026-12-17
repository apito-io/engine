package payment

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apito-io/engine/interfaces"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services/plugin"
)

// ListPaymentsToConfirm mirrors the SQL store: status set, age window, oldest updated first, keyset paging.
func (m *memStore) ListPaymentsToConfirm(ctx context.Context, filter interfaces.PaymentConfirmFilter) ([]*models.PaymentTransaction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[string]bool{}
	for _, s := range filter.Statuses {
		want[s] = true
	}
	after := filter.AfterUpdatedAt != "" || filter.AfterID != ""
	var out []*models.PaymentTransaction
	for _, row := range m.tx {
		if !want[row.Status] {
			continue
		}
		if filter.CreatedAfter != "" && row.CreatedAt <= filter.CreatedAfter {
			continue
		}
		if filter.UpdatedBefore != "" && row.UpdatedAt > filter.UpdatedBefore {
			continue
		}
		if after && (row.UpdatedAt < filter.AfterUpdatedAt || (row.UpdatedAt == filter.AfterUpdatedAt && row.ID <= filter.AfterID)) {
			continue
		}
		cp := *row
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt < out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

func registerConfirmProvider(t *testing.T, pluginID, providerID string) {
	t.Helper()
	t.Cleanup(func() { plugin.UnregisterPaymentProvider(pluginID) })
	if err := plugin.RegisterPaymentProvider(pluginID, &plugin.PaymentProviderContribution{
		ContractVersion: plugin.PaymentContractVersion,
		ProviderID:      providerID,
		Label:           providerID,
		Flows:           []string{"one_time"},
		Operations:      plugin.PaymentOperations{Initialize: "init", Verify: "verify"},
	}); err != nil {
		t.Fatal(err)
	}
}

func confirmRow(id, project, provider, status string, created, updated time.Time) *models.PaymentTransaction {
	return &models.PaymentTransaction{
		ID: id, ProjectID: project, Provider: provider, Flow: "one_time", Status: status,
		Amount: "100.00", Currency: "BDT", ClientReference: "ref-" + id,
		CreatedAt: created.UTC().Format(time.RFC3339), UpdatedAt: updated.UTC().Format(time.RFC3339),
	}
}

func TestConfirmableAndBackoff(t *testing.T) {
	if !Confirmable(&models.PaymentTransaction{Status: StatusPending}) {
		t.Fatal("pending should be confirmable")
	}
	if Confirmable(&models.PaymentTransaction{Status: StatusCreated}) {
		t.Fatal("created without a provider session has not reached the provider")
	}
	if !Confirmable(&models.PaymentTransaction{Status: StatusCreated, ProviderSessionID: "s"}) {
		t.Fatal("created with a provider session should be confirmable")
	}
	for _, status := range []string{StatusSucceeded, StatusFailed, StatusCanceled, StatusExpired} {
		if Confirmable(&models.PaymentTransaction{Status: status, ProviderSessionID: "s"}) {
			t.Fatalf("%s is final", status)
		}
	}
	if ConfirmBackoff(time.Minute) != 2*time.Minute || ConfirmBackoff(time.Hour) != 10*time.Minute || ConfirmBackoff(3*time.Hour) != time.Hour {
		t.Fatal("unexpected backoff schedule")
	}
}

func TestConfirmSweeperDueWindow(t *testing.T) {
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	w := &ConfirmSweeper{}
	cases := []struct {
		name string
		tx   *models.PaymentTransaction
		want bool
	}{
		{"young, last touched 3m ago", confirmRow("a", "p", "x", StatusPending, now.Add(-5*time.Minute), now.Add(-3*time.Minute)), true},
		{"young, touched 1m ago", confirmRow("b", "p", "x", StatusPending, now.Add(-5*time.Minute), now.Add(-time.Minute)), false},
		{"3h old, touched 30m ago", confirmRow("c", "p", "x", StatusPending, now.Add(-3*time.Hour), now.Add(-30*time.Minute)), false},
		{"3h old, touched 61m ago", confirmRow("d", "p", "x", StatusPending, now.Add(-3*time.Hour), now.Add(-61*time.Minute)), true},
		{"older than max age", confirmRow("e", "p", "x", StatusPending, now.Add(-49*time.Hour), now.Add(-49*time.Hour)), false},
		{"created in the future", confirmRow("f", "p", "x", StatusPending, now.Add(time.Minute), now.Add(-time.Hour)), false},
		{"settled", confirmRow("g", "p", "x", StatusSucceeded, now.Add(-5*time.Minute), now.Add(-5*time.Minute)), false},
	}
	for _, tc := range cases {
		if got := w.due(tc.tx, now); got != tc.want {
			t.Fatalf("%s: due=%v want %v", tc.name, got, tc.want)
		}
	}
}

func TestConfirmSweeperSettlesAcrossProjects(t *testing.T) {
	registerConfirmProvider(t, "hc-test-confirm-settle", "confirmpay")
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	store := newMemStore()
	_ = store.UpsertPaymentTransaction(context.Background(), confirmRow("paid", "shop-a", "confirmpay", StatusPending, now.Add(-10*time.Minute), now.Add(-9*time.Minute)))
	_ = store.UpsertPaymentTransaction(context.Background(), confirmRow("open", "shop-b", "confirmpay", StatusPending, now.Add(-10*time.Minute), now.Add(-8*time.Minute)))
	_ = store.UpsertPaymentTransaction(context.Background(), confirmRow("fresh", "shop-b", "confirmpay", StatusPending, now.Add(-time.Minute), now.Add(-10*time.Second)))
	_ = store.UpsertPaymentTransaction(context.Background(), confirmRow("other", "shop-b", "missing-provider", StatusPending, now.Add(-10*time.Minute), now.Add(-9*time.Minute)))

	var settled []string
	svc := &Service{
		Store: store,
		Now:   func() time.Time { return now },
		OnSettled: func(ctx context.Context, before, after *models.PaymentTransaction) error {
			settled = append(settled, after.ID+":"+after.Status)
			return nil
		},
		Exec: func(ctx context.Context, pluginID, op string, args map[string]interface{}, reconcile bool) (map[string]interface{}, error) {
			if args["transaction_id"] == "paid" {
				return map[string]interface{}{"status": "succeeded", "amount": "100.00", "currency": "BDT"}, nil
			}
			return map[string]interface{}{"status": "pending"}, nil
		},
	}
	w := &ConfirmSweeper{Resolve: func() (*Service, interfaces.PaymentConfirmLister) { return svc, store }, Logf: t.Logf}
	res := w.RunOnce(context.Background(), now)
	if res.Checked != 2 || res.Confirmed != 1 || res.Capped {
		t.Fatalf("unexpected pass %+v", res)
	}
	paid, _ := store.GetPaymentTransaction(context.Background(), "shop-a", "paid")
	if paid.Status != StatusSucceeded {
		t.Fatalf("paid status=%s", paid.Status)
	}
	if len(settled) != 1 || settled[0] != "paid:succeeded" {
		t.Fatalf("settled hook calls=%v", settled)
	}
	open, _ := store.GetPaymentTransaction(context.Background(), "shop-b", "open")
	if open.Status != StatusPending || open.UpdatedAt != now.Format(time.RFC3339) {
		t.Fatalf("open row should stay pending and record the check, got %+v", open)
	}
	if again := w.RunOnce(context.Background(), now.Add(time.Minute)); again.Checked != 0 {
		t.Fatalf("nothing is due a minute later, got %+v", again)
	}
}

func TestConfirmSweeperFailedVerifyWaitsForBackoff(t *testing.T) {
	registerConfirmProvider(t, "hc-test-confirm-backoff", "flakypay")
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	store := newMemStore()
	_ = store.UpsertPaymentTransaction(context.Background(), confirmRow("stuck", "shop", "flakypay", StatusPending, now.Add(-5*time.Minute), now.Add(-5*time.Minute)))
	var calls int32
	svc := &Service{
		Store: store,
		Exec: func(context.Context, string, string, map[string]interface{}, bool) (map[string]interface{}, error) {
			atomic.AddInt32(&calls, 1)
			return nil, errors.New("EPS status failed: http=502")
		},
	}
	w := &ConfirmSweeper{Resolve: func() (*Service, interfaces.PaymentConfirmLister) { return svc, store }, Logf: t.Logf}
	if res := w.RunOnce(context.Background(), now); res.Checked != 1 || res.Failed != 1 {
		t.Fatalf("first pass %+v", res)
	}
	if res := w.RunOnce(context.Background(), now.Add(time.Minute)); res.Checked != 0 {
		t.Fatalf("a failed check must wait for its backoff, got %+v", res)
	}
	if res := w.RunOnce(context.Background(), now.Add(2*time.Minute)); res.Checked != 1 {
		t.Fatalf("the backoff elapsed, got %+v", res)
	}
	row, _ := store.GetPaymentTransaction(context.Background(), "shop", "stuck")
	if row.Status != StatusPending || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("row=%s calls=%d", row.Status, calls)
	}
}

func TestConfirmSweeperCapDoesNotStarveOtherProjects(t *testing.T) {
	registerConfirmProvider(t, "hc-test-confirm-cap", "cappay")
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	store := newMemStore()
	busy := now.Add(-10 * time.Minute)
	for i := 0; i < 50; i++ {
		_ = store.UpsertPaymentTransaction(context.Background(), confirmRow(fmt.Sprintf("busy-%02d", i), "busy-shop", "cappay", StatusPending, busy, busy))
	}
	_ = store.UpsertPaymentTransaction(context.Background(), confirmRow("quiet", "quiet-shop", "cappay", StatusPending, busy, now.Add(-5*time.Minute)))
	checked := map[string]int{}
	svc := &Service{
		Store: store,
		Exec: func(ctx context.Context, pluginID, op string, args map[string]interface{}, reconcile bool) (map[string]interface{}, error) {
			checked[args["project_id"].(string)]++
			return nil, errors.New("timeout")
		},
	}
	w := &ConfirmSweeper{Resolve: func() (*Service, interfaces.PaymentConfirmLister) { return svc, store }, PageSize: 7, Logf: t.Logf}
	first := w.RunOnce(context.Background(), now)
	if !first.Capped || first.Checked != DefaultConfirmPassCap {
		t.Fatalf("first pass %+v", first)
	}
	second := w.RunOnce(context.Background(), now.Add(30*time.Second))
	if second.Checked != 11 || checked["quiet-shop"] != 1 {
		t.Fatalf("second pass %+v checked=%v", second, checked)
	}
}

func TestConfirmSweeperRecoversFromPanickingProvider(t *testing.T) {
	registerConfirmProvider(t, "hc-test-confirm-panic", "panicpay")
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	store := newMemStore()
	_ = store.UpsertPaymentTransaction(context.Background(), confirmRow("boom", "shop", "panicpay", StatusPending, now.Add(-5*time.Minute), now.Add(-5*time.Minute)))
	svc := &Service{
		Store: store,
		Exec: func(context.Context, string, string, map[string]interface{}, bool) (map[string]interface{}, error) {
			panic("plugin crashed")
		},
	}
	w := &ConfirmSweeper{Resolve: func() (*Service, interfaces.PaymentConfirmLister) { return svc, store }, Logf: t.Logf}
	if res := w.RunOnce(context.Background(), now); res.Checked != 1 || res.Failed != 1 {
		t.Fatalf("panic pass %+v", res)
	}
}

func TestConfirmSweeperSkipsWithoutStore(t *testing.T) {
	w := &ConfirmSweeper{Resolve: func() (*Service, interfaces.PaymentConfirmLister) { return nil, nil }}
	if res := w.RunOnce(context.Background(), time.Now()); res != (ConfirmPassResult{}) {
		t.Fatalf("pass without a store should do nothing, got %+v", res)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.Run(ctx) // returns after one empty pass
}
