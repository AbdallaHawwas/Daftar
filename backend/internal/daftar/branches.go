package daftar

import (
	"database/sql"
	"strconv"
)

// branchID accepts the numeric JSON representation and old clients' numeric
// strings, but does not silently truncate fractional or malformed references.
func branchID(data map[string]any) (int64, bool, error) {
	raw := str(data, "branch_id")
	if raw == "" || raw == "0" {
		return 0, false, nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false, invalid("معرّف الفرع غير صالح")
	}
	return id, true, nil
}

func validateWarehouseBranch(tx *sql.Tx, tenant int64, warehouse *Resource) error {
	id, specified, err := branchID(warehouse.Data)
	if err != nil {
		return err
	}
	var old Resource
	var prior int64
	if warehouse.ID > 0 {
		old, err = resource(tx, tenant, warehouse.ID, "warehouses")
		if err != nil {
			return err
		}
		prior, _, _ = branchID(old.Data)
		// Legacy warehouse edit forms only send code, name and active. Keep
		// their branch and any undeclared metadata rather than orphaning them.
		for k, value := range old.Data {
			if _, present := warehouse.Data[k]; !present {
				warehouse.Data[k] = value
			}
		}
		if !specified {
			if prior == 0 {
				return nil
			}
			warehouse.Data["branch_id"] = prior
			if !warehouse.Active || old.Active {
				return nil
			}
			id, specified = prior, true
		}
	}
	if !specified {
		err = tx.QueryRow("SELECT id FROM resources WHERE tenant_id=? AND kind='branches' AND active=1 ORDER BY (code='MAIN') DESC,id LIMIT 1", tenant).Scan(&id)
		if err == sql.ErrNoRows {
			// Never invent a branch for an older company with no branch records.
			// Its warehouse keeps working and can be linked after a branch exists.
			return nil
		}
		if err != nil {
			return err
		}
	}
	branch, err := resource(tx, tenant, id, "branches")
	if err != nil {
		return err
	}
	if !branch.Active && warehouse.Active && (prior != id || !old.Active) {
		return invalid("اختر فرعًا نشطًا للمخزن")
	}
	warehouse.Data["branch_id"] = id
	return nil
}

func validateBranchUpdate(tx *sql.Tx, tenant int64, branch Resource) error {
	if branch.ID == 0 || branch.Active {
		return nil
	}
	current, err := resource(tx, tenant, branch.ID, "branches")
	if err != nil || !current.Active {
		return err
	}
	var count int
	err = tx.QueryRow("SELECT COUNT(*) FROM resources WHERE tenant_id=? AND kind='warehouses' AND active=1 AND JSON_UNQUOTE(JSON_EXTRACT(data,'$.branch_id'))=CAST(? AS CHAR)", tenant, branch.ID).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return conflict("انقل المخازن النشطة لفرع آخر قبل إيقاف الفرع")
	}
	return nil
}
