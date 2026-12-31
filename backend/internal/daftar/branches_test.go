package daftar

import (
	"context"
	"errors"
	"testing"
)

func TestBranchIDRejectsMalformedReferences(t *testing.T) {
	for _, input := range []any{"-1", "3.5", 3.5, true, "wrong", "9223372036854775808"} {
		if _, _, err := branchID(map[string]any{"branch_id": input}); err == nil {
			t.Fatalf("accepted invalid branch identifier %v", input)
		}
	}
	for _, input := range []any{12, 12.0, "12"} {
		if id, present, err := branchID(map[string]any{"branch_id": input}); err != nil || !present || id != 12 {
			t.Fatalf("failed valid branch identifier %v: id=%d present=%t err=%v", input, id, present, err)
		}
	}
	if _, present, err := branchID(nil); present || err != nil {
		t.Fatalf("optional branch identifier: present=%t err=%v", present, err)
	}
}

func TestMySQLBranchAssignmentPreservesMetadataAndTenantIsolation(t *testing.T) {
	f := setup(t)
	other := setup(t)
	ctx := context.Background()
	branches, err := f.s.Resources(ctx, f.a, "branches")
	if err != nil || len(branches) != 1 {
		t.Fatalf("default branch: %+v %v", branches, err)
	}
	existing, err := f.s.Resources(ctx, f.a, "warehouses")
	if err != nil || len(existing) != 1 {
		t.Fatalf("default warehouse: %+v %v", existing, err)
	}
	warehouse := existing[0]
	warehouse.Name = "المخزن بعد التعديل"
	warehouse.Data = map[string]any{"notes": "preserve me"}
	saved, err := f.s.SaveResource(ctx, f.a, warehouse)
	if err != nil || idval(saved.Data, "branch_id") != branches[0].ID {
		t.Fatalf("editing without branch lost its reference: %+v %v", saved, err)
	}
	saved.Data = nil
	saved, err = f.s.SaveResource(ctx, f.a, saved)
	if err != nil || str(saved.Data, "notes") != "preserve me" {
		t.Fatalf("saving omitted metadata lost existing data: %+v %v", saved, err)
	}
	otherBranch := other.res(t, "branches", "PRIVATE", "فرع خاص", nil)
	saved.Data["branch_id"] = otherBranch
	if _, err = f.s.SaveResource(ctx, f.a, saved); !errors.Is(err, ErrNotFound) {
		t.Fatalf("warehouse linked to branch from another tenant: %v", err)
	}
	main := branches[0]
	main.Active = false
	if _, err = f.s.SaveResource(ctx, f.a, main); !isAPI(err) || err.(*APIError).Status != 409 {
		t.Fatalf("deactivated branch with an active warehouse: %v", err)
	}
	second := f.res(t, "branches", "NORTH", "الفرع الشمالي", nil)
	saved.Data["branch_id"] = second
	if _, err = f.s.SaveResource(ctx, f.a, saved); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.SaveResource(ctx, f.a, main); err != nil {
		t.Fatalf("deactivate after reassignment: %v", err)
	}
	saved.Data["branch_id"] = main.ID
	if _, err = f.s.SaveResource(ctx, f.a, saved); !isAPI(err) || err.(*APIError).Status != 422 {
		t.Fatalf("assigned an active warehouse to inactive branch: %v", err)
	}
	created, err := f.s.SaveResource(ctx, f.a, Resource{Kind: "warehouses", Code: "LEGACY", Name: "مخزن دون اختيار فرع", Active: true})
	if err != nil || idval(created.Data, "branch_id") != second {
		t.Fatalf("create without branch does not choose an active fallback: %+v %v", created, err)
	}
	cashier := f.a
	cashier.Role = "cashier"
	if _, err = f.s.SaveResource(ctx, cashier, main); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cashier can update branch: %v", err)
	}
}
