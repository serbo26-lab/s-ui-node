package model

import "database/sql/driver"

// TLSReference is zero on the API when TLS is disabled. SQLite needs NULL
// for an optional foreign key. A numeric zero would refer to a missing row.
type TLSReference uint

func (id TLSReference) Value() (driver.Value, error) {
	if id == 0 {
		return nil, nil
	}
	return int64(id), nil
}

func (TLSReference) GormDataType() string { return "uint" }
