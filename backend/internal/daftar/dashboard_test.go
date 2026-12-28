package daftar

import (
	"context"
	"testing"
	"time"
)

func TestCompanyReportDatesCairo(t *testing.T) {
	tests := []struct {
		instant, today, yesterday string
	}{
		{"2026-01-01T21:59:59Z", "2026-01-01", "2025-12-31"},
		{"2026-01-01T22:00:00Z", "2026-01-02", "2026-01-01"},
		{"2026-07-01T20:59:59Z", "2026-07-01", "2026-06-30"},
		{"2026-07-01T21:00:00Z", "2026-07-02", "2026-07-01"},
		{"2026-04-24T21:00:00Z", "2026-04-25", "2026-04-24"},
	}
	for _, tt := range tests {
		t.Run(tt.instant, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, tt.instant)
			if err != nil {
				t.Fatal(err)
			}
			today, yesterday, err := companyReportDates(now, "Africa/Cairo")
			if err != nil || today != tt.today || yesterday != tt.yesterday {
				t.Fatalf("got %s (yesterday %s), %v; expected %s and %s", today, yesterday, err, tt.today, tt.yesterday)
			}
		})
	}
	if _, _, err := companyReportDates(time.Now(), "Unknown/Zone"); err == nil {
		t.Fatal("unknown timezone must not silently fall back to UTC")
	}
}

func TestDashboardUsesExactDifference(t *testing.T) {
	current := "42.01"
	previous := "42.02"
	now := dashboardDay{Sales: "12345678901234.56", Collections: "0.20", SaleCount: 4, GrossProfit: &current}
	before := dashboardDay{Sales: "12345678901234.55", Collections: "0.30", SaleCount: 6, GrossProfit: &previous}
	change := now.changeFrom(before)
	if change.Sales != "0.01" || change.Collections != "-0.10" || change.SaleCount != -2 || *change.GrossProfit != "-0.01" {
		t.Fatalf("incorrect differences: %#v", change)
	}
	now.GrossProfit = nil
	if now.changeFrom(before).GrossProfit != nil {
		t.Fatal("difference must not reveal protected gross profit")
	}
}

func TestMySQLDashboardTodayAndYesterday(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	today, yesterday, err := companyReportDates(time.Now(), "Africa/Cairo")
	if err != nil {
		t.Fatal(err)
	}
	f.post(t, Document{Kind: "opening", Date: yesterday, Note: "افتتاحي", Lines: line(f.product, "5", "100")})
	yesterdaySale := f.post(t, Document{Kind: "sale", Date: yesterday, PartyID: f.customer, Lines: line(f.product, "1", "200")})
	f.post(t, Document{Kind: "payment_in", Date: yesterday, PartyID: f.customer, Amount: "100", Allocations: []Allocation{{yesterdaySale.ID, "100"}}})
	todaySale := f.post(t, Document{Kind: "sale", Date: today, PartyID: f.customer, Lines: line(f.product, "2", "200")})
	f.post(t, Document{Kind: "payment_in", Date: today, PartyID: f.customer, Amount: "200", Allocations: []Allocation{{todaySale.ID, "200"}}})
	f.post(t, Document{Kind: "journal", Date: today, Note: "إيداع رأس مال", Lines: []Line{{Account: "1000", Debit: "75", Credit: "0"}, {Account: "3000", Debit: "0", Credit: "75"}}})
	raw, err := f.s.Report(ctx, f.a, "dashboard", "", "")
	if err != nil {
		t.Fatal(err)
	}
	report := raw.(map[string]any)
	if report["timezone"] != "Africa/Cairo" || report["series"] == nil {
		t.Fatalf("missing timezone or legacy data: %#v", report)
	}
	current, previous := report["today"].(dashboardDay), report["yesterday"].(dashboardDay)
	if current.Date != today || previous.Date != yesterday || current.SaleCount != 1 || previous.SaleCount != 1 {
		t.Fatalf("incorrect dashboard dates or counts: %#v %#v", current, previous)
	}
	eq(t, current.Sales, "400")
	eq(t, previous.Sales, "200")
	eq(t, current.Collections, "200")
	eq(t, previous.Collections, "100")
	eq(t, *current.GrossProfit, "200")
	cashier := f.a
	cashier.Role = "cashier"
	raw, err = f.s.Report(ctx, cashier, "dashboard", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if raw.(map[string]any)["today"].(dashboardDay).GrossProfit != nil || raw.(map[string]any)["cost"] != nil {
		t.Fatal("restricted dashboard exposed costs")
	}
}
