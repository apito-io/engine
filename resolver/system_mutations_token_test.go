package resolver

import (
	"testing"
	"time"
)

func TestProjectTokenExpiryFormats(t *testing.T) {
	ts, stored, err := projectTokenExpiry("")
	if err != nil || stored != "" || ts <= time.Now().Unix() {
		t.Fatalf("empty duration = (%d, %q, %v)", ts, stored, err)
	}

	ts, stored, err = projectTokenExpiry("8760h")
	if err != nil || stored == "" || ts <= time.Now().Unix() {
		t.Fatalf("8760h = (%d, %q, %v)", ts, stored, err)
	}

	ts, stored, err = projectTokenExpiry("30d")
	if err != nil || stored == "" || ts <= time.Now().Unix() {
		t.Fatalf("30d = (%d, %q, %v)", ts, stored, err)
	}

	ts, stored, err = projectTokenExpiry("2028-01-15")
	if err != nil || stored != "2028-01-15" || ts <= 0 {
		t.Fatalf("YYYY-MM-DD = (%d, %q, %v)", ts, stored, err)
	}

	if _, _, err := projectTokenExpiry("not-a-duration"); err == nil {
		t.Fatal("expected error for invalid duration")
	}
}
