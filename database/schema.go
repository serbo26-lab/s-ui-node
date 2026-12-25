package database

import (
	"github.com/alireza0/s-ui/database/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// table ties a model to the code that copies its rows. The list used to be
// written out twice, in InitDB and in GetDb, and drifted: Service and Tokens
// were migrated but never backed up.
type table struct {
	// name is what the backup endpoint's exclude parameter matches on.
	name  string
	model any
	// copyRows moves every row of this table from src to dst. A table that is
	// migrated but kept out of backups has none: it is nil.
	copyRows func(src, dst *gorm.DB) error
}

// schema is the whole database: adding a model here migrates it and backs it up.
func schema() []table {
	tables := append([]table{
		{"settings", &model.Setting{}, copyRows[model.Setting]},
		{"tls", &model.Tls{}, copyRows[model.Tls]},
		{"inbounds", &model.Inbound{}, copyRows[model.Inbound]},
		{"outbounds", &model.Outbound{}, copyRows[model.Outbound]},
		{"services", &model.Service{}, copyRows[model.Service]},
		{"endpoints", &model.Endpoint{}, copyRows[model.Endpoint]},
		{"route_rules", &model.RouteRule{}, copyRows[model.RouteRule]},
		{"dns_servers", &model.DnsServer{}, copyRows[model.DnsServer]},
		{"dns_rules", &model.DnsRule{}, copyRows[model.DnsRule]},
		{"users", &model.User{}, copyRows[model.User]},
		{"tokens", &model.Tokens{}, copyRows[model.Tokens]},
		{"stats", &model.Stats{}, copyRows[model.Stats]},
		{"clients", &model.Client{}, copyRows[model.Client]},
		{"changes", &model.Changes{}, copyRows[model.Changes]},
		// Who is signed in to this panel right now is not configuration. A
		// backup leaves it out, and a restore carries the live rows over
		// instead (see importDB).
		{"sessions", &model.Session{}, nil},
	}, nodeSchema()...)
	tables = append(tables, ipControlSchema()...)
	tables = append(tables, warpSchema()...)
	return append(tables, subscriptionSchema()...)
}

// schemaModels returns the models in schema order, for AutoMigrate.
func schemaModels() []any {
	tables := schema()
	models := make([]any, 0, len(tables))
	for _, t := range tables {
		models = append(models, t.model)
	}
	return models
}

func copyRows[T any](src, dst *gorm.DB) error {
	statement := &gorm.Statement{DB: dst}
	if err := statement.Parse(new(T)); err != nil {
		return err
	}
	columns, err := dst.Migrator().ColumnTypes(new(T))
	if err != nil {
		return err
	}
	selected := make([]clause.Column, 0, len(columns))
	for _, column := range columns {
		selected = append(selected, clause.Column{Name: column.Name()})
	}
	// Raw table reads also preserve serializer columns (for example trusted
	// proxy prefixes) without asking database/sql to scan JSON into a Go slice.
	rows, err := readBackupRows(src.Table(statement.Schema.Table), selected)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	// Copy explicit values, including false/zero/NULL, without applying model
	// defaults or association callbacks. Inbound.enable defaults to true.
	for start := 0; start < len(rows); start += 100 {
		end := min(start+100, len(rows))
		if err := dst.Table(statement.Schema.Table).Create(rows[start:end]).Error; err != nil {
			return err
		}
	}
	return nil
}

func readBackupRows(source *gorm.DB, columns []clause.Column) ([]map[string]any, error) {
	cursor, err := source.Clauses(clause.Select{Columns: columns}).Rows()
	if err != nil {
		return nil, err
	}
	defer cursor.Close()
	var rows []map[string]any
	for cursor.Next() {
		values := make([]any, len(columns))
		destinations := make([]any, len(columns))
		for i := range values {
			destinations[i] = &values[i]
		}
		if err := cursor.Scan(destinations...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(columns))
		for i, column := range columns {
			// database/sql clones byte slices scanned into *any. GORM's map
			// scanner converts them to strings, changing SQLite BLOB to TEXT.
			row[column.Name] = values[i]
		}
		rows = append(rows, row)
	}
	return rows, cursor.Err()
}
