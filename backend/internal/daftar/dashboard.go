package daftar

import (
	"context"
	"fmt"
	"time"

	_ "time/tzdata"
)

const businessDateLayout = "2006-01-02"

func companyReportDates(now time.Time, timezone string) (today, yesterday string, err error) {
	location, err := time.LoadLocation(timezone)
	if err != nil || timezone == "" || timezone == "Local" {
		return "", "", fmt.Errorf("invalid company timezone %q", timezone)
	}
	local := now.In(location)
	return local.Format(businessDateLayout), local.AddDate(0, 0, -1).Format(businessDateLayout), nil
}

func (s *Store) companyTimezone(ctx context.Context, tenantID int64) (string, error) {
	var timezone string
	err := s.DB.QueryRowContext(ctx, "SELECT timezone FROM tenants WHERE id=?", tenantID).Scan(&timezone)
	return timezone, err
}

type dashboardDay struct {
	Date        string  `json:"date"`
	Sales       string  `json:"sales"`
	Collections string  `json:"collections"`
	SaleCount   int64   `json:"sale_count"`
	GrossProfit *string `json:"gross_profit,omitempty"`
}

type dashboardChange struct {
	Sales       string  `json:"sales"`
	Collections string  `json:"collections"`
	SaleCount   int64   `json:"sale_count"`
	GrossProfit *string `json:"gross_profit,omitempty"`
}

func (d dashboardDay) changeFrom(previous dashboardDay) dashboardChange {
	out := dashboardChange{
		Sales:       money(D(d.Sales).Sub(D(previous.Sales))),
		Collections: money(D(d.Collections).Sub(D(previous.Collections))),
		SaleCount:   d.SaleCount - previous.SaleCount,
	}
	if d.GrossProfit != nil && previous.GrossProfit != nil {
		profit := money(D(*d.GrossProfit).Sub(D(*previous.GrossProfit)))
		out.GrossProfit = &profit
	}
	return out
}

// Ledger dates are business dates chosen at posting time, not UTC instants.
func (s *Store) dashboardDay(ctx context.Context, a Actor, date string) (dashboardDay, error) {
	out := dashboardDay{Date: date}
	var cost string
	err := s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CASE WHEN l.account='4000' THEN l.credit-l.debit ELSE 0 END),0),
		       COALESCE(SUM(CASE WHEN l.account IN ('1000','1010') AND d.kind IN ('payment_in','sale') THEN l.debit ELSE 0 END),0),
		       COALESCE(SUM(CASE WHEN l.account='5000' THEN l.debit-l.credit ELSE 0 END),0),
		       (SELECT COUNT(*) FROM documents WHERE tenant_id=? AND kind='sale' AND status='posted' AND date=?)
		  FROM ledger l
		  JOIN documents d ON d.id=l.document_id AND d.tenant_id=l.tenant_id AND d.status='posted'
		 WHERE l.tenant_id=? AND l.date=? AND l.account IN ('4000','5000','1000','1010')`, a.TenantID, date, a.TenantID, date).Scan(&out.Sales, &out.Collections, &cost, &out.SaleCount)
	if err == nil && costAccess(a.Role) {
		profit := money(D(out.Sales).Sub(D(cost)))
		out.GrossProfit = &profit
	}
	return out, err
}
