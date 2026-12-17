package payment

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/apito-io/engine/interfaces"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services/plugin"
)

// Defaults for ConfirmSweeper. Zero fields on the sweeper fall back to these.
const (
	DefaultConfirmInterval      = 2 * time.Minute
	DefaultConfirmMaxAge        = 48 * time.Hour
	DefaultConfirmPassCap       = 40
	DefaultConfirmScanCap       = 1000
	DefaultConfirmPageSize      = 200
	DefaultConfirmVerifyTimeout = 60 * time.Second
)

// Confirmable reports whether a ledger row can still settle at the provider and
// is worth asking about: a pending payment, or a created one that already has a
// provider session.
func Confirmable(tx *models.PaymentTransaction) bool {
	if tx == nil {
		return false
	}
	switch tx.Status {
	case StatusPending:
		return true
	case StatusCreated:
		return strings.TrimSpace(tx.ProviderSessionID) != ""
	default:
		return false
	}
}

// ParseTimestamp reads a ledger timestamp (RFC3339 or RFC3339Nano).
func ParseTimestamp(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// ConfirmBackoff is the minimum gap between two background provider checks for a
// payment of the given age. Most payments settle in the first minutes; a row that
// is still open after hours is usually abandoned, so it is checked rarely.
func ConfirmBackoff(age time.Duration) time.Duration {
	switch {
	case age < 15*time.Minute:
		return 2 * time.Minute
	case age < 2*time.Hour:
		return 10 * time.Minute
	default:
		return time.Hour
	}
}

// ConfirmPassResult summarizes one sweep pass.
type ConfirmPassResult struct {
	Scanned   int
	Checked   int
	Confirmed int
	Failed    int
	Capped    bool
}

// ConfirmSweeper rechecks unsettled payments with their provider. It covers a
// shopper whose return callback failed and who never came back to poll. Each
// check goes through Service.Verify, so settlement, event dedupe and the
// settled hook are exactly the callback path. A failed check leaves the row as is.
type ConfirmSweeper struct {
	// Resolve returns the service and cross-project lister for one pass. It is
	// called on every pass because the store can attach after start; a nil
	// service or lister skips the pass.
	Resolve func() (*Service, interfaces.PaymentConfirmLister)

	Interval      time.Duration
	MaxAge        time.Duration
	PassCap       int // provider checks per pass
	ScanCap       int // ledger rows read per pass
	PageSize      int
	VerifyTimeout time.Duration
	Logf          func(format string, args ...interface{})

	mu      sync.Mutex
	lastTry map[string]time.Time // checks whose verify did not write the row
}

func (w *ConfirmSweeper) interval() time.Duration {
	if w.Interval > 0 {
		return w.Interval
	}
	return DefaultConfirmInterval
}

func (w *ConfirmSweeper) maxAge() time.Duration {
	if w.MaxAge > 0 {
		return w.MaxAge
	}
	return DefaultConfirmMaxAge
}

func (w *ConfirmSweeper) passCap() int {
	if w.PassCap > 0 {
		return w.PassCap
	}
	return DefaultConfirmPassCap
}

func (w *ConfirmSweeper) scanCap() int {
	if w.ScanCap > 0 {
		return w.ScanCap
	}
	return DefaultConfirmScanCap
}

func (w *ConfirmSweeper) pageSize() int {
	if w.PageSize > 0 {
		return w.PageSize
	}
	return DefaultConfirmPageSize
}

func (w *ConfirmSweeper) verifyTimeout() time.Duration {
	if w.VerifyTimeout > 0 {
		return w.VerifyTimeout
	}
	return DefaultConfirmVerifyTimeout
}

func (w *ConfirmSweeper) logf(format string, args ...interface{}) {
	if w.Logf != nil {
		w.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// Run sweeps once, then every Interval, until ctx ends. A panic in one pass is
// logged and the next pass still runs.
func (w *ConfirmSweeper) Run(ctx context.Context) {
	if w == nil || w.Resolve == nil {
		return
	}
	ticker := time.NewTicker(w.interval())
	defer ticker.Stop()
	for {
		w.safePass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *ConfirmSweeper) safePass(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			w.logf("[payment] sweep pass panic: %v\n%s", r, debug.Stack())
		}
	}()
	res := w.RunOnce(ctx, time.Now().UTC())
	if res.Capped {
		w.logf("[payment] sweep pass capped scanned=%d checked=%d", res.Scanned, res.Checked)
	}
}

// RunOnce reads unsettled rows oldest-updated first across all projects and
// verifies the ones whose backoff has elapsed.
func (w *ConfirmSweeper) RunOnce(ctx context.Context, now time.Time) ConfirmPassResult {
	var res ConfirmPassResult
	if w == nil || w.Resolve == nil {
		return res
	}
	svc, lister := w.Resolve()
	if svc == nil || svc.Store == nil || lister == nil {
		return res
	}
	now = now.UTC()
	filter := interfaces.PaymentConfirmFilter{
		Statuses:      []string{StatusPending, StatusCreated},
		CreatedAfter:  now.Add(-w.maxAge()).Format(time.RFC3339),
		UpdatedBefore: now.Add(-ConfirmBackoff(0)).Format(time.RFC3339),
		Limit:         w.pageSize(),
	}
	defer w.prune(now)
	for res.Scanned < w.scanCap() {
		if ctx.Err() != nil {
			return res
		}
		rows, err := lister.ListPaymentsToConfirm(ctx, filter)
		if err != nil {
			w.logf("[payment] sweep list failed: %v", err)
			return res
		}
		for _, tx := range rows {
			if tx == nil {
				continue
			}
			res.Scanned++
			filter.AfterUpdatedAt, filter.AfterID = tx.UpdatedAt, tx.ID
			if !w.due(tx, now) {
				continue
			}
			if _, _, ok := plugin.LookupPaymentProvider(tx.Provider); !ok {
				continue
			}
			if res.Checked >= w.passCap() {
				res.Capped = true
				return res
			}
			res.Checked++
			if w.check(ctx, svc, tx, now) {
				res.Confirmed++
			} else {
				res.Failed++
			}
		}
		if len(rows) < filter.Limit {
			return res
		}
	}
	res.Capped = true
	return res
}

// check verifies one row and reports whether it settled as succeeded. The
// attempt is recorded first, so a row whose verify errors or panics waits for
// its backoff instead of being retried every pass.
func (w *ConfirmSweeper) check(ctx context.Context, svc *Service, tx *models.PaymentTransaction, now time.Time) (confirmed bool) {
	w.markTried(tx, now)
	defer func() {
		if r := recover(); r != nil {
			w.logf("[payment] sweep confirm failed project=%s tx=%s provider=%s ref=%s err=panic: %v", tx.ProjectID, tx.ID, tx.Provider, tx.ClientReference, r)
			confirmed = false
		}
	}()
	vctx, cancel := context.WithTimeout(ctx, w.verifyTimeout())
	defer cancel()
	before := tx.Status
	updated, err := svc.Verify(vctx, tx, nil)
	if err != nil {
		w.logf("[payment] sweep confirm failed project=%s tx=%s provider=%s ref=%s err=%v", tx.ProjectID, tx.ID, tx.Provider, tx.ClientReference, err)
		return false
	}
	if updated != nil && updated.Status == StatusSucceeded && before != StatusSucceeded {
		w.logf("[payment] sweep confirmed project=%s tx=%s provider=%s ref=%s", updated.ProjectID, updated.ID, updated.Provider, updated.ClientReference)
		return true
	}
	return false
}

func (w *ConfirmSweeper) due(tx *models.PaymentTransaction, now time.Time) bool {
	if !Confirmable(tx) {
		return false
	}
	createdAt, ok := ParseTimestamp(tx.CreatedAt)
	if !ok || createdAt.After(now) {
		return false
	}
	age := now.Sub(createdAt)
	if age > w.maxAge() {
		return false
	}
	last, _ := ParseTimestamp(tx.UpdatedAt)
	w.mu.Lock()
	if tried, ok := w.lastTry[confirmKey(tx)]; ok && tried.After(last) {
		last = tried
	}
	w.mu.Unlock()
	return now.Sub(last) >= ConfirmBackoff(age)
}

func (w *ConfirmSweeper) markTried(tx *models.PaymentTransaction, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lastTry == nil {
		w.lastTry = make(map[string]time.Time)
	}
	w.lastTry[confirmKey(tx)] = now
}

func (w *ConfirmSweeper) prune(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key, tried := range w.lastTry {
		if now.Sub(tried) > w.maxAge() {
			delete(w.lastTry, key)
		}
	}
}

func confirmKey(tx *models.PaymentTransaction) string {
	return fmt.Sprintf("%s|%s", tx.ProjectID, tx.ID)
}
